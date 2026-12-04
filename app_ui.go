package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Lexo0522/one-key-dialer/internal/i18n"
	"github.com/Lexo0522/one-key-dialer/internal/ipc"
	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// UIApp 是 UI 进程的 Wails 绑定门面:方法名/签名与代理进程的 App 完全一致,
// 全部经命名管道转发给代理执行;代理事件桥接进 Wails 事件总线。
// 前端通过自动生成的绑定调用本结构,无需任何改动。
type UIApp struct {
	ctx    context.Context
	client *ipc.Client

	quitOnce sync.Once
	// windowShown/closing 会被 IPC 读循环、Wails 主线程、JS 绑定调用三个
	// goroutine 并发访问,必须原子化。
	windowShown atomic.Bool
	// closing 置位后窗口正在销毁、进程即将退出:此后到达的 sys:show
	// 不得再触碰已销毁的窗口句柄。
	closing atomic.Bool

	// bootReady 标记「DOM 已就绪」:Wails 的 OnStartup 早于 WebView2 环境
	// 创建,环境创建若因用户数据目录锁竞争失败(上一实例刚关闭数秒内重启
	// 的典型场景),startup 里的一切都不能证明窗口可用。回执与 sys:show
	// 响应以 bootReady 为前提,杜绝向代理谎报「窗口已浮现」。
	bootReady atomic.Bool
	// bootDone 供启动看门狗等待;DOM 就绪或进入关闭流程时关闭一次。
	bootDone chan struct{}
	bootOnce sync.Once
}

func newUIApp(client *ipc.Client) *UIApp {
	return &UIApp{client: client, bootDone: make(chan struct{})}
}

// ============================ 生命周期 ============================

// startup Wails 启动回调:接入事件桥。注意此处早于 WebView2 环境创建,
// 一切「窗口已可用」的信号都只能等 domReady。
func (u *UIApp) startup(ctx context.Context) {
	u.ctx = ctx
	u.windowShown.Store(true)

	u.client.OnEvent = func(event string, payload json.RawMessage) {
		switch event {
		case SysEventShow:
			if u.closing.Load() {
				// 窗口正在销毁:触碰已失效的窗口句柄无意义且危险
				return
			}
			if !u.bootReady.Load() {
				// WebView2 尚未就绪:无法唤窗也不回执,让代理的自愈链
				// 继续按轮次驱动,而不是被谎报的回执提前收工。
				return
			}
			u.windowShown.Store(true)
			if u.ctx == nil {
				return
			}
			runtime.WindowShow(u.ctx)
			runtime.WindowUnminimise(u.ctx)
			// 异步回执「窗口已浮现」:本回调跑在 IPC 读循环 goroutine 里,
			// 同步 Call 会阻塞应答分发造成自死锁,必须另起 goroutine。
			go func() {
				_, _ = u.client.CallTimeout(2*time.Second, "ReportWindowShown")
			}()
		case SysEventQuit:
			u.quit()
		default:
			if u.closing.Load() {
				return
			}
			runtime.EventsEmit(u.ctx, event, payload)
		}
	}
	// 代理退出(含托盘退出/更新重启/崩溃)后,UI 进程没有存在意义,随即退出
	u.client.OnDisconnect = u.quit

	u.syncLocalLang()
}

// domReady Wails DOM 就绪回调:webview 存活且页面已加载,此刻窗口必然
// 可用——在这里向代理回执才是诚实信号。此前回执挂在 startup 上,会在
// WebView2 环境创建失败时谎报成功,自愈链提前收工,窗口永远出不来。
func (u *UIApp) domReady(ctx context.Context) {
	if u.closing.Load() {
		return
	}
	u.bootReady.Store(true)
	u.windowShown.Store(true)
	u.bootOnce.Do(func() { close(u.bootDone) })
	go func() {
		_, _ = u.client.CallTimeout(2*time.Second, "ReportWindowShown")
	}()
}

// shutdown Wails 停机回调:断开管道。
func (u *UIApp) shutdown(ctx context.Context) {
	u.closing.Store(true)
	u.client.Close()
}

// beforeClose 关闭窗口 = 退出 UI 进程(代理继续在托盘驻留)。
// 返回 false 放行默认关闭,wails.Run 随之返回、进程结束。
func (u *UIApp) beforeClose(ctx context.Context) bool {
	u.closing.Store(true)
	u.windowShown.Store(false)
	// 解除启动看门狗:快速关窗时 DOM 可能尚未就绪,进程本身正在正常退出,
	// 不能让看门狗再插一脚。
	u.bootOnce.Do(func() { close(u.bootDone) })
	// 立即断开管道:从关闭动作发生的一刻起,代理就该把本进程从在线
	// UI 中剔除。否则在 WebView2 销毁等退出收尾期间(可达数秒),代理
	// 仍把本进程计为在线,托盘「显示窗口」的 sys:show 广播会喂进
	// closing 的死连接被静默吞掉,窗口唤不出来。Close 幂等,shutdown
	// 里重复调用无副作用。
	u.client.Close()
	return false
}

