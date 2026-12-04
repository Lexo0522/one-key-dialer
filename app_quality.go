package main

import "github.com/Lexo0522/one-key-dialer/internal/service"

// 链路质量视图：时延 / 抖动 / 丢包。
//
// 数据由监控循环的独立 goroutine 每 5 秒采一次、按 12 个样本（约 1 分钟）
// 的滑动窗口统计；这里只负责给首帧快照与事件负载提供一致的形状。

// qualitySnapshot 返回当前质量快照（无样本时为零值）。
func (a *App) qualitySnapshot() QualityDTO {
	a.mu.Lock()
	defer a.mu.Unlock()
	return qualityDTO(a.quality)
}

func qualityDTO(q service.QualitySample) QualityDTO {
	return QualityDTO{
		LatencyMs: q.LatencyMs,
		JitterMs:  q.JitterMs,
		LossPct:   q.LossPct,
		Source:    q.Source,
	}
}
