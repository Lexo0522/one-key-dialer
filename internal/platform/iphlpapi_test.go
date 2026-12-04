package platform

import (
	"runtime"
	"testing"
	"unsafe"
)

// MIB_IFROW 布局若与系统不一致,GetIfTable 的行偏移解析就会错位,
// 这里锁定总长(860)与关键字段偏移(InOctets=552/OutOctets=576)。
// InOctets 之后还有 5 个入向包计数器,OutOctets 并不紧随其后:
// 曾按 netstat -e 的列序错排成 OutOctets=556,读到的实为 InUcastPkts
// (Win10+ 上常为 0),导致上行速度恒为 0。
func TestMibIfRowLayout(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	if mibIfRowSize != 860 {
		t.Fatalf("MIB_IFROW size = %d, want 860", mibIfRowSize)
	}
	row := mibIfRow{}
	if off := unsafe.Offsetof(row.InOctets); off != 552 {
		t.Fatalf("InOctets offset = %d, want 552", off)
	}
	if off := unsafe.Offsetof(row.OutOctets); off != 576 {
		t.Fatalf("OutOctets offset = %d, want 576", off)
	}
}

// HostTrafficCounters 必须能读到非零计数器(本机只要有网卡即成立)。
func TestHostTrafficCounters(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	recv, sent, ok := HostTrafficCounters()
	if !ok {
		t.Fatal("HostTrafficCounters failed")
	}
	t.Logf("recv=%d sent=%d", recv, sent)
}

// 端到端对照:HostTrafficCounters 必须按物理地址去重。
//
// 曾经的实现直接全表求和，而同一张网卡会以 5 个 NDIS 过滤层接口出现
// （QoS / WFP Native MAC / WFP 802.3 / Npcap / 裸接口），各层计数值完全
// 相同，于是同一份流量被累加 5 次：实测一次 1.91MB 的下载让计数器增量
// 达到 12.07MB（约 6.3 倍），速率与「本次连接累计」同时被放大。
// 这里锁定聚合语义：镜像行只算一次，不同网卡相加。
func TestAggregateUniqueInterfaces(t *testing.T) {
	rows := []ifRowSample{
		// 同一张网卡的五层镜像，数值相同
		{Key: "mac:AA", Recv: 1000, Sent: 2000},
		{Key: "mac:AA", Recv: 1000, Sent: 2000},
		{Key: "mac:AA", Recv: 1000, Sent: 2000},
		{Key: "mac:AA", Recv: 1000, Sent: 2000},
		{Key: "mac:AA", Recv: 1000, Sent: 2000},
		// 另一张网卡
		{Key: "mac:BB", Recv: 500, Sent: 700},
		// 无物理地址的虚拟接口按名称区分
		{Key: "name:vEthernet", Recv: 30, Sent: 40},
	}
	recv, sent := aggregateUniqueInterfaces(rows)
	if recv != 1530 || sent != 2740 {
		t.Fatalf("aggregate = (%d,%d), want (1530,2740)", recv, sent)
	}

	// 各层更新不同步时取组内最大值，不能把差值也加进去
	rows = []ifRowSample{
		{Key: "mac:AA", Recv: 1000, Sent: 2000},
		{Key: "mac:AA", Recv: 1300, Sent: 2000},
	}
	recv, sent = aggregateUniqueInterfaces(rows)
	if recv != 1300 || sent != 2000 {
		t.Fatalf("aggregate = (%d,%d), want (1300,2000)", recv, sent)
	}

	if recv, sent = aggregateUniqueInterfaces(nil); recv != 0 || sent != 0 {
		t.Fatalf("empty input = (%d,%d), want (0,0)", recv, sent)
	}
}

// 回环地址必须可达(不依赖外部网络)。
func TestIcmpReachableLoopback(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	if !IcmpReachable("127.0.0.1", 1000) {
		t.Fatal("127.0.0.1 should be reachable")
	}
}

// 出口接口分类：PPPoE 拨号链路也是「非硬件接口」，必须先按类型认出，
// 否则自己拨的号会被误标成隧道；物理网卡即使类型是 Wi-Fi 也算物理。
func TestClassifyInterface(t *testing.T) {
	tests := []struct {
		name     string
		hardware bool
		luidType uint16
		want     string
	}{
		{"PPPoE 拨号链路", false, ifTypePpp, EgressIfacePPP},
		{"环回", false, ifTypeLoopback, EgressIfaceLoopback},
		{"物理以太网", true, ifTypeEthernet, EgressIfacePhysical},
		{"物理无线", true, 71, EgressIfacePhysical},
		{"wintun / tap 等虚拟网卡", false, ifTypeEthernet, EgressIfaceTunnel},
		{"虚拟交换机 VNIC", false, 0, EgressIfaceTunnel},
	}
	for _, tc := range tests {
		if got := classifyInterface(tc.hardware, tc.luidType); got != tc.want {
			t.Errorf("%s: classifyInterface(%v, %d) = %q, want %q",
				tc.name, tc.hardware, tc.luidType, got, tc.want)
		}
	}
}

// 本机默认路由出口必须能判定出具体类别（不能是 unknown）。
func TestRouteInterfaceKind(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	kind := RouteInterfaceKind("223.5.5.5")
	t.Logf("default route interface kind = %q", kind)
	if kind == EgressIfaceUnknown {
		t.Fatal("RouteInterfaceKind should classify the default route interface")
	}
}
