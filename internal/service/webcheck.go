package service

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/Lexo0522/one-key-dialer/internal/platform"
	"github.com/Lexo0522/one-key-dialer/internal/proxy"
)

// 网站测速与公网 IP 查询（Clash Verge 首页同款卡片的数据源）。
//
// 出口口径分两条，不要混用：
//   - 测速：应用内代理启用时经该代理（绕过列表生效），否则直连——测的是
//     本机到站点的真实延迟，不跟随第三方系统代理；
//   - IP 查询：应用内代理 → 系统代理（固定代理 / PAC / WPAD）→ 隧道 → 直连。
//     卡片展示的是「本次查询的出口」，不是系统整体出口。
//
// 测速站点列表由前端配置（设置 speedSites，支持自建测试点）并随请求传入。

// MaxSpeedSites 单次测速的站点数上限，防止列表被塞爆拖垮界面。
const MaxSpeedSites = 12

// SiteLatency 单站点测速结果；LatencyMs 为 -1 表示失败或超时。
type SiteLatency struct {
	Url       string `json:"url"`
	LatencyMs int64  `json:"latencyMs"`
}

// webcheckClient 直连 HTTP 客户端：Proxy 显式置 nil（不走系统环境变量），
// 每次调用即建连，测得的是完整的 DNS+TCP+TLS+首字节延迟。
var webcheckClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	},
	Timeout: 6 * time.Second,
}

// webcheckClientFor 返回测速与「应用内代理启用时」的 IP 查询客户端。
// 代理启用 → 自建 Transport 走 proxy.Func（绕过列表在请求时生效）；
// 未启用 → webcheckClient（直连，忽略一切代理，含系统环境变量）。
// 不借用 proxy.TransportFor 的缓存 Transport：那份与 HTTP 外网探测共用，
// 改它的超时字段会波及探测，故自建一份、超时与直连保持一致。
func webcheckClientFor(cfg model.ProxyConfig) *http.Client {
	if !cfg.Enabled {
		return webcheckClient
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 proxy.Func(cfg),
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 5 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		},
		Timeout: 6 * time.Second,
	}
}

// TestSiteLatency 并发测每个 URL 的延迟（入参来自前端测试点配置）。
// pc 决定出口（见 webcheckClientFor）。
// 忽略空串与非 http(s) 地址、去重、截断到 MaxSpeedSites；
// 结果按入参顺序返回，整体不超过约 4.5 秒（低于 IPC 20 秒管道超时）。
func TestSiteLatency(urls []string, pc model.ProxyConfig) []SiteLatency {
	client := webcheckClientFor(pc)
	seen := make(map[string]bool, len(urls))
	targets := make([]string, 0, len(urls))
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if !isHTTPOrHTTPS(u) || seen[u] {
			continue
		}
		seen[u] = true
		targets = append(targets, u)
		if len(targets) >= MaxSpeedSites {
			break
		}
	}

	out := make([]SiteLatency, len(targets))
	var wg sync.WaitGroup
	for i, u := range targets {
		out[i].Url = u
		out[i].LatencyMs = -1
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			out[i].LatencyMs = measureLatency(client, u)
		}(i, u)
	}
	wg.Wait()
	return out
}

func isHTTPOrHTTPS(u string) bool {
	lower := strings.ToLower(u)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// measureLatency HEAD 请求计到响应首字节；被拒（405 等 4xx）退回 GET。
func measureLatency(client *http.Client, url string) int64 {
	start := time.Now()
	ok := probeOnce(client, http.MethodHead, url)
	if !ok {
		ok = probeOnce(client, http.MethodGet, url)
	}
	if !ok {
		return -1
	}
	return time.Since(start).Milliseconds()
}

func probeOnce(client *http.Client, method, url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return false
	}
	// 部分站点对非常见 UA 拒答，用浏览器 UA 避免误判为不可达。
	// 口径集中定义在 model.BrowserUserAgent，与探测/门户用的 App UA 区分开。
	req.Header.Set("User-Agent", model.BrowserUserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	// 读掉一点 body 再关：让连接能回到连接池复用，否则每次探测都重新握手。
	// 读失败无所谓——探测结论只看状态码，连接池充其量不复用，不影响正确性。
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1))
	resp.Body.Close()
	return resp.StatusCode < 500
}

