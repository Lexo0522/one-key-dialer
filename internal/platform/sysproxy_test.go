package platform

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"unsafe"
)

// TestProxyURLForScheme 代理串解析：Windows 的 ProxyServer 可能是单一
// host:port，也可能是 http=/https=/socks= 分协议形式；选错条目会让 IP
// 查询走错出口或直接失败。
func TestProxyURLForScheme(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		scheme string
		want   string // 期望的 "scheme://host:port"；空串表示直连
	}{
		{"单一地址用于 http", "127.0.0.1:7890", "http", "http://127.0.0.1:7890"},
		{"单一地址用于 https", "127.0.0.1:7890", "https", "http://127.0.0.1:7890"},
		{"分协议精确匹配 http", "http=127.0.0.1:7890;https=127.0.0.1:7891", "http", "http://127.0.0.1:7890"},
		{"分协议精确匹配 https", "http=127.0.0.1:7890;https=127.0.0.1:7891", "https", "http://127.0.0.1:7891"},
		{"https 无条目回退 socks", "http=127.0.0.1:7890;socks=127.0.0.1:1080", "https", "socks5://127.0.0.1:1080"},
		{"仅 http 条目承载 https", "http=127.0.0.1:7890", "https", "http://127.0.0.1:7890"},
		{"socks 前缀识别", "socks5://127.0.0.1:1080", "http", "socks5://127.0.0.1:1080"},
		{"IPv6 地址", "[::1]:7890", "http", "http://[::1]:7890"},
		{"PAC 返回 DIRECT", "DIRECT", "http", ""},
		{"空串", "", "http", ""},
		{"缺端口视为非法", "127.0.0.1", "http", ""},
		{"非法协议丢弃", "ftp=127.0.0.1:21", "http", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := proxyURLForScheme(tt.spec, tt.scheme)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("proxyURLForScheme(%q, %q) = %v, want nil", tt.spec, tt.scheme, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("proxyURLForScheme(%q, %q) = nil, want %s", tt.spec, tt.scheme, tt.want)
			}
			if s := got.String(); s != tt.want {
				t.Fatalf("proxyURLForScheme(%q, %q) = %s, want %s", tt.spec, tt.scheme, s, tt.want)
			}
		})
	}
}

// TestParseProxyEntriesKeepsOrder 保留声明顺序：降级选择（首个可用条目）
// 依赖它，map 化会让结果随机。
func TestParseProxyEntriesKeepsOrder(t *testing.T) {
	entries := parseProxyEntries("http=127.0.0.1:1111;https=127.0.0.1:2222;socks=127.0.0.1:3333")
	if len(entries) != 3 {
		t.Fatalf("条目数 = %d, want 3", len(entries))
	}
	wantSchemes := []string{"http", "https", "socks"}
	wantHosts := []string{"127.0.0.1:1111", "127.0.0.1:2222", "127.0.0.1:3333"}
	for i, e := range entries {
		if e.scheme != wantSchemes[i] || e.url.Host != wantHosts[i] {
			t.Fatalf("第 %d 条 = (%s, %s), want (%s, %s)",
				i, e.scheme, e.url.Host, wantSchemes[i], wantHosts[i])
		}
	}
}

// TestIeProxyConfigFingerprint 指纹变化必须让缓存失效：同一份配置得同一指纹，
// 换代理地址 / PAC / 开关都得变。
func TestIeProxyConfigFingerprint(t *testing.T) {
	base := ieProxyConfig{proxy: "127.0.0.1:7890", proxyBypass: "<local>"}
	if base.fingerprint() != (ieProxyConfig{proxy: "127.0.0.1:7890", proxyBypass: "<local>"}).fingerprint() {
		t.Fatal("相同配置的指纹必须一致")
	}
	variants := []ieProxyConfig{
		{proxy: "127.0.0.1:7891", proxyBypass: "<local>"},
		{proxy: "127.0.0.1:7890"},
		{proxy: "127.0.0.1:7890", proxyBypass: "<local>", pacURL: "http://x/proxy.pac"},
		{proxy: "127.0.0.1:7890", proxyBypass: "<local>", autoDetect: true},
	}
	for i, v := range variants {
		if v.fingerprint() == base.fingerprint() {
			t.Fatalf("变体 %d 的指纹与基准相同：%q", i, v.fingerprint())
		}
	}
}

// TestResolvePACWithLocalScript 端到端验证 WinHTTP 绑定与结构体布局：
// 起一个本地 PAC 服务，命中规则的主机应解析出 PROXY 条目，其余返回直连。
// 这条测试能挡住 WINHTTP_* 结构体字段错位、DLL 调用约定错误这类
// 「编译通过但运行必错」的问题。
func TestResolvePACWithLocalScript(t *testing.T) {
	const script = `function FindProxyForURL(url, host) {
  if (host === "ipwho.is") return "PROXY 127.0.0.1:7897; DIRECT";
  return "DIRECT";
}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		_, _ = w.Write([]byte(script))
	}))
	defer srv.Close()
	pacURL := srv.URL + "/proxy.pac"

	if got := resolvePAC(pacURL, "https://ipwho.is/"); got != "127.0.0.1:7897" {
		t.Fatalf("PAC 命中主机 = %q, want 127.0.0.1:7897", got)
	}
	if got := resolvePAC(pacURL, "https://example.com/"); got != "" {
		t.Fatalf("PAC 未命中主机 = %q, want 空（直连）", got)
	}
}

// TestReadIEProxyConfigDoesNotCrash 读取系统代理是只读操作，任何配置下都
// 必须安全返回（无代理、仅 PAC、PAC 不可达都不得 panic）。
func TestReadIEProxyConfigDoesNotCrash(t *testing.T) {
	if _, ok := readIEProxyConfig(); !ok {
		t.Log("当前用户无 IE 代理配置，返回 false 属正常")
	}
}

// WINHTTP_AUTOPROXY_OPTIONS 的尺寸与关键偏移必须与 SDK 一致。
// 结构体少写尾部字段时编译不会报错，但 WinHTTP 会读到栈上的相邻字节，
// 表现为「fAutoLogonIfChallenged 随机为真」这类难以复现的问题。
func TestAutoProxyOptionsLayout(t *testing.T) {
	var opts winHTTPAutoProxyOptions
	if got := unsafe.Sizeof(opts); got != 32 {
		t.Fatalf("sizeof = %d, want 32", got)
	}
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"Flags", unsafe.Offsetof(opts.Flags), 0},
		{"AutoDetectFlags", unsafe.Offsetof(opts.AutoDetectFlags), 4},
		{"AutoConfigURL", unsafe.Offsetof(opts.AutoConfigURL), 8},
		{"Reserved", unsafe.Offsetof(opts.Reserved), 16},
		{"Reserved2", unsafe.Offsetof(opts.Reserved2), 24},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s offset = %d, want %d", c.name, c.got, c.want)
		}
	}
}

// 系统没勾「自动检测设置」时不得触发 WPAD：它会发 DHCP 查询与 DNS 解析，
// 无条件跑会让每次 IP 查询都凭空多等几秒。
func TestProxyForURLSkipsWPADWhenDisabled(t *testing.T) {
	cfg := ieProxyConfig{autoDetect: false}
	if got := cfg.proxyForURL("https://ipwho.is/"); got != nil {
		t.Fatalf("WPAD must not run when auto-detect is off, got %v", got)
	}
}
