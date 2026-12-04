package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Lexo0522/one-key-dialer/internal/service"
)

// TestRecordTrafficAccumulates 会话累计取真实字节增量，峰值取速率。
func TestRecordTrafficAccumulates(t *testing.T) {
	a := &App{}
	now := int64(1_700_000_000_000)
	a.recordTrafficLocked(service.SpeedSample{
		DownBytesPerSec: 100, UpBytesPerSec: 40, DownDelta: 1000, UpDelta: 400,
	}, now)
	a.recordTrafficLocked(service.SpeedSample{
		DownBytesPerSec: 300, UpBytesPerSec: 20, DownDelta: 3000, UpDelta: 200,
	}, now+3000)

	if a.sessionDown != 4000 || a.sessionUp != 600 {
		t.Fatalf("会话累计 = (%d, %d), want (4000, 600)", a.sessionDown, a.sessionUp)
	}
	if a.trafficPeakDown != 300 || a.trafficPeakUp != 40 {
		t.Fatalf("峰值 = (%d, %d), want (300, 40)", a.trafficPeakDown, a.trafficPeakUp)
	}
	if len(a.trafficSamples) != 2 {
		t.Fatalf("采样点数 = %d, want 2", len(a.trafficSamples))
	}
}

// TestTrimTrafficWindow 窗口外的采样被淘汰，窗口边界上的点保留。
func TestTrimTrafficWindow(t *testing.T) {
	a := &App{}
	base := int64(1_700_000_000_000)
	a.recordTrafficLocked(service.SpeedSample{DownDelta: 1, UpDelta: 1}, base)
	a.recordTrafficLocked(service.SpeedSample{DownDelta: 1, UpDelta: 1}, base+trafficWindowMs)

	// 比窗口起点还早的点丢弃，正好落在边界上的点保留
	a.trimTrafficLocked(base + trafficWindowMs + 1)
	if len(a.trafficSamples) != 1 {
		t.Fatalf("窗口裁剪后采样点数 = %d, want 1", len(a.trafficSamples))
	}
	if got := a.trafficSamples[0].T; got != base+trafficWindowMs {
		t.Fatalf("保留的采样时刻 = %d, want %d", got, base+trafficWindowMs)
	}

	// 会话累计不受窗口裁剪影响（窗口只约束曲线数据）
	if a.sessionDown != 2 {
		t.Fatalf("会话累计 = %d, want 2", a.sessionDown)
	}
}

// TestTrimTrafficMaxPoints 采样点数有上限，超出时淘汰最旧的。
func TestTrimTrafficMaxPoints(t *testing.T) {
	a := &App{}
	base := int64(1_700_000_000_000)
	total := trafficMaxSamples + 80
	for i := 0; i < total; i++ {
		a.recordTrafficLocked(service.SpeedSample{DownDelta: 1, UpDelta: 1}, base+int64(i))
	}
	if len(a.trafficSamples) != trafficMaxSamples {
		t.Fatalf("采样点数 = %d, want %d", len(a.trafficSamples), trafficMaxSamples)
	}
	if got, want := a.trafficSamples[len(a.trafficSamples)-1].T, base+int64(total-1); got != want {
		t.Fatalf("最后一个采样时刻 = %d, want %d", got, want)
	}
	if got, want := a.trafficSamples[0].T, base+int64(total-trafficMaxSamples); got != want {
		t.Fatalf("最早保留的采样时刻 = %d, want %d", got, want)
	}
}

// TestResetTrafficClearsAll 断开 / 重新拨号必须清空累计、峰值与窗口。
func TestResetTrafficClearsAll(t *testing.T) {
	a := &App{}
	a.recordTrafficLocked(service.SpeedSample{
		DownBytesPerSec: 100, UpBytesPerSec: 10, DownDelta: 1000, UpDelta: 100,
	}, 1_700_000_000_000)
	a.resetTrafficLocked()

	if a.sessionDown != 0 || a.sessionUp != 0 {
		t.Fatalf("会话累计未清零: (%d, %d)", a.sessionDown, a.sessionUp)
	}
	if a.trafficPeakDown != 0 || a.trafficPeakUp != 0 {
		t.Fatalf("峰值未清零: (%d, %d)", a.trafficPeakDown, a.trafficPeakUp)
	}
	if len(a.trafficSamples) != 0 {
		t.Fatalf("采样窗口未清空: %d", len(a.trafficSamples))
	}
}