// 公网 IP 查询的出口标识。界面据此渲染徽标，必须与实际查询路径一致。
const (
	EgressDirect      = "direct"
	EgressAppProxy    = "app-proxy"
	EgressSystemProxy = "system-proxy"
	// EgressTunnel 没有配置任何代理，但默认路由出口是 TUN/TAP 虚拟网卡
	// （TUN 模式的代理软件、WireGuard 等）。此时流量确实被中间层接管，
	// 标成「直连」会让人误以为查询没有经过代理。
	EgressTunnel = "tunnel"
)

// systemProxyForURL 读取 Windows 系统代理（固定代理 / PAC / WPAD）对该 URL 的决策；
// 测试可替换。返回 nil 表示直连。
var systemProxyForURL = platform.SystemProxyForURL

// routeInterfaceKind 判断出口接口类别（物理 / PPP / 隧道）；测试可替换。
var routeInterfaceKind = platform.RouteInterfaceKind

// ipQueryURL IP 查询主源。必须是 HTTPS：查询本身会暴露「谁在查出口 IP」，
// 且明文响应可被中间人改写（ip-api.com 免费版只提供 HTTP，已弃用）。
// PAC 是按 URL 决策的，解析出口时用它的地址。
const ipQueryURL = "https://ipwho.is/?lang=zh-CN&fields=success,message,ip,country,region,city,timezone,connection"

// ipQueryClient 选择 IP 查询的出口，优先级：应用内代理 → 系统代理 → 隧道 → 直连。
// 只有 IP 查询跟随系统代理；测速仍按应用内代理或直连，保持「本机到站点
// 的真实延迟」口径。返回的 client 与 egress 必须成对使用。
// 代理不可用时不回退直连：与浏览器表现一致，也避免显示未经代理的出口。
func ipQueryClient(pc model.ProxyConfig) (*http.Client, string) {
	if pc.Enabled {
		return webcheckClientFor(pc), EgressAppProxy
	}
	if u := systemProxyForURL(ipQueryURL); u != nil {
		return clientViaProxy(u), EgressSystemProxy
	}
	// 没有代理但出口是隧道：TUN 模式（或系统级 VPN）在 HTTP 层看不到，
	// 只能从默认路由的接口类别判断。
	if host := hostOf(ipQueryURL); host != "" &&
		routeInterfaceKind(host) == platform.EgressIfaceTunnel {
		return webcheckClient, EgressTunnel
	}
	return webcheckClient, EgressDirect
}

// hostOf 取 URL 的主机名；解析失败返回空串。
func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// clientViaProxy 固定代理客户端：超时与直连同口径，单次查询最多 6 秒。
func clientViaProxy(u *url.URL) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyURL(u),
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 5 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		},
		Timeout: 6 * time.Second,
	}
}

// IPInfo 公网出口 IP 与归属信息；查询失败时对应字段留空。
type IPInfo struct {
	Ip         string `json:"ip"`
	Country    string `json:"country"`
	RegionName string `json:"regionName"`
	City       string `json:"city"`
	Isp        string `json:"isp"`
	As         string `json:"as"`
	Timezone   string `json:"timezone"` // IANA 时区名，如 Asia/Shanghai
	// LocalIp 本机在默认路由上的内网地址（UDP connect 技巧，不发包）
	LocalIp string `json:"localIp"`
	// ViaProxy 本次查询是否经代理出口（应用内代理或系统代理）。
	ViaProxy bool `json:"viaProxy"`
	// Egress 本次查询的出口标识，取值见 EgressDirect / EgressAppProxy /
	// EgressSystemProxy。
	Egress string `json:"egress"`
}

