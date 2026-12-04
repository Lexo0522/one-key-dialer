package service

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/Lexo0522/one-key-dialer/internal/platform"
)

// TestSplitOrg 解析 ipinfo 的 org 字段："AS4134 Chinanet" → as + isp。
func TestSplitOrg(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantAs  string
		wantIsp string
	}{
		{"标准格式", "AS4134 Chinanet", "AS4134", "Chinanet"},
		{"无 AS 前缀整体算运营商", "Chinanet", "", "Chinanet"},
		{"AS 后非数字不算 as", "ASxx Chinanet", "", "ASxx Chinanet"},
		{"AS 号后无运营商名", "AS4134", "AS4134", ""},
		{"空串", "", "", ""},
		{"仅空白", "   ", "", ""},
		{"首尾空白被裁剪", "  AS4134   Chinanet Guangdong  ", "AS4134", "Chinanet Guangdong"},
		{"多个空格分隔取前两段", "AS4134  Chinanet", "AS4134", "Chinanet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			as, isp := splitOrg(tt.in)
			if as != tt.wantAs {
				t.Errorf("splitOrg(%q) as = %q, want %q", tt.in, as, tt.wantAs)
			}
			if isp != tt.wantIsp {
				t.Errorf("splitOrg(%q) isp = %q, want %q", tt.in, isp, tt.wantIsp)
			}
		})
	}
}

// TestIPQueryClient IP 查询出口：应用内代理 > 系统代理 > 直连。
// 出口标识必须与客户端真实走向一致，否则界面徽标会说谎。
func TestIPQueryClient(t *testing.T) {
	orig := systemProxyForURL
	defer func() { systemProxyForURL = orig }()
	// 桩掉接口类别判定：默认实现要解析域名并读路由表，测试里不该依赖网络
	origKind := routeInterfaceKind
	defer func() { routeInterfaceKind = origKind }()
	routeInterfaceKind = func(string) string { return platform.EgressIfacePhysical }

	appProxy := model.ProxyConfig{Enabled: true, Type: "http", Host: "127.0.0.1", Port: "7890"}
	noProxy := model.ProxyConfig{}

	// 1) 应用内代理优先：不得再去读系统代理
	systemProxyForURL = func(string) *url.URL {
		t.Fatal("应用内代理启用时不应读取系统代理")
		return nil
	}
	client, egress := ipQueryClient(appProxy)
	if egress != EgressAppProxy {
		t.Fatalf("app 代理启用时 egress = %q, want %q", egress, EgressAppProxy)
	}
	if got := transportProxy(t, client); got != "127.0.0.1:7890" {
		t.Fatalf("app 代理地址 = %q, want 127.0.0.1:7890", got)
	}

	// 2) 应用代理未启用 → 跟随系统代理
	systemProxyForURL = func(string) *url.URL {
		return &url.URL{Scheme: "http", Host: "127.0.0.1:7897"}
	}
	client, egress = ipQueryClient(noProxy)
	if egress != EgressSystemProxy {
		t.Fatalf("系统代理可用时 egress = %q, want %q", egress, EgressSystemProxy)
	}
	if got := transportProxy(t, client); got != "127.0.0.1:7897" {
		t.Fatalf("系统代理地址 = %q, want 127.0.0.1:7897", got)
	}

	// 3) 都没有 → 直连（Transport.Proxy 必须是 nil，不能回退环境变量）
	systemProxyForURL = func(string) *url.URL { return nil }
	client, egress = ipQueryClient(noProxy)
	if egress != EgressDirect {
		t.Fatalf("无代理时 egress = %q, want %q", egress, EgressDirect)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("直连 Transport 类型 = %T, want *http.Transport", client.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("直连时 Proxy 必须为 nil")
	}

	// 4) 默认路由出口是隧道（TUN 模式）→ 标成 tunnel 而不是 direct。
	//    此时 HTTP 层看不到任何代理，只能靠接口类别判断。
	routeInterfaceKind = func(string) string { return platform.EgressIfaceTunnel }
	client, egress = ipQueryClient(noProxy)
	if egress != EgressTunnel {
		t.Fatalf("隧道出口时 egress = %q, want %q", egress, EgressTunnel)
	}
	// 隧道场景 HTTP 层没有代理：仍用直连客户端，只改出口标识
	if tr, ok := client.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatal("隧道出口不应设置 HTTP 代理")
	}

	// 5) PPPoE 拨号链路不算隧道：那是本应用自己拨的号
	routeInterfaceKind = func(string) string { return platform.EgressIfacePPP }
	if _, egress = ipQueryClient(noProxy); egress != EgressDirect {
		t.Fatalf("PPP 出口时 egress = %q, want %q", egress, EgressDirect)
	}
}

// transportProxy 取客户端对 ipQueryURL 实际会使用的代理主机。
func transportProxy(t *testing.T, c *http.Client) string {
	t.Helper()
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("Transport = %T, Proxy = %v; want *http.Transport with Proxy", c.Transport, tr)
	}
	req, err := http.NewRequest(http.MethodGet, ipQueryURL, nil)
	if err != nil {
		t.Fatalf("构造请求: %v", err)
	}
	u, err := tr.Proxy(req)
	if err != nil {
		t.Fatalf("解析代理: %v", err)
	}
	if u == nil {
		return ""
	}
	return u.Host
}

// TestWebcheckClientFor 测速 / IP 查询的出口跟随设置内的代理开关：
// 未启用 = 直连（Transport.Proxy 显式 nil，系统环境变量代理也不读）；
// 启用 = 走 proxy.Func，请求经该代理转发，命中绕过列表的目标仍直连。
func TestWebcheckClientFor(t *testing.T) {
	// 未启用：即使填了代理地址也保持直连
	c := webcheckClientFor(model.ProxyConfig{Type: "http", Host: "10.255.255.1", Port: "8080"})
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport 类型 = %T, want *http.Transport", c.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("代理未启用时必须直连（Proxy 为 nil）")
	}

	// 启用：请求必须经代理转发，不得直达目标
	var proxyHits int
	var directHits int
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer proxySrv.Close()
	pu, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatalf("解析代理地址: %v", err)
	}
	host, port, err := net.SplitHostPort(pu.Host)
	if err != nil {
		t.Fatalf("拆分代理地址: %v", err)
	}
	cfg := model.ProxyConfig{Enabled: true, Type: "http", Host: host, Port: port}

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	resp, err := webcheckClientFor(cfg).Get(target.URL + "/probe")
	if err != nil {
		t.Fatalf("经代理请求失败: %v", err)
	}
	resp.Body.Close()
	if proxyHits != 1 || directHits != 0 {
		t.Fatalf("启用代理后请求应只经过代理：proxyHits=%d directHits=%d", proxyHits, directHits)
	}

	// 命中绕过列表的目标仍直连：代理侧不应再收到请求
	bypassCfg := cfg
	bypassCfg.Bypass = []string{host}
	resp, err = webcheckClientFor(bypassCfg).Get(target.URL + "/probe")
	if err != nil {
		t.Fatalf("绕过目标的请求失败: %v", err)
	}
	resp.Body.Close()
	if proxyHits != 1 || directHits != 1 {
		t.Fatalf("命中绕过列表的请求应直连：proxyHits=%d directHits=%d", proxyHits, directHits)
	}
}