// TestSpeedPayloadKeepsTotals 采样失败（速率置 0）时累计值不得被清零，
// 否则前端会把「读取失败」误当成「没跑流量」。
func TestSpeedPayloadKeepsTotals(t *testing.T) {
	a := &App{}
	a.recordTrafficLocked(service.SpeedSample{
		DownBytesPerSec: 100, UpBytesPerSec: 10, DownDelta: 500, UpDelta: 50,
	}, 1_700_000_000_000)

	p := a.speedPayload(0, 0)
	if p.Down != 0 || p.Up != 0 {
		t.Fatalf("速率 = (%d, %d), want (0, 0)", p.Down, p.Up)
	}
	if p.SessionDown != 500 || p.SessionUp != 50 {
		t.Fatalf("累计值 = (%d, %d), want (500, 50)", p.SessionDown, p.SessionUp)
	}
	if p.PeakDown != 100 || p.PeakUp != 10 {
		t.Fatalf("峰值 = (%d, %d), want (100, 10)", p.PeakDown, p.PeakUp)
	}
}

// TestTrafficSnapshotIsCopied 快照必须与内部切片解耦，
// 否则后续采样会改写已经发出去的 Bootstrap 数据。
func TestTrafficSnapshotIsCopied(t *testing.T) {
	a := &App{}
	// 快照按真实时钟裁剪窗口，这里必须用当前时刻，否则采样点会被判为过期
	now := time.Now().UnixMilli()
	a.recordTrafficLocked(service.SpeedSample{DownDelta: 1, UpDelta: 1}, now)

	snap := a.trafficSnapshot()
	if len(snap.Samples) != 1 {
		t.Fatalf("快照采样点数 = %d, want 1", len(snap.Samples))
	}
	snap.Samples[0].T = 42

	if a.trafficSamples[0].T != now {
		t.Fatalf("内部采样点被快照改写: %d", a.trafficSamples[0].T)
	}
}

// TestTrafficJSONContract 前后端靠 JSON 字段名衔接（前端读 p.sessionUp /
// t.samples），字段改名必须在这里炸出来，而不是等到运行时统计变 NaN。
func TestTrafficJSONContract(t *testing.T) {
	a := &App{}
	a.recordTrafficLocked(service.SpeedSample{
		DownBytesPerSec: 10, UpBytesPerSec: 2, DownDelta: 100, UpDelta: 20,
	}, time.Now().UnixMilli())

	raw, err := json.Marshal(struct {
		Speed     SpeedPayload `json:"speed"`
		Bootstrap TrafficDTO   `json:"traffic"`
	}{a.speedPayload(10, 2), a.trafficSnapshot()})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	for _, key := range []string{"down", "up", "sessionDown", "sessionUp", "peakDown", "peakUp"} {
		if _, ok := got["speed"][key]; !ok {
			t.Errorf("SpeedPayload 缺少字段 %q", key)
		}
	}
	for _, key := range []string{"sessionDown", "sessionUp", "peakDown", "peakUp", "samples"} {
		if _, ok := got["traffic"][key]; !ok {
			t.Errorf("TrafficDTO 缺少字段 %q", key)
		}
	}
	samples, ok := got["traffic"]["samples"].([]any)
	if !ok || len(samples) != 1 {
		t.Fatalf("samples 形状异常: %#v", got["traffic"]["samples"])
	}
	sample, ok := samples[0].(map[string]any)
	if !ok {
		t.Fatalf("sample 形状异常: %#v", samples[0])
	}
	for _, key := range []string{"t", "down", "up"} {
		if _, ok := sample[key]; !ok {
			t.Errorf("TrafficSampleDTO 缺少字段 %q", key)
		}
	}
}