// quit 退出 UI 进程(幂等)。
func (u *UIApp) quit() {
	u.quitOnce.Do(func() {
		if u.ctx != nil {
			runtime.Quit(u.ctx)
			return
		}
		os.Exit(0)
	})
}

// syncLocalLang 让 UI 进程内跑的后端文案(文件对话框标题等)与代理的语言一致。
func (u *UIApp) syncLocalLang() {
	raw, err := u.client.Call("GetUILang")
	if err != nil {
		return
	}
	var lp LangPayload
	if json.Unmarshal(raw, &lp) != nil {
		return
	}
	if lp.Auto {
		i18n.SetLang("auto")
	} else if lp.Lang != "" {
		i18n.SetLang(lp.Lang)
	}
}

// ============================ 管道转发辅助 ============================

func (u *UIApp) call(method string, args ...any) (json.RawMessage, error) {
	return u.client.Call(method, args...)
}

// callInto 调用并把结果解码进 out。
func (u *UIApp) callInto(method string, out any, args ...any) error {
	raw, err := u.client.Call(method, args...)
	if err != nil {
		return err
	}
	if raw == nil || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// ============================ 绑定方法转发 ============================

func (u *UIApp) Bootstrap() AppState {
	var st AppState
	if err := u.callInto("Bootstrap", &st); err != nil {
		return AppState{}
	}
	return st
}

func (u *UIApp) SetUILang(lang string) string {
	i18n.SetLang(lang) // UI 进程本地文案(对话框标题)同步切换
	var out string
	if err := u.callInto("SetUILang", &out, lang); err != nil {
		return ""
	}
	return out
}

func (u *UIApp) GetUILang() LangPayload {
	var lp LangPayload
	if err := u.callInto("GetUILang", &lp); err != nil {
		return LangPayload{}
	}
	return lp
}

func (u *UIApp) SaveSettings(next model.Settings) {
	_, _ = u.call("SaveSettings", next)
}

func (u *UIApp) GetProxyCredential() ProxyCredentialDTO {
	var out ProxyCredentialDTO
	if err := u.callInto("GetProxyCredential", &out); err != nil {
		return ProxyCredentialDTO{}
	}
	return out
}

func (u *UIApp) SaveProxyCredential(username, password string) bool {
	var ok bool
	if err := u.callInto("SaveProxyCredential", &ok, username, password); err != nil {
		return false
	}
	return ok
}

func (u *UIApp) ClearProxyCredential() bool {
	var ok bool
	if err := u.callInto("ClearProxyCredential", &ok); err != nil {
		return false
	}
	return ok
}

func (u *UIApp) SetAutoStart(enabled bool) bool {
	var ok bool
	if err := u.callInto("SetAutoStart", &ok, enabled); err != nil {
		return false
	}
	return ok
}

// ============================ 宽带账号 ============================

func (u *UIApp) GetBroadband() BroadbandCredentialDTO {
	var out BroadbandCredentialDTO
	if err := u.callInto("GetBroadband", &out); err != nil {
		return BroadbandCredentialDTO{}
	}
	return out
}

func (u *UIApp) SaveBroadband(username, password string) bool {
	var ok bool
	if err := u.callInto("SaveBroadband", &ok, username, password); err != nil {
		return false
	}
	return ok
}

// Dial 用已保存的宽带凭据拨号（代理侧完成，密码不出后端）。
func (u *UIApp) Dial() bool {
	var ok bool
	if err := u.callInto("Dial", &ok); err != nil {
		return false
	}
	return ok
}

func (u *UIApp) Disconnect() bool {
	var ok bool
	if err := u.callInto("Disconnect", &ok); err != nil {
		return false
	}
	return ok
}

// ============================ 拨号设备 ============================

func (u *UIApp) DiagListDevices() []DeviceOption {
	var out []DeviceOption
	if err := u.callInto("DiagListDevices", &out); err != nil {
		return []DeviceOption{}
	}
	return out
}

func (u *UIApp) DiagSelectDevice(port, device string, rewrite bool) string {
	var out string
	if err := u.callInto("DiagSelectDevice", &out, port, device, rewrite); err != nil {
		return ""
	}
	return out
}

// ============================ 诊断 / 连接详情 ============================

// ClearBroadband 清空已保存的宽带凭据（代理侧异步落盘）。
func (u *UIApp) ClearBroadband() bool {
	var ok bool
	if err := u.callInto("ClearBroadband", &ok); err != nil {
		return false
	}
	return ok
}

// PppStats 返回当前 PPP 连接的链路级详情。
func (u *UIApp) PppStats() PppStatsDTO {
	var out PppStatsDTO
	if err := u.callInto("PppStats", &out); err != nil {
		return PppStatsDTO{}
	}
	return out
}

// EthLinks 返回物理以太网口的插线状态。
func (u *UIApp) EthLinks() []EthLinkDTO {
	var out []EthLinkDTO
	if err := u.callInto("EthLinks", &out); err != nil {
		return []EthLinkDTO{}
	}
	return out
}

// DiagRun 受理一次一键诊断；结果经 app:diag 事件逐条推送。
func (u *UIApp) DiagRun() bool {
	var ok bool
	if err := u.callInto("DiagRun", &ok); err != nil {
		return false
	}
	return ok
}

// ============================ WiFi / 门户认证 ============================

func (u *UIApp) WifiStatus() WifiStatusDTO {
	var out WifiStatusDTO
	if err := u.callInto("WifiStatus", &out); err != nil {
		return WifiStatusDTO{}
	}
	return out
}

func (u *UIApp) WifiAvailable() bool {
	var ok bool
	if err := u.callInto("WifiAvailable", &ok); err != nil {
		return false
	}
	return ok
}

func (u *UIApp) WifiScan(force bool) []WifiNetworkDTO {
	var out []WifiNetworkDTO
	if err := u.callInto("WifiScan", &out, force); err != nil {
		return []WifiNetworkDTO{}
	}
	return out
}

// WifiConnect 连接耗时最长约 15 秒,代理侧异步执行,这里立即返回受理结果。
func (u *UIApp) WifiConnect(ssid, password string) bool {
	var ok bool
	if err := u.callInto("WifiConnect", &ok, ssid, password); err != nil {
		return false
	}
	return ok
}

func (u *UIApp) WifiDisconnect() bool {
	var ok bool
	if err := u.callInto("WifiDisconnect", &ok); err != nil {
		return false
	}
	return ok
}

func (u *UIApp) GetPortalCredential() PortalCredentialDTO {
	var out PortalCredentialDTO
	if err := u.callInto("GetPortalCredential", &out); err != nil {
		return PortalCredentialDTO{}
	}
	return out
}

func (u *UIApp) SavePortalCredential(username, password string) bool {
	var ok bool
	if err := u.callInto("SavePortalCredential", &ok, username, password); err != nil {
		return false
	}
	return ok
}

// TestPortalAuth 同步执行一次完整认证流程(约 3-10 秒,低于管道 20 秒超时)。
func (u *UIApp) TestPortalAuth() PortalTestResult {
	var out PortalTestResult
	if err := u.callInto("TestPortalAuth", &out); err != nil {
		return PortalTestResult{}
	}
	return out
}

// ============================ 网站测速 / IP 信息 ============================

// SiteLatencyCheck 批量网站测速；urls 来自前端测试点配置。约 1-4.5 秒。
func (u *UIApp) SiteLatencyCheck(urls []string) []SiteLatencyDTO {
	var out []SiteLatencyDTO
	if err := u.callInto("SiteLatencyCheck", &out, urls); err != nil {
		return []SiteLatencyDTO{}
	}
	return out
}

// GetIPInfo 查询公网出口 IP 与归属信息（约 1-8 秒；系统代理为 PAC 时
// 需先由 WinHTTP 下载并执行脚本，最坏约 15 秒，仍在 20 秒管道超时内）。
func (u *UIApp) GetIPInfo() IPInfoDTO {
	var out IPInfoDTO
	if err := u.callInto("GetIPInfo", &out); err != nil {
		return IPInfoDTO{}
	}
	return out
}

func (u *UIApp) CheckUpdate(interactive bool) {
	_, _ = u.call("CheckUpdate", interactive)
}

func (u *UIApp) DownloadUpdate() {
	_, _ = u.call("DownloadUpdate")
}

func (u *UIApp) CancelUpdateDownload() {
	_, _ = u.call("CancelUpdateDownload")
}

func (u *UIApp) InstallUpdate() {
	_, _ = u.call("InstallUpdate")
}

func (u *UIApp) OpenReleasePage(url string) {
	_, _ = u.call("OpenReleasePage", url)
}

// UpdateBusy 查询代理侧更新是否进行中。
func (u *UIApp) UpdateBusy() bool {
	var busy bool
	if err := u.callInto("UpdateBusy", &busy); err != nil {
		return false
	}
	return busy
}

// ============================ 窗口 / 退出 ============================

// ShowWindow 显示本进程的窗口。
func (u *UIApp) ShowWindow() {
	if u.closing.Load() {
		return
	}
	u.windowShown.Store(true)
	if u.ctx == nil {
		return
	}
	runtime.WindowShow(u.ctx)
	runtime.WindowUnminimise(u.ctx)
}

// HideWindow 窗口消失即 UI 进程退出:直接结束本进程,
// 代理进程继续在托盘驻留(内存随之释放)。
func (u *UIApp) HideWindow() { u.quit() }

// IsWindowVisible 窗口是否可见。
func (u *UIApp) IsWindowVisible() bool { return u.windowShown.Load() }

// ExitProgram 通知代理有序退出(托盘退出/更新安装),随后本进程退出。
func (u *UIApp) ExitProgram() {
	// 代理退出前不会应答,用短超时 fire-and-forget
	_, _ = u.client.CallTimeout(2*time.Second, "ExitProgram")
	u.quit()
}
