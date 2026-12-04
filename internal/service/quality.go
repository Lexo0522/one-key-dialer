package service

import (
	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/Lexo0522/one-key-dialer/internal/platform"
)

// 链路质量采样：时延 / 抖动 / 丢包。
//
// 单次 ICMP 的可达性判定已由探测流程覆盖，这里要的是「趋势」：连续的
// 往返时延与失败比例。目标选择要防一个坑——不少网络对公网 ICMP 全丢
// （实测某些线路对 223.5.5.5 100% 丢包），此时若只打公网目标，界面会长期
// 显示 100% 丢包，而链路本身是好的。所以按三级回退取第一个可用的口径。

const (
	// qualityIntervalMs 采样间隔：5 秒一次，12 个样本 ≈ 1 分钟窗口。
	qualityIntervalMs = 5000
	// qualityWindowSize 统计窗口内的样本数。
	qualityWindowSize = 12
	// latencyIcmpTimeoutMs 单次 ICMP 等待上限，比可达性判定（1000ms）略松，
	// 避免把偶发排队抖动误判成丢包。
	latencyIcmpTimeoutMs = 1200
)

// 时延口径来源，供日志与排查区分。
const (
	LatencySourceICMP     = "icmp"      // 探测主机（公网时延）
	LatencySourceICMPPeer = "icmp-peer" // 拨号对端（链路时延）
	LatencySourceHTTP     = "http"      // HTTP 探测耗时（ICMP 全被拦时兜底）
)

// LatencyProbe 测量一次往返时延，返回时延、口径来源与是否成功。
func LatencyProbe(cfg model.ProbeConfig) (rttMs int64, source string, ok bool) {
	if rtt, okICMP := platform.IcmpProbe(cfg.Host, latencyIcmpTimeoutMs); okICMP {
		return int64(rtt), LatencySourceICMP, true
	}
	// 公网 ICMP 被拦时改打拨号对端：这一跳一定在本链路上，
	// 能反映 PPPoE 链路自身的时延与抖动。
	if st := platform.ConnectionStats(model.ConnectionName); st != nil && st.ServerIP != "" {
		if rtt, okPeer := platform.IcmpProbe(st.ServerIP, latencyIcmpTimeoutMs); okPeer {
			return int64(rtt), LatencySourceICMPPeer, true
		}
	}
	// 最后兜底：HTTP 探测耗时。含 DNS/TCP 开销，绝对值偏大但趋势可用。
	if out := ConfirmDetailed(cfg.OneShot(), "latency"); out.OK {
		return out.DurationMs, LatencySourceHTTP, true
	}
	return 0, "", false
}

// QualitySample 滑动窗口内的链路质量。
type QualitySample struct {
	LatencyMs int64  `json:"latencyMs"` // 窗口内成功样本的平均时延
	JitterMs  int64  `json:"jitterMs"`  // 相邻成功样本时延差的平均值
	LossPct   int64  `json:"lossPct"`   // 窗口内失败占比（0-100）
	Source    string `json:"source"`    // 最近一次样本的时延口径
}

// qualityTracker 维护最近若干个样本并给出窗口统计。
type qualityTracker struct {
	oks  []bool
	rtts []int64
	src  string
}

// record 记录一个样本并返回当前窗口统计。
func (q *qualityTracker) record(rttMs int64, src string, ok bool) QualitySample {
	if len(q.oks) >= qualityWindowSize {
		q.oks = q.oks[1:]
	}
	q.oks = append(q.oks, ok)
	if ok {
		if len(q.rtts) >= qualityWindowSize {
			q.rtts = q.rtts[1:]
		}
		q.rtts = append(q.rtts, rttMs)
		q.src = src
	}
	return q.snapshot()
}

// snapshot 计算当前窗口统计，不改变窗口内容。
func (q *qualityTracker) snapshot() QualitySample {
	out := QualitySample{Source: q.src}
	if n := len(q.oks); n > 0 {
		fails := 0
		for _, ok := range q.oks {
			if !ok {
				fails++
			}
		}
		out.LossPct = int64(fails) * 100 / int64(n)
	}
	if n := len(q.rtts); n > 0 {
		var sum int64
		for _, v := range q.rtts {
			sum += v
		}
		out.LatencyMs = sum / int64(n)
		if n > 1 {
			// 抖动取相邻样本差值的平均绝对值：比最大差值稳定，
			// 又能反映「忽快忽慢」的程度。
			var dev int64
			for i := 1; i < n; i++ {
				d := q.rtts[i] - q.rtts[i-1]
				if d < 0 {
					d = -d
				}
				dev += d
			}
			out.JitterMs = dev / int64(n-1)
		}
	}
	return out
}
