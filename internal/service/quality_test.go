package service

import "testing"

// 窗口统计：均值时延、相邻差抖动、丢包比例。
func TestQualityTrackerStats(t *testing.T) {
	var q qualityTracker
	for _, v := range []struct {
		rtt int64
		ok  bool
	}{{20, true}, {30, true}, {20, true}, {0, false}} {
		q.record(v.rtt, LatencySourceICMP, v.ok)
	}
	got := q.snapshot()
	if got.LatencyMs != 23 { // (20+30+20)/3
		t.Fatalf("latency = %d, want 23", got.LatencyMs)
	}
	if got.JitterMs != 10 { // (|30-20| + |20-30|)/2 = 10
		t.Fatalf("jitter = %d, want 10", got.JitterMs)
	}
	if got.LossPct != 25 { // 1/4
		t.Fatalf("loss = %d, want 25", got.LossPct)
	}
	if got.Source != LatencySourceICMP {
		t.Fatalf("source = %q", got.Source)
	}
}

// 连续失败时丢包率到 100，且不因没有成功样本而崩。
func TestQualityTrackerAllLost(t *testing.T) {
	var q qualityTracker
	for i := 0; i < 4; i++ {
		q.record(0, "", false)
	}
	got := q.snapshot()
	if got.LossPct != 100 || got.LatencyMs != 0 || got.JitterMs != 0 {
		t.Fatalf("unexpected: %+v", got)
	}
}

// 窗口只保留最近 qualityWindowSize 个样本。
func TestQualityTrackerWindowSlides(t *testing.T) {
	var q qualityTracker
	for i := 0; i < qualityWindowSize; i++ {
		q.record(100, LatencySourceICMP, false)
	}
	// 再灌入全成功样本，丢包率应逐步回落而不是停在上限
	for i := 0; i < qualityWindowSize; i++ {
		q.record(10, LatencySourceICMP, true)
	}
	got := q.snapshot()
	if got.LossPct != 0 {
		t.Fatalf("loss = %d, want 0 after full window of successes", got.LossPct)
	}
	if got.LatencyMs != 10 {
		t.Fatalf("latency = %d, want 10", got.LatencyMs)
	}
	if len(q.oks) != qualityWindowSize || len(q.rtts) != qualityWindowSize {
		t.Fatalf("window size = %d/%d, want %d", len(q.oks), len(q.rtts), qualityWindowSize)
	}
}

// 抖动计算的目标值修正：20/30/20 的相邻差均值为 10。
func TestQualityTrackerJitterValue(t *testing.T) {
	var q qualityTracker
	q.record(20, LatencySourceICMP, true)
	q.record(30, LatencySourceICMP, true)
	q.record(20, LatencySourceICMP, true)
	if got := q.snapshot().JitterMs; got != 10 {
		t.Fatalf("jitter = %d, want 10", got)
	}
}
