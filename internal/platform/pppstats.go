package platform

import (
	"encoding/binary"
	"sync"
	"unicode/utf16"
	"unsafe"
)

// PPP 连接详情数据源：RasEnumConnectionsW 按连接名找回句柄 →
// RasGetConnectionStatisticsW 取链路级统计 → RasGetProjectionInfoW 取 PPP
// 协商出的本机/服务器 IP。句柄不落盘：进程重启后重新枚举即可恢复，
// 覆盖「程序重启但系统 PPPoE 连接仍在」的场景。任一环节失败优雅降级。

var (
	procRasEnumConnectionsW = rasapi32.NewProc("RasEnumConnectionsW")
	// RasGetConnectionStatistics 没有 A/W 变体：RAS_STATS 不含字符串，
	// 系统只导出无后缀的版本。写成 W 会 Find 失败，统计静默全零。
	procRasGetConnectionStatistics = rasapi32.NewProc("RasGetConnectionStatistics")
	procRasGetProjectionInfoW      = rasapi32.NewProc("RasGetProjectionInfoW")
)

// RasStatInfo PPP 连接的链路级统计快照。
type RasStatInfo struct {
	Connected   bool
	LocalIP     string
	ServerIP    string
	Bps         uint64 // 链路协商速率（bps）
	BytesUp     uint64 // 本次连接累计发送字节
	BytesDown   uint64 // 本次连接累计接收字节
	ErrTotal    uint64 // CRC/超时/对齐/硬件过冲/帧错/缓冲过冲合计
	DurationSec uint64 // 连接时长（秒）
}

// RASCONN 的布局在各 Windows 版本上不一致，硬编码尺寸会让
// RasEnumConnections 直接返回 ERROR_INVALID_SIZE(632)——本机实测即如此，
// 表现为「连接详情」恒不可用。这里改为运行期自动校准：
//
//	Win10/11 实测：sizeof=1344，4 字节对齐（dwSize@0、HRASCONN@4、szEntryName@12）
//	旧 SDK 头文件：sizeof=1392，8 字节对齐（HRASCONN@8、szEntryName@16）
//
// 逐候选试探，第一个被系统接受的即为当前平台的布局，结果缓存复用。
type rasConnLayout struct {
	size      int
	handleOff int
	entryOff  int
}

var rasConnLayouts = []rasConnLayout{
	{size: 1344, handleOff: 4, entryOff: 12},
	{size: 1392, handleOff: 8, entryOff: 16},
	{size: 1400, handleOff: 8, entryOff: 16},
}

var (
	rasLayoutOnce sync.Once
	rasLayout     rasConnLayout
	rasLayoutOK   bool
)

const (
	rasconnMaxEntry = 257
	// errRasBufferTooSmall：布局被接受但缓冲不够，说明尺寸判断已成功
	errRasBufferTooSmall = 603

	rasStatsSize = 60 // RAS_STATS：15 × DWORD（实测，传 64 会被拒为 ERROR_INVALID_SIZE）
	// RAS_STATS 字段位置：dwBytesXmited@4 / dwBytesRcvd@8 / 错误计数 20..40 /
	// dwBps@52 / dwConnectDuration@56，均按 DWORD 步长。
	rasStatsOffBytesUp    = 4
	rasStatsOffBytesDown  = 8
	rasStatsOffBps        = 52
	rasStatsOffDurationMs = 56
	rasStatsOffErrFirst   = 20
	rasStatsOffErrLast    = 40

	rasPppIpSize      = 80 // RASPPPIPW 含 Win2000 追加的 dwOptions/dwServerOptions
	rasPppIpOffLocal  = 8  // szIpAddress[16]
	rasPppIpOffServer = 40 // szServerIpAddress[16]

	raspPppIp = 0x8021 // RASP_PppIp（PPP 协议号）
)

// resolveRasLayout 试探出当前平台接受的 RASCONN 布局并缓存。
// 单元素试探：系统在 dwSize 不符时返回 ERROR_INVALID_SIZE，符合则正常填充。
func resolveRasLayout() (rasConnLayout, bool) {
	rasLayoutOnce.Do(func() {
		for _, l := range rasConnLayouts {
			buf := make([]byte, l.size)
			binary.LittleEndian.PutUint32(buf, uint32(l.size))
			size := uint32(len(buf))
			var count uint32
			ret, _, _ := procRasEnumConnectionsW.Call(
				uintptr(unsafe.Pointer(&buf[0])),
				uintptr(unsafe.Pointer(&size)),
				uintptr(unsafe.Pointer(&count)),
			)
			if ret == 0 || ret == errRasBufferTooSmall {
				rasLayout, rasLayoutOK = l, true
				return
			}
		}
	})
	return rasLayout, rasLayoutOK
}

