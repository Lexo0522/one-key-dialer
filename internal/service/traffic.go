package service

import (
	"sync"

	"github.com/Lexo0522/one-key-dialer/internal/i18n"
	"github.com/Lexo0522/one-key-dialer/internal/platform"
)

// TrafficSampler 采样流量计数器并直接产出增量。
//
// 数据源分两级，语义不同：
//   - 在线时用 DialTrafficCounters（PPP 层，本次连接累计），与「本次连接累计」
//     的展示语义一致，且不会有重复计数；
//   - 离线时退回 HostTrafficCounters（主机聚合），仅用于托盘的即时速率。
//
// 增量在这里算而不是在上层算，因为两种源的 32 位回绕行为不同：PPP 是单个
// 计数器，可按模 2^32 求增量；主机聚合由多行相加而成，回绕步长不可预测，
// 只能重建基线。
type TrafficSampler struct {
	onWarn    func(string)
	entryName string
	online    func() bool

	// 可替换以便测试；为 nil 时用 platform 实现。
	dialCounters func(string) (int64, int64, bool)
	hostCounters func() (int64, int64, bool)

	mu       sync.Mutex
	warned   bool
	src      string // srcDial / srcHost；空表示尚未建立基线
	lastRecv int64
	lastSent int64
}

const (
	srcDial = "dial"
	srcHost = "host"
)

// NewTrafficSampler 构造采样器。entryName 为拨号连接名，online 用于选择数据源。
func NewTrafficSampler(onWarn func(string), entryName string, online func() bool) *TrafficSampler {
	return &TrafficSampler{
		onWarn:       onWarn,
		entryName:    entryName,
		online:       online,
		dialCounters: platform.DialTrafficCounters,
		hostCounters: platform.HostTrafficCounters,
	}
}

// Sample 返回自上次调用以来的收发字节增量。
// ok=false 表示计数器读取失败，调用方应按「不可用」处理而不是按零速率处理。
func (t *TrafficSampler) Sample() (down, up int64, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	src, recv, sent, ok := t.read()
	if !ok {
		return 0, 0, false
	}

	// 首次采样或数据源切换：只建立基线，本次不产出增量
	if src != t.src {
		t.src, t.lastRecv, t.lastSent = src, recv, sent
		return 0, 0, true
	}

	switch {
	case recv >= t.lastRecv && sent >= t.lastSent:
		down, up = recv-t.lastRecv, sent-t.lastSent
	case src == srcDial:
		// PPP 计数器是单个 32 位值，回绕可按模 2^32 求增量；
		// 求不出合理增量说明连接被重建，按基线重置处理。
		d, okd := wrapDelta(recv, t.lastRecv)
		u, oku := wrapDelta(sent, t.lastSent)
		if !okd || !oku {
			t.lastRecv, t.lastSent = recv, sent
			return 0, 0, true
		}
		down, up = d, u
	default:
		// 主机聚合值由多个 32 位计数器相加而成，回绕步长不可预测，只重建基线
		t.lastRecv, t.lastSent = recv, sent
		return 0, 0, true
	}

	t.lastRecv, t.lastSent = recv, sent
	return down, up, true
}

// read 选择一个数据源并读取绝对计数器。
func (t *TrafficSampler) read() (src string, recv, sent int64, ok bool) {
	if t.online != nil && t.online() {
		if r, s, okDial := t.dialCounters(t.entryName); okDial {
			return srcDial, r, s, true
		}
	}
	r, s, okHost := t.hostCounters()
	if !okHost {
		t.warnOnce(i18n.Tf("traffic.readFailed", "iphlpapi"))
		return "", 0, 0, false
	}
	t.warned = false
	return srcHost, r, s, true
}

// wrapDelta 求 cur 相对 last 的增量，允许跨一次 32 位回绕。
// 超出 2^32 的差值不可能是回绕，判为计数器被重置。
func wrapDelta(cur, last int64) (int64, bool) {
	if cur >= last {
		return cur - last, true
	}
	const wrap = int64(1) << 32
	d := cur + wrap - last
	if d < 0 || d >= wrap {
		return 0, false
	}
	return d, true
}

func (t *TrafficSampler) warnOnce(message string) {
	if t.onWarn == nil || t.warned {
		return
	}
	t.warned = true
	t.onWarn(message)
}