// FetchIPInfo 查询公网出口 IP 与运营商归属。
// 主源 ipwho.is（HTTPS、支持中文），失败回退 ipinfo.io；
// 两个源各 4 秒超时，整体不超过约 8 秒。
func FetchIPInfo(pc model.ProxyConfig) IPInfo {
	client, egress := ipQueryClient(pc)
	info := IPInfo{
		LocalIp:  defaultLocalIP(),
		ViaProxy: egress != EgressDirect,
		Egress:   egress,
	}
	if raw := fetchJSON(client, ipQueryURL); raw != nil {
		if applyIpwho(raw, &info) {
			return info
		}
	}
	// 回退源：ipinfo.io（字段 ip/city/region/country/org/timezone，英文）
	if raw := fetchJSON(client, "https://ipinfo.io/json"); raw != nil {
		if applyIpinfo(raw, &info) {
			return info
		}
	}
	return info
}

// applyIpwho 把 ipwho.is 的响应写进 info；success 为 false 或 IP 缺失时返回 false。
func applyIpwho(raw []byte, info *IPInfo) bool {
	var r struct {
		Success  bool   `json:"success"`
		Message  string `json:"message"`
		IP       string `json:"ip"`
		Country  string `json:"country"`
		Region   string `json:"region"`
		City     string `json:"city"`
		Timezone struct {
			ID string `json:"id"`
		} `json:"timezone"`
		Connection struct {
			ASN int    `json:"asn"`
			Org string `json:"org"`
			ISP string `json:"isp"`
		} `json:"connection"`
	}
	if json.Unmarshal(raw, &r) != nil || !r.Success || r.IP == "" {
		return false
	}
	info.Ip, info.Country, info.RegionName = r.IP, r.Country, r.Region
	info.City, info.Timezone = r.City, r.Timezone.ID
	// ISP 与 AS 分两行展示，运营商名优先用 isp，缺失时退回 org
	info.Isp = r.Connection.ISP
	if info.Isp == "" {
		info.Isp = r.Connection.Org
	}
	if r.Connection.ASN > 0 {
		info.As = "AS" + strconv.Itoa(r.Connection.ASN)
	}
	return true
}

// applyIpinfo 把 ipinfo.io 的响应写进 info；IP 缺失时返回 false。
func applyIpinfo(raw []byte, info *IPInfo) bool {
	var r struct {
		Ip       string `json:"ip"`
		City     string `json:"city"`
		Region   string `json:"region"`
		Country  string `json:"country"`
		Org      string `json:"org"`
		Timezone string `json:"timezone"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Ip == "" {
		return false
	}
	info.Ip, info.City, info.RegionName = r.Ip, r.City, r.Region
	info.Country = r.Country
	// splitOrg 返回的是 (as, isp)，别按字段名顺序误写，否则运营商与 AS 会互换
	info.As, info.Isp = splitOrg(r.Org)
	info.Timezone = r.Timezone
	return true
}

// splitOrg 把 ipinfo 的 "AS4134 Chinanet" 拆成 AS 号与运营商名。
// splitOrg 把 ipinfo 的 "AS4134 Chinanet" 拆成 AS 号与运营商名。
//
// 按连续空白切分而不是单个空格：ipinfo 返回的字段分隔可能是多空格，
// 只用 " " 切会把前导空白留在运营商名里（界面显示成 " Chinanet"）。
func splitOrg(org string) (as, isp string) {
	fields := strings.Fields(strings.TrimSpace(org))
	if len(fields) == 0 {
		return "", ""
	}
	if strings.HasPrefix(fields[0], "AS") {
		if _, err := strconv.Atoi(fields[0][2:]); err == nil {
			as = fields[0]
			// AS 号后面剩下的才是运营商名；没有则留空。
			if len(fields) > 1 {
				isp = strings.Join(fields[1:], " ")
			}
			return as, isp
		}
	}
	// 首段不是合法 AS 号时整串都当运营商名（如 "Chinanet"）。
	return "", strings.Join(fields, " ")
}

// defaultLocalIP 用 UDP connect 取默认路由上的本机地址（不实际发包）。
func defaultLocalIP() string {
	conn, err := net.DialTimeout("udp", "223.5.5.5:53", time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return ""
	}
	return addr.IP.String()
}

func fetchJSON(client *http.Client, url string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/124.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if err != nil {
		return nil
	}
	if len(raw) == 0 {
		return nil
	}
	return raw
}
