package platform

import (
	"runtime"
	"testing"
)

// RASCONN 的 sizeof 在 Windows 版本间不一致（本机 Win11 x64 实测 1344，
// 旧 SDK 头文件为 1392）。写成固定值会让 RasEnumConnections 返回
// ERROR_INVALID_SIZE(632)，随后 fillRasStats 静默返回零值——表现为「连接详情」
// 恒不可用。这里保证运行期校准一定能选定一个被系统接受的布局。
func TestResolveRasLayout(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	layout, ok := resolveRasLayout()
	if !ok {
		t.Fatal("no RASCONN layout accepted by RasEnumConnections")
	}
	if layout.size < 1300 || layout.size > 1500 {
		t.Fatalf("unexpected RASCONN size %d", layout.size)
	}
	if layout.entryOff <= 0 || layout.entryOff+4 >= layout.size {
		t.Fatalf("unexpected szEntryName offset %d (size %d)", layout.entryOff, layout.size)
	}
	t.Logf("layout = size %d, handle@%d, entry@%d", layout.size, layout.handleOff, layout.entryOff)
}

// RAS_STATS 是 15 个 DWORD；尺寸传错会让 RasGetConnectionStatistics 整体失败。
// 早前按 16 个 DWORD 传 64 字节，并把 dwBps/dwConnectDuration 各后移一格，
// 结果统计全为零。
func TestRasStatsLayout(t *testing.T) {
	if rasStatsSize != 15*4 {
		t.Fatalf("rasStatsSize = %d, want 60", rasStatsSize)
	}
	if rasStatsOffBps != 13*4 {
		t.Fatalf("dwBps offset = %d, want 52", rasStatsOffBps)
	}
	if rasStatsOffDurationMs != 14*4 {
		t.Fatalf("dwConnectDuration offset = %d, want 56", rasStatsOffDurationMs)
	}
	if rasStatsOffErrLast+4 > rasStatsSize {
		t.Fatalf("error counter range exceeds RAS_STATS (%d > %d)", rasStatsOffErrLast+4, rasStatsSize)
	}
}
