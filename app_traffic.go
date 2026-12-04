package main

import (
	"time"

	"github.com/Lexo0522/one-key-dialer/internal/service"
)

// app_traffic.go：会话流量统计的唯一持有者。
//
// UI 是按窗口生命周期存亡的独立进程（关窗即退出，再次打开是新进程），
// 因此流量统计不能只存在前端内存里——否则每次打开窗口「本次累计」都会
// 归零，而托盘 tooltip 用的是代理进程里的 sessionDown/sessionUp，仍然
// 连续增长，两者互相矛盾。这里把会话累计、峰值与 10 分钟采样窗口收敛到
// 代理进程，UI 首帧（Bootstrap）回灌、之后用速率事件里的权威累计值覆盖。

// recordTrafficLocked 把一次采样并入会话累计、峰值与滚动窗口。
// 调用方必须持有 a.mu。
func (a *App) recordTrafficLocked(s service.SpeedSample, nowMs int64) {
	a.sessionDown += s.DownDelta
	a.sessionUp += s.UpDelta
	if s.DownBytesPerSec > a.trafficPeakDown {
		a.trafficPeakDown = s.DownBytesPerSec
	}
	if s.UpBytesPerSec > a.trafficPeakUp {
		a.trafficPeakUp = s.UpBytesPerSec
	}
	a.trafficSamples = append(a.trafficSamples, TrafficSampleDTO{
		T:    nowMs,
		Down: s.DownBytesPerSec,
		Up:   s.UpBytesPerSec,
	})
	a.trimTrafficLocked(nowMs)
}

// trimTrafficLocked 丢弃窗口外的采样，并兜底截断长度上限。
// 正常在线时每轮只淘汰 0~1 个点，原地搬移的代价可以忽略。
func (a *App) trimTrafficLocked(nowMs int64) {
	cutoff := nowMs - trafficWindowMs
	drop := 0
	for drop < len(a.trafficSamples) && a.trafficSamples[drop].T < cutoff {
		drop++
	}
	if limitDrop := len(a.trafficSamples) - trafficMaxSamples; limitDrop > drop {
		drop = limitDrop
	}
	if drop > 0 {
		a.trafficSamples = append(a.trafficSamples[:0], a.trafficSamples[drop:]...)
	}
}

// resetTrafficLocked 清空本次会话统计（连接建立 / 断开时调用）。
// 调用方必须持有 a.mu。
func (a *App) resetTrafficLocked() {
	a.sessionDown, a.sessionUp = 0, 0
	a.trafficPeakDown, a.trafficPeakUp = 0, 0
	a.trafficSamples = nil
}

// speedPayload 组装速率事件负载：速率取本次采样，累计值取代理进程的权威快照。
// 采样失败（onSpeedUnavail）时速率传 0，累计值仍然保留，避免 UI 把统计清零。
func (a *App) speedPayload(down, up int64) SpeedPayload {
	a.mu.Lock()
	defer a.mu.Unlock()
	return SpeedPayload{
		Down:        down,
		Up:          up,
		SessionDown: a.sessionDown,
		SessionUp:   a.sessionUp,
		PeakDown:    a.trafficPeakDown,
		PeakUp:      a.trafficPeakUp,
	}
}

// trafficSnapshot 返回可安全序列化的统计快照（Bootstrap 使用）。
func (a *App) trafficSnapshot() TrafficDTO {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.trimTrafficLocked(time.Now().UnixMilli())
	samples := make([]TrafficSampleDTO, len(a.trafficSamples))
	copy(samples, a.trafficSamples)
	return TrafficDTO{
		SessionDown: a.sessionDown,
		SessionUp:   a.sessionUp,
		PeakDown:    a.trafficPeakDown,
		PeakUp:      a.trafficPeakUp,
		Samples:     samples,
	}
}
