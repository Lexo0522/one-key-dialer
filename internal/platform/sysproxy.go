package platform

import (
	"net"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 本文件读取 Windows 当前用户的系统代理设置（固定代理与 PAC），仅供
// 「公网 IP 查询」选择出口使用。
//
// 边界：
//   - 只读。不写注册表、不改 Internet 选项、不影响系统与其他程序；
//   - 只解析代理，不接管应用内其他请求（测速、更新、探测各有自己的口径）；
//   - PAC 走 WinHTTP 的 WinHttpGetProxyForUrl，按目标 URL 决策，因此接口
//     接收 URL 而不是返回一份全局代理；
//   - 结果有短缓存（30s），避免每次查询都重新下载 PAC；配置指纹变化即失效；
//   - 不处理 fAutoDetect（WPAD）：它会触发 DHCP/DNS 探测，耗时不可控，
//     而显式固定代理与 PAC 已覆盖绝大多数客户端（Clash / v2rayN 等）。

const (
	winHTTPAccessTypeNoProxy   = 1
	winHTTPAutoProxyAutoDetect = 0x00000001
	winHTTPAutoProxyConfigURL  = 0x00000002
	// WPAD 发现方式：DHCP（先，快）与 DNS（后，兜底）
	winHTTPAutoDetectDHCP   = 0x00000001
	winHTTPAutoDetectDNSA   = 0x00000002
	sysProxyCacheTTL        = 30 * time.Second
	sysProxyCacheMaxEntries = 8
	winHTTPResolveTimeoutMs = 1500
	winHTTPConnectTimeoutMs = 1500
	winHTTPReceiveTimeoutMs = 2000
	sysProxyAgent           = "one-key-dialer/1.0"
)

var (
	modwinhttp = windows.NewLazySystemDLL("winhttp.dll")

	procWinHttpOpen                           = modwinhttp.NewProc("WinHttpOpen")
	procWinHttpCloseHandle                    = modwinhttp.NewProc("WinHttpCloseHandle")
	procWinHttpSetTimeouts                    = modwinhttp.NewProc("WinHttpSetTimeouts")
	procWinHttpGetIEProxyConfigForCurrentUser = modwinhttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	procWinHttpGetProxyForUrl                 = modwinhttp.NewProc("WinHttpGetProxyForUrl")
	procGlobalFree                            = modkernel32.NewProc("GlobalFree")
)

// winHTTPCurrentUserIEProxyConfig 对应 WINHTTP_CURRENT_USER_IE_PROXY_CONFIG。
type winHTTPCurrentUserIEProxyConfig struct {
	AutoDetect    int32
	AutoConfigURL *uint16
	Proxy         *uint16
	ProxyBypass   *uint16
}

// winHTTPAutoProxyOptions 对应 WINHTTP_AUTOPROXY_OPTIONS（x64 共 32 字节）：
// dwFlags@0、dwAutoDetectFlags@4、lpszAutoConfigUrl@8、lpvReserved@16、
// dwReserved@24、fAutoLogonIfChallenged@28。后两项合起来用 uintptr 占位保零，
// 长度正好对齐 32——少写一个字段会让 WinHTTP 读到栈上的相邻字节。
type winHTTPAutoProxyOptions struct {
	Flags           uint32
	AutoDetectFlags uint32
	AutoConfigURL   *uint16
	Reserved        uintptr
	Reserved2       uintptr
}

// winHTTPProxyInfo 对应 WINHTTP_PROXY_INFO。
type winHTTPProxyInfo struct {
	AccessType  uint32
	Proxy       *uint16
	ProxyBypass *uint16
}

// ieProxyConfig 系统代理配置（已从 UTF-16 转成字符串）。
type ieProxyConfig struct {
	autoDetect  bool
	pacURL      string
	proxy       string // 形如 host:port 或 http=h:p;https=h:p;socks=h:p
	proxyBypass string
}

// fingerprint 配置指纹：代理开关 / 地址 / PAC 任一变化都必须让缓存失效。
func (c ieProxyConfig) fingerprint() string {
	return strings.Join([]string{
		boolString(c.autoDetect), c.pacURL, c.proxy, c.proxyBypass,
	}, "\x00")
}

func boolString(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

type sysProxyEntry struct {
	fingerprint string
	proxy       *url.URL
	at          time.Time
}

var (
	sysProxyMu    sync.Mutex
	sysProxyCache = map[string]sysProxyEntry{}
)

// InvalidateSystemProxyCache 丢弃已缓存的地理解析结果。
// 供注册表变更通知调用：切换系统代理后不必等 30 秒 TTL 过期。
func InvalidateSystemProxyCache() {
	sysProxyMu.Lock()
	if len(sysProxyCache) > 0 {
		sysProxyCache = map[string]sysProxyEntry{}
	}
	sysProxyMu.Unlock()
}

// 系统代理设置所在的注册表位置（当前用户）。
const internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// StartSystemProxyWatch 监听当前用户代理设置的变化，变更时清缓存并回调。
//
// 用同步模式的 RegNotifyChangeKeyValue 阻塞等待，省掉事件对象与句柄回收；
// 调用方只需在进程生命周期内调用一次，goroutine 随进程退出结束。
// 打开键失败（权限/策略限制）时静默返回：这只是让刷新退回 TTL 轮询，
// 不影响功能，不值得打扰用户。
func StartSystemProxyWatch(onChange func()) {
	if onChange == nil {
		return
	}
	go func() {
		path, err := windows.UTF16PtrFromString(internetSettingsKey)
		if err != nil {
			return
		}
		var hKey windows.Handle
		if err := windows.RegOpenKeyEx(windows.HKEY_CURRENT_USER, path, 0,
			windows.KEY_NOTIFY, &hKey); err != nil {
			return
		}
		defer func() { _ = windows.RegCloseKey(hKey) }()
		for {
			// 同步调用：阻塞直到该键的值集合发生变化
			if err := windows.RegNotifyChangeKeyValue(hKey, false,
				windows.REG_NOTIFY_CHANGE_LAST_SET, 0, false); err != nil {
				return
			}
			InvalidateSystemProxyCache()
			onChange()
		}
	}()
}

// SystemProxyForURL 返回当前系统代理对该 URL 生效的代理地址。
// 返回 nil 表示直连（未配置代理、PAC 返回 DIRECT，或解析失败回退直连）。
//
// 只在 PAC 场景下由 WinHTTP 自行下载并执行 PAC 脚本（超时已收紧到数秒），
// 不发起任何业务请求。
func SystemProxyForURL(rawURL string) *url.URL {
	cfg, ok := readIEProxyConfig()
	if !ok {
		return nil
	}
	fp := cfg.fingerprint()

	sysProxyMu.Lock()
	if e, hit := sysProxyCache[rawURL]; hit && e.fingerprint == fp && time.Since(e.at) < sysProxyCacheTTL {
		proxy := e.proxy
		sysProxyMu.Unlock()
		return proxy
	}
	sysProxyMu.Unlock()

	proxy := cfg.proxyForURL(rawURL)

	sysProxyMu.Lock()
	if len(sysProxyCache) >= sysProxyCacheMaxEntries {
		sysProxyCache = map[string]sysProxyEntry{}
	}
	sysProxyCache[rawURL] = sysProxyEntry{fingerprint: fp, proxy: proxy, at: time.Now()}
	sysProxyMu.Unlock()
	return proxy
}

// readIEProxyConfig 读取当前用户的 IE/WinHTTP 代理配置。
func readIEProxyConfig() (ieProxyConfig, bool) {
	var raw winHTTPCurrentUserIEProxyConfig
	r1, _, _ := syscall.SyscallN(procWinHttpGetIEProxyConfigForCurrentUser.Addr(),
		uintptr(unsafe.Pointer(&raw)))
	runtime.KeepAlive(&raw)
	if r1 == 0 {
		return ieProxyConfig{}, false
	}
	defer freeWinHTTPStrings(raw.AutoConfigURL, raw.Proxy, raw.ProxyBypass)

	return ieProxyConfig{
		autoDetect:  raw.AutoDetect != 0,
		pacURL:      utf16PtrToString(raw.AutoConfigURL),
		proxy:       utf16PtrToString(raw.Proxy),
		proxyBypass: utf16PtrToString(raw.ProxyBypass),
	}, true
}

// proxyForURL 按固定代理 → PAC 的顺序解析出口。
// 固定代理分支不评估 ProxyOverride：IP 查询的目标都是公网主机，私网 /
// 环回规则不会命中；域级例外极少见，命中时最坏结果是多走一次代理。
func (c ieProxyConfig) proxyForURL(rawURL string) *url.URL {
	scheme := schemeOf(rawURL)
	if c.proxy != "" {
		if u := proxyURLForScheme(c.proxy, scheme); u != nil {
			return u
		}
	}
	if c.pacURL != "" {
		if spec := resolvePAC(c.pacURL, rawURL); spec != "" {
			return proxyURLForScheme(spec, scheme)
		}
	}
	// WPAD：系统勾选了「自动检测设置」但没有显式 PAC 时，由 WinHTTP 通过
	// DHCP/DNS 自行发现 wpad.dat。只有在这个开关打开时才尝试——它要发
	// DHCP 查询与 DNS 解析，不能无条件跑。
	if c.autoDetect {
		if spec := resolveAutoDetect(rawURL); spec != "" {
			return proxyURLForScheme(spec, scheme)
		}
	}
	return nil
}

// resolvePAC 用 WinHTTP 执行 PAC 脚本，返回该 URL 的代理串（空串 = 直连）。
func resolvePAC(pacURL, rawURL string) string {
	agent, err := windows.UTF16PtrFromString(sysProxyAgent)
	if err != nil {
		return ""
	}
	session, _, _ := syscall.SyscallN(procWinHttpOpen.Addr(),
		uintptr(unsafe.Pointer(agent)),
		winHTTPAccessTypeNoProxy, 0, 0, 0)
	runtime.KeepAlive(agent)
	if session == 0 {
		return ""
	}
	defer func() { _, _, _ = syscall.SyscallN(procWinHttpCloseHandle.Addr(), session) }()

	// 收紧超时：PAC 下载失败时必须快速回退直连，不能拖垮 IP 查询。
	// 连超时都设不上就别跑 PAC 了——WinHTTP 默认解析超时是 60 秒，
	// 遇到黑洞 PAC 服务器会把 IP 查询直接拖到管道超时。
	if ok, _, _ := syscall.SyscallN(procWinHttpSetTimeouts.Addr(), session,
		winHTTPResolveTimeoutMs, winHTTPConnectTimeoutMs,
		winHTTPResolveTimeoutMs, winHTTPReceiveTimeoutMs); ok == 0 {
		return ""
	}

	pac, err := windows.UTF16PtrFromString(pacURL)
	if err != nil {
		return ""
	}
	opts := winHTTPAutoProxyOptions{Flags: winHTTPAutoProxyConfigURL, AutoConfigURL: pac}
	return queryProxyForURL(session, rawURL, &opts)
}

// resolveAutoDetect 用 WPAD（DHCP + DNS）自动发现代理。
// 系统没开「自动检测设置」时不会被调用；发现失败返回空串（直连）。
func resolveAutoDetect(rawURL string) string {
	agent, err := windows.UTF16PtrFromString(sysProxyAgent)
	if err != nil {
		return ""
	}
	session, _, _ := syscall.SyscallN(procWinHttpOpen.Addr(),
		uintptr(unsafe.Pointer(agent)),
		winHTTPAccessTypeNoProxy, 0, 0, 0)
	runtime.KeepAlive(agent)
	if session == 0 {
		return ""
	}
	defer func() { _, _, _ = syscall.SyscallN(procWinHttpCloseHandle.Addr(), session) }()

	if ok, _, _ := syscall.SyscallN(procWinHttpSetTimeouts.Addr(), session,
		winHTTPResolveTimeoutMs, winHTTPConnectTimeoutMs,
		winHTTPResolveTimeoutMs, winHTTPReceiveTimeoutMs); ok == 0 {
		return ""
	}
	opts := winHTTPAutoProxyOptions{
		Flags:           winHTTPAutoProxyAutoDetect,
		AutoDetectFlags: winHTTPAutoDetectDHCP | winHTTPAutoDetectDNSA,
	}
	return queryProxyForURL(session, rawURL, &opts)
}

// queryProxyForURL 在已建好的 WinHTTP 会话上求某个 URL 的代理串。
// 返回空串表示直连或求值失败；调用方负责会话与超时设置。
func queryProxyForURL(session uintptr, rawURL string, opts *winHTTPAutoProxyOptions) string {
	target, err := windows.UTF16PtrFromString(rawURL)
	if err != nil {
		return ""
	}
	var info winHTTPProxyInfo
	r1, _, _ := syscall.SyscallN(procWinHttpGetProxyForUrl.Addr(), session,
		uintptr(unsafe.Pointer(target)),
		uintptr(unsafe.Pointer(opts)),
		uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(target)
	runtime.KeepAlive(opts)
	runtime.KeepAlive(&info)
	if r1 == 0 {
		return ""
	}
	defer freeWinHTTPStrings(info.Proxy, info.ProxyBypass)
	return utf16PtrToString(info.Proxy)
}

// proxyEntry 代理串里的一个条目。
type proxyEntry struct {
	scheme string // 空 = 不分协议（形如 host:port）
	url    *url.URL
}

// parseProxyEntries 解析代理串，保持声明顺序；非法条目直接丢弃。
//
// 支持两种形式：
//   - "host:port"（所有协议共用）
//   - "http=host:port;https=host:port;socks=host:port"
func parseProxyEntries(spec string) []proxyEntry {
	out := make([]proxyEntry, 0, 4)
	for _, part := range strings.Split(spec, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := ""
		value := part
		if i := strings.IndexByte(part, '='); i >= 0 {
			key = strings.ToLower(strings.TrimSpace(part[:i]))
			value = strings.TrimSpace(part[i+1:])
		}
		u := parseProxyAddress(value, key)
		if u == nil {
			continue
		}
		out = append(out, proxyEntry{scheme: key, url: u})
	}
	return out
}

// proxyURLForScheme 从代理串里挑出适合该 scheme 的条目。
// 选择顺序：精确匹配 → socks（可承载任意协议）→ 不分协议的条目 → 首个可用。
// 没有精确匹配时用首个可用条目是可用且可预期的降级（多数代理支持 CONNECT）。
func proxyURLForScheme(spec, scheme string) *url.URL {
	entries := parseProxyEntries(spec)
	for _, e := range entries {
		if e.scheme == scheme {
			return e.url
		}
	}
	if scheme != "socks" {
		for _, e := range entries {
			if e.scheme == "socks" || e.scheme == "socks5" {
				return e.url
			}
		}
	}
	for _, e := range entries {
		if e.scheme == "" {
			return e.url
		}
	}
	if len(entries) > 0 {
		return entries[0].url
	}
	return nil
}

// parseProxyAddress 把 "host:port" / "socks5://host:port" 解析成 *url.URL。
// 缺端口、不支持的协议（Windows 可能带 ftp= 条目）或格式非法时返回 nil。
func parseProxyAddress(value, key string) *url.URL {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "direct") {
		return nil
	}
	scheme := "http"
	switch key {
	case "socks", "socks5":
		scheme = "socks5"
	case "http", "https":
		// 键表示「该代理服务哪些目标协议」，连到代理本身仍是明文 HTTP；
		// 映射成 https:// 会让 Go 对纯 HTTP 代理发起 TLS 握手，直接失败。
		scheme = "http"
	case "":
		// 不分协议的条目：默认 http，允许值里自带 scheme
	default:
		return nil
	}
	if i := strings.Index(value, "://"); i >= 0 {
		scheme = strings.ToLower(value[:i])
		value = value[i+3:]
	}
	if scheme != "http" && scheme != "https" && scheme != "socks5" {
		return nil
	}
	host, port, err := net.SplitHostPort(value)
	if err != nil || host == "" || port == "" {
		return nil
	}
	return &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, port)}
}

// schemeOf 取 URL 的 scheme（小写），失败时按 http 处理。
func schemeOf(rawURL string) string {
	if i := strings.Index(rawURL, "://"); i > 0 {
		return strings.ToLower(rawURL[:i])
	}
	return "http"
}

// utf16PtrToString 读取 Win32 分配的 UTF-16 字符串；空指针返回空串。
func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	return windows.UTF16PtrToString(p)
}

// freeWinHTTPStrings 释放 WinHTTP 用 GlobalFree 分配的字符串。
// 这些指针由系统分配，必须逐个释放，否则每次查询都会泄漏一小块内存。
// 返回值仅在释放失败时非零，清理路径上无从处理，忽略。
func freeWinHTTPStrings(ptrs ...*uint16) {
	for _, p := range ptrs {
		if p != nil {
			_, _, _ = syscall.SyscallN(procGlobalFree.Addr(), uintptr(unsafe.Pointer(p)))
		}
	}
}
