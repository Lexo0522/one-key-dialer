package service

import (
	"sync"
	"time"
)

// SpeedSample 一次速率采样。
type SpeedSample struct {
	DownBytesPerSec int64
	UpBytesPerSec   int64
	DownDelta       int64
	UpDelta         int64
}

// NetworkMonitorService 流量 / 在线时长 / 托盘提示的周期采样。
type NetworkMonitorService struct {
	isOnline func() bool
	// trafficSupplier 返回自上次调用以来的收发字节增量；ok=false 表示读取失败。
	trafficSupplier  func() (down, up int64, ok bool)
	connectTime      func() int64
	onSpeedSample    func(SpeedSample)
	onSpeedUnavail   func()
	onTooltipRefresh func()
	onUptimeTick     func(seconds int64)
	// qualitySupplier 测量一次往返时延；onQuality 接收窗口统计。
	// 两者都为 nil 时不启动质量采样（测试与无网卡环境可省略）。
	qualitySupplier func() (rttMs int64, source string, ok bool)
	onQuality       func(QualitySample)

	mu     sync.Mutex
	cancel chan struct{}
}

// NewNetworkMonitorService 构造网络监控服务。
func NewNetworkMonitorService(isOnline func() bool, trafficSupplier func() (int64, int64, bool),
	connectTime func() int64, onSpeedSample func(SpeedSample), onSpeedUnavail func(),
	onTooltipRefresh func(), onUptimeTick func(int64),
	qualitySupplier func() (int64, string, bool), onQuality func(QualitySample)) *NetworkMonitorService {
	return &NetworkMonitorService{
		isOnline:         isOnline,
		trafficSupplier:  trafficSupplier,
		connectTime:      connectTime,
		onSpeedSample:    onSpeedSample,
		onSpeedUnavail:   onSpeedUnavail,
		onTooltipRefresh: onTooltipRefresh,
		onUptimeTick:     onUptimeTick,
		qualitySupplier:  qualitySupplier,
		onQuality:        onQuality,
	}
}

// Start 启动 1 秒 tick。
func (m *NetworkMonitorService) Start() {
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
	cancel := make(chan struct{})
	m.cancel = cancel
	m.mu.Unlock()

	// 质量采样单独一条 goroutine：一次探测最长可能等到 ICMP 超时再回退
	// HTTP，不能和 1 秒 tick 的流量采样挤在同一个循环里。
	if m.qualitySupplier != nil && m.onQuality != nil {
		go m.runQuality(cancel)
	}

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var (
			lastSampleTick int64
			firstSample    = true
			lastOnline     = false
			failCount      int
			tick           int64
		)
		for {
			select {
			case <-cancel:
				return
			case <-ticker.C:
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						if m.onSpeedUnavail != nil {
							m.onSpeedUnavail()
						}
					}
				}()
				online := m.isOnline()
				if online && !lastOnline {
					firstSample = true
					failCount = 0
				}
				lastOnline = online

				// 离线时 1 秒一次的 tick 没有意义（采样本来 30 秒才做一次，
				// 在线时长恒为 0），降到 5 秒一跳，省掉无谓的唤醒与探测调用。
				if !online && tick%5 != 0 {
					tick++
					return
				}

				// 离线时降低采样频率，减少计数器读取与前端刷新开销
				interval := int64(3)
				if !online {
					interval = 30
				}
				if tick%interval == 0 {
					// 供应商返回的是「自上次调用以来的增量」，速率只需除以间隔
					dl, ul, ok := m.trafficSupplier()
					if ok {
						if firstSample {
							lastSampleTick = tick
							firstSample = false
						} else {
							elapsed := tick - lastSampleTick
							if elapsed < 1 {
								elapsed = 1
							}
							if m.onSpeedSample != nil {
								m.onSpeedSample(SpeedSample{
									DownBytesPerSec: dl / elapsed,
									UpBytesPerSec:   ul / elapsed,
									DownDelta:       dl,
									UpDelta:         ul,
								})
							}
							lastSampleTick = tick
						}
						failCount = 0
					} else {
						failCount++
						if failCount > 3 && online && m.onSpeedUnavail != nil {
							m.onSpeedUnavail()
						}
					}
				}

				if tick%3 == 0 && m.onTooltipRefresh != nil {
					m.onTooltipRefresh()
				}
				conn := m.connectTime()
				if m.onUptimeTick != nil {
					if online && conn > 0 {
						m.onUptimeTick((time.Now().UnixMilli() - conn) / 1000)
					} else {
						m.onUptimeTick(0)
					}
				}
				tick++
			}()
		}
	}()
}

// runQuality 周期性测量时延并统计窗口内的时延 / 抖动 / 丢包。
// 离线时不采样也不污染窗口：清空一次并推一个空样本，界面据此清掉旧值。
func (m *NetworkMonitorService) runQuality(cancel chan struct{}) {
	ticker := time.NewTicker(qualityIntervalMs * time.Millisecond)
	defer ticker.Stop()
	var tracker qualityTracker
	cleared := false
	for {
		select {
		case <-cancel:
			return
		case <-ticker.C:
		}
		func() {
			defer func() { _ = recover() }()
			if !m.isOnline() {
				if !cleared {
					tracker = qualityTracker{}
					m.onQuality(QualitySample{})
					cleared = true
				}
				return
			}
			cleared = false
			rtt, src, ok := m.qualitySupplier()
			m.onQuality(tracker.record(rtt, src, ok))
		}()
	}
}

// Stop 停止采样。
func (m *NetworkMonitorService) Stop() {
	m.mu.Lock()
	if m.cancel != nil {
		close(m.cancel)
		m.cancel = nil
	}
	m.mu.Unlock()
}