// ConnectionStats 查询指定连接的链路级统计与 PPP 协商 IP。
// 连接不存在或枚举失败返回 nil，调用方按「暂不可用」降级展示。
func ConnectionStats(entryName string) *RasStatInfo {
	h, ok := findRasConnectionHandle(entryName)
	if !ok || h == 0 {
		return nil
	}
	info := &RasStatInfo{Connected: true}
	fillRasStats(h, info)
	fillProjectionIp(h, info)
	return info
}

// DialTrafficCounters 返回指定拨号连接的链路级收发字节 [recv, sent]。
//
// 这是"本次连接累计"的权威口径：PPP 层计数，连接重建即归零，且不会像
// GetIfTable 那样把同一份流量按 NDIS 过滤层重复累加。字段是 32 位 DWORD，
// 约 4GiB 回绕一次，增量计算由 TrafficSampler 按模 2^32 处理。
// 连接不存在（未拨号）或枚举失败返回 ok=false。
func DialTrafficCounters(entryName string) (recv, sent int64, ok bool) {
	if entryName == "" {
		return 0, 0, false
	}
	st := ConnectionStats(entryName)
	if st == nil || !st.Connected {
		return 0, 0, false
	}
	return int64(st.BytesDown), int64(st.BytesUp), true
}

// findRasConnectionHandle 枚举系统全部 RAS 连接，返回指定连接名的 HRASCONN。
func findRasConnectionHandle(entryName string) (uintptr, bool) {
	if entryName == "" || procRasEnumConnectionsW.Find() != nil {
		return 0, false
	}
	layout, ok := resolveRasLayout()
	if !ok {
		return 0, false
	}
	// RASCONN 是纯数组，没有元素数头；每个元素的 dwSize 都要写布局版本
	const maxConns = 16
	buf := make([]byte, maxConns*layout.size)
	for i := 0; i < maxConns; i++ {
		binary.LittleEndian.PutUint32(buf[i*layout.size:], uint32(layout.size))
	}
	size := uint32(len(buf))
	var count uint32
	ret, _, _ := procRasEnumConnectionsW.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		uintptr(unsafe.Pointer(&count)),
	)
	if ret != 0 || count == 0 {
		return 0, false
	}
	n := int(count)
	if n > maxConns {
		n = maxConns
	}
	for i := 0; i < n; i++ {
		off := i * layout.size
		if utf16At(buf[off+layout.entryOff:], rasconnMaxEntry) == entryName {
			return uintptr(binary.LittleEndian.Uint64(buf[off+layout.handleOff:])), true
		}
	}
	return 0, false
}

// fillRasStats 填充链路统计；调用失败保留零值（IP 仍可能已取得）。
func fillRasStats(h uintptr, info *RasStatInfo) {
	if procRasGetConnectionStatistics.Find() != nil {
		return
	}
	buf := make([]byte, rasStatsSize)
	binary.LittleEndian.PutUint32(buf, rasStatsSize)
	ret, _, _ := procRasGetConnectionStatistics.Call(h, uintptr(unsafe.Pointer(&buf[0])))
	if ret != 0 {
		return
	}
	dw := func(off int) uint32 { return binary.LittleEndian.Uint32(buf[off:]) }
	info.BytesUp = uint64(dw(rasStatsOffBytesUp))
	info.BytesDown = uint64(dw(rasStatsOffBytesDown))
	for off := rasStatsOffErrFirst; off <= rasStatsOffErrLast; off += 4 {
		info.ErrTotal += uint64(dw(off))
	}
	info.Bps = uint64(dw(rasStatsOffBps))
	info.DurationSec = uint64(dw(rasStatsOffDurationMs)) / 1000
}

// fillProjectionIp 填充 PPP 协商的本机/服务器 IP；失败留空。
func fillProjectionIp(h uintptr, info *RasStatInfo) {
	if procRasGetProjectionInfoW.Find() != nil {
		return
	}
	buf := make([]byte, rasPppIpSize)
	binary.LittleEndian.PutUint32(buf, rasPppIpSize)
	size := uint32(rasPppIpSize)
	ret, _, _ := procRasGetProjectionInfoW.Call(h, raspPppIp,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ret != 0 || binary.LittleEndian.Uint32(buf[4:]) != 0 { // dwError != 0
		return
	}
	info.LocalIP = utf16At(buf[rasPppIpOffLocal:], 16)
	info.ServerIP = utf16At(buf[rasPppIpOffServer:], 16)
}

// utf16At 读取缓冲区中以 NUL 结尾的 UTF-16 串，上限 maxChars 个码元。
func utf16At(buf []byte, maxChars int) string {
	n := len(buf) / 2
	if n > maxChars {
		n = maxChars
	}
	u := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		v := binary.LittleEndian.Uint16(buf[i*2:])
		if v == 0 {
			break
		}
		u = append(u, v)
	}
	return string(utf16.Decode(u))
}
