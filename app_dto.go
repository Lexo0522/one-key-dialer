package main

import (
	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/Lexo0522/one-key-dialer/internal/service"
)

// app_dto.go：Wails 绑定门面的全部数据传输对象（DTO）。
//
// 前后端事件 / 方法签名里出现的可序列化结构体集中在此；行为实现保留在
// app.go / app_diag.go / app_ui.go / app_internal.go 中。

// BroadbandCredentialDTO 宽带拨号凭据视图（明文密码不出后端）。
type BroadbandCredentialDTO struct {
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
}

// ProxyCredentialDTO 代理认证凭据视图（明文密码不出后端）。
type ProxyCredentialDTO struct {
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
}

// AppState 前端首帧需要的全部状态。
type AppState struct {
	Version          string                 `json:"version"`
	DisplayVersion   string                 `json:"displayVersion"`
	Settings         model.Settings         `json:"settings"`
	Broadband        BroadbandCredentialDTO `json:"broadband"`
	Online           bool                   `json:"online"`
	SysOnline        bool                   `json:"sysOnline"`
	Logs             []service.LogLine      `json:"logs"`
	AutoStartEnabled bool                   `json:"autoStartEnabled"`
	Theme            string                 `json:"theme"`
	Lang             string                 `json:"lang"`
	DataDir          string                 `json:"dataDir"`
	UpdatesDir       string                 `json:"updatesDir"`
	// Traffic 流量统计快照：UI 进程是按窗口生命周期存亡的（关窗即退出、
	// 再次打开是新进程），会话累计 / 峰值 / 10 分钟采样必须由代理进程
	// 持有并在首帧回灌，否则每次打开窗口统计都会从零开始，与托盘
	// tooltip 的累计值互相矛盾。
	Traffic TrafficDTO `json:"traffic"`
	// Quality 链路质量窗口统计：时延 / 抖动 / 丢包，由监控循环周期采样。
	// 与流量一样归属代理进程，UI 重开时首帧回灌，避免空白一分钟后才有值。
	Quality QualityDTO `json:"quality"`
}

// QualityDTO 链路质量快照。
type QualityDTO struct {
	LatencyMs int64  `json:"latencyMs"` // 窗口内平均往返时延
	JitterMs  int64  `json:"jitterMs"`  // 相邻样本时延差的平均值
	LossPct   int64  `json:"lossPct"`   // 窗口内丢包占比（0-100）
	Source    string `json:"source"`    // 时延口径：icmp / icmp-peer / http
}

// TrafficSampleDTO 一次速率采样点（速率为 B/s，不是累计字节）。
type TrafficSampleDTO struct {
	T    int64 `json:"t"`    // 采样时刻，Unix 毫秒
	Down int64 `json:"down"` // 下行 B/s
	Up   int64 `json:"up"`   // 上行 B/s
}

// TrafficDTO 流量统计快照。
type TrafficDTO struct {
	SessionDown int64              `json:"sessionDown"` // 本次连接累计下行字节
	SessionUp   int64              `json:"sessionUp"`   // 本次连接累计上行字节
	PeakDown    int64              `json:"peakDown"`    // 本次连接下行峰值 B/s
	PeakUp      int64              `json:"peakUp"`      // 本次连接上行峰值 B/s
	Samples     []TrafficSampleDTO `json:"samples"`     // 近 10 分钟滚动窗口，升序
}

// 流量窗口参数与前端 store.js 的 SNIFF_WINDOW_MS / SNIFF_MAX_POINTS 保持一致。
const (
	trafficWindowMs   = 10 * 60 * 1000
	trafficMaxSamples = 620
)

// StatusPayload 连接状态事件负载。
// SysOnline 表示系统已联网（非本应用拨号，任意出口：网口直连 / WiFi / VPN），
// 流量监控按 Online ∨ SysOnline 的"有效在线"口径放行——用户此时确实在上网，
// 速率与会话流量必须记录。注意它不是拨号预检的依据（那要求网口直连）。
type StatusPayload struct {
	Online    bool   `json:"online"`
	SysOnline bool   `json:"sysOnline,omitempty"`
	Phase     string `json:"phase"`
}

// SpeedPayload 速率事件负载。
// Session* / Peak* 是代理进程持有的权威累计值：UI 用它们直接覆盖本地状态，
// 而不是按事件自增（关窗再开、采样间隔抖动都不会让统计失真）。
type SpeedPayload struct {
	Down        int64 `json:"down"`
	Up          int64 `json:"up"`
	SessionDown int64 `json:"sessionDown"`
	SessionUp   int64 `json:"sessionUp"`
	PeakDown    int64 `json:"peakDown"`
	PeakUp      int64 `json:"peakUp"`
}

