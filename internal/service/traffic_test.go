package service

import "testing"

// newTestSampler 构造一个可控数据源的采样器。
func newTestSampler(online bool, dial, host func() (int64, int64, bool)) *TrafficSampler {
	s := NewTrafficSampler(nil, "test-entry", func() bool { return online })
	s.dialCounters = func(string) (int64, int64, bool) { return dial() }
	s.hostCounters = host
	return s
}

// 在线且拨号计数器可用时必须用拨号源：全表求和的镜像重复问题不该回到界面。
func TestSamplerPrefersDialSource(t *testing.T) {
	dialRecv, dialSent := int64(0), int64(0)
	hostCalled := false
	s := newTestSampler(true,
		func() (int64, int64, bool) { return dialRecv, dialSent, true },
		func() (int64, int64, bool) { hostCalled = true; return 1, 1, true })

	if _, _, ok := s.Sample(); !ok {
		t.Fatal("first sample must succeed")
	}
	if hostCalled {
		t.Fatal("host counters must not be read while dial counters are available")
	}

	dialRecv, dialSent = 3000, 1000
	down, up, ok := s.Sample()
	if !ok || down != 3000 || up != 1000 {
		t.Fatalf("delta = (%d,%d,%v), want (3000,1000,true)", down, up, ok)
	}
}

// 离线时退回主机计数器。
func TestSamplerFallsBackToHostWhenOffline(t *testing.T) {
	recv := int64(100)
	s := newTestSampler(false,
		func() (int64, int64, bool) {
			t.Fatal("dial counters must not be read when offline")
			return 0, 0, false
		},
		func() (int64, int64, bool) { return recv, 0, true })

	if _, _, ok := s.Sample(); !ok {
		t.Fatal("first sample must succeed")
	}
	recv = 400
	down, _, _ := s.Sample()
	if down != 300 {
		t.Fatalf("down = %d, want 300", down)
	}
}

// 数据源切换（上线/下线）只重建基线，不能把两种源的差值当成流量。
func TestSamplerSourceSwitchRebaselines(t *testing.T) {
	online := false
	s := NewTrafficSampler(nil, "test-entry", func() bool { return online })
	s.dialCounters = func(string) (int64, int64, bool) { return 50, 10, true }
	host := int64(900000)
	s.hostCounters = func() (int64, int64, bool) { return host, 0, true }

	if _, _, _ = s.Sample(); s.src != srcHost {
		t.Fatalf("want host source, got %q", s.src)
	}

	online = true
	down, up, ok := s.Sample()
	if !ok || down != 0 || up != 0 {
		t.Fatalf("source switch must yield zero delta, got (%d,%d,%v)", down, up, ok)
	}
	if s.src != srcDial {
		t.Fatalf("want dial source, got %q", s.src)
	}
}

// 拨号计数器是 32 位，跨回绕的增量必须按模 2^32 还原，而不是判成重置。
func TestSamplerHandles32BitWrap(t *testing.T) {
	cur := int64(1<<32 - 1000)
	s := newTestSampler(true,
		func() (int64, int64, bool) { return cur, 0, true },
		func() (int64, int64, bool) { return 0, 0, true })

	if _, _, ok := s.Sample(); !ok {
		t.Fatal("first sample must succeed")
	}
	cur = 240 // 回绕后前进了 1240 字节
	down, _, _ := s.Sample()
	if down != 1240 {
		t.Fatalf("down across wrap = %d, want 1240", down)
	}
}

// 主机聚合源由多个 32 位计数器相加而成，回绕步长不可预测：只重建基线。
func TestSamplerHostDecreaseRebaselines(t *testing.T) {
	recv := int64(5 << 30)
	s := newTestSampler(false,
		func() (int64, int64, bool) { return 0, 0, false },
		func() (int64, int64, bool) { return recv, 0, true })

	_, _, _ = s.Sample()
	recv = 100 // 明显是回绕/重置
	down, _, ok := s.Sample()
	if !ok || down != 0 {
		t.Fatalf("host reset must yield zero delta, got (%d,%v)", down, ok)
	}
}

// 读取失败必须报 ok=false，让上层走「不可用」而不是显示零速率。
func TestSamplerReportsFailure(t *testing.T) {
	warns := 0
	s := NewTrafficSampler(func(string) { warns++ }, "test-entry", func() bool { return false })
	s.dialCounters = func(string) (int64, int64, bool) { return 0, 0, false }
	s.hostCounters = func() (int64, int64, bool) { return 0, 0, false }

	for i := 0; i < 3; i++ {
		if _, _, ok := s.Sample(); ok {
			t.Fatal("failed read must report ok=false")
		}
	}
	if warns != 1 {
		t.Fatalf("warns = %d, want 1 (dedup)", warns)
	}
}
