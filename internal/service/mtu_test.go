package service

import (
	"strings"
	"testing"
)

// 黑洞判定：本地 MTU 明显大于路径 MTU 才算。容忍 4 字节是为了吃掉
// 单次 ICMP 丢包带来的 1-2 字节测量噪声，真实黑洞通常是 8 字节以上。
func TestMTUResultBlackhole(t *testing.T) {
	tests := []struct {
		name string
		res  MTUResult
		want bool
	}{
		{"未探测不算黑洞", MTUResult{Checked: false, PathMTU: 1400, LocalMTU: 1500}, false},
		{"路径测不出不算黑洞", MTUResult{Checked: true, PathMTU: 0, LocalMTU: 1500}, false},
		{"路径等于本地", MTUResult{Checked: true, PathMTU: 1480, LocalMTU: 1480}, false},
		{"测量噪声不误报", MTUResult{Checked: true, PathMTU: 1498, LocalMTU: 1500}, false},
		{"典型 1492 黑洞", MTUResult{Checked: true, PathMTU: 1492, LocalMTU: 1500}, true},
		{"典型 1480 黑洞", MTUResult{Checked: true, PathMTU: 1480, LocalMTU: 1500}, true},
		{"路径大于本地不报", MTUResult{Checked: true, PathMTU: 1500, LocalMTU: 1480}, false},
	}
	for _, tc := range tests {
		if got := tc.res.Blackhole(); got != tc.want {
			t.Errorf("%s: Blackhole() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// 结论文案必须区分「测不出」与「正常」，避免把未知当成通过。
func TestMTUResultSummary(t *testing.T) {
	unchecked := MTUResult{Checked: false}
	if got := unchecked.Summary(); got == "" || !strings.Contains(got, "无法探测") {
		t.Fatalf("unchecked summary = %q", got)
	}
	ok := MTUResult{Checked: true, PathMTU: 1480, LocalMTU: 1480}
	if got := ok.Summary(); !strings.Contains(got, "无黑洞风险") {
		t.Fatalf("ok summary = %q", got)
	}
	bad := MTUResult{Checked: true, PathMTU: 1492, LocalMTU: 1500}
	if got := bad.Summary(); !strings.Contains(got, "建议把 MTU 调到 1492") {
		t.Fatalf("blackhole summary = %q", got)
	}
}