// LangPayload 界面语言状态：生效语言 / 系统语言 / 是否跟随系统。
type LangPayload struct {
	Lang   string `json:"lang"`
	System string `json:"system"`
	Auto   bool   `json:"auto"`
}

// WifiNetworkDTO 前端 WiFi 扫描行。
type WifiNetworkDTO struct {
	Ssid          string `json:"ssid"`
	SignalQuality int    `json:"signalQuality"` // 0-100
	Secured       bool   `json:"secured"`
	Connected     bool   `json:"connected"`
	HasProfile    bool   `json:"hasProfile"`
	Auth          string `json:"auth"`
}

// WifiStatusDTO 前端 WiFi 状态（含可用性与自动连接配置回显）。
// Phase 是 OS 接口的瞬时阶段（idle/connecting/connected/disconnecting），
// 仅用于展示：网卡自发重连/漫游时也会是 connecting。
// Busy 才是按钮可用性的依据：仅本应用发起的连接/断开流程为真。
type WifiStatusDTO struct {
	Available     bool   `json:"available"`
	Connected     bool   `json:"connected"`
	Ssid          string `json:"ssid"`
	SignalQuality int    `json:"signalQuality"`
	Phase         string `json:"phase"`
	Busy          bool   `json:"busy"`
	AutoConnect   bool   `json:"autoConnect"`
	PreferredSsid string `json:"preferredSsid"`
}

// PortalCredentialDTO 门户认证凭据视图（明文密码不出后端）。
type PortalCredentialDTO struct {
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
}

// PortalTestResult 手动测试门户认证的结果（Detail 为多行分步明细）。
type PortalTestResult struct {
	Ok     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// SiteLatencyDTO 网站测速单站点结果；LatencyMs 为 -1 表示失败或超时。
// 站点列表由前端配置（settings.speedSites），按 URL 对应回结果。
type SiteLatencyDTO struct {
	Url       string `json:"url"`
	LatencyMs int64  `json:"latencyMs"`
}

// IPInfoDTO 公网出口 IP 与归属信息。
// 出口口径（逐级回退）：应用内代理 → 系统代理（固定代理 / PAC / WPAD）→
// 隧道（TUN 模式 VPN）→ 直连；
// 测速不跟随系统代理。Egress 回显本次查询实际走的出口，界面据此标识，
// 不能把「应用代理开关」当成「系统当前出口」。
type IPInfoDTO struct {
	Ip         string `json:"ip"`
	Country    string `json:"country"`
	RegionName string `json:"regionName"`
	City       string `json:"city"`
	Isp        string `json:"isp"`
	As         string `json:"as"`
	Timezone   string `json:"timezone"`
	LocalIp    string `json:"localIp"`
	// ViaProxy 兼容字段，等价于 Egress != direct。
	ViaProxy bool `json:"viaProxy"`
	// Egress 出口标识：direct | app-proxy | system-proxy。
	Egress string `json:"egress"`
}

// UpdatePayload 更新流程事件负载。
// Kind: checking | result | status | progress | canceled | error | done | installing。
// Stage: UpdateStage* 之一，用于区分同一条进度通道上的不同阶段。
// Interactive 标记本次检查由用户主动发起（托盘菜单 / 设置页按钮）：前端据此
// 决定「无新版」结果是否弹出提示——静默检查只需要它复位「正在检查更新…」。
type UpdatePayload struct {
	Kind            string `json:"kind"`
	Stage           string `json:"stage,omitempty"`
	Message         string `json:"message"`
	Title           string `json:"title"`
	Body            string `json:"body"`
	Tray            bool   `json:"tray"`
	Interactive     bool   `json:"interactive,omitempty"`
	Downloaded      int64  `json:"downloaded"`
	Total           int64  `json:"total"`
	UpdateAvailable bool   `json:"updateAvailable"`
	CanInstall      bool   `json:"canInstall"`
	AssetName       string `json:"assetName"`
	AssetSize       int64  `json:"assetSize"`
	ReleaseURL      string `json:"releaseUrl"`
	Path            string `json:"path"`
}

// DeviceOption 可选择的 PPPoE 设备。
type DeviceOption struct {
	Port     string `json:"port"`
	Device   string `json:"device"`
	Existing bool   `json:"existing"`
	Default  bool   `json:"default"`
	Current  bool   `json:"current"`
}
