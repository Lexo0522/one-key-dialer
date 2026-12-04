package service

import (
	"fmt"

	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/Lexo0522/one-key-dialer/internal/platform"
)

// MTU 黑洞探测。
//
// 「小包通、大包挂」是 PPPoE 环境最常见的隐形故障：接口 MTU 配大了，
// 大包发出去被中间设备静默丢弃（且不回 ICMP「需要分片」），表现是能 ping 通
// 但网页打不开、下载卡在某处。这里用带 DF 标志的 ICMP 报文二分出路径 MTU，
// 再与本地接口 MTU 对照，给出可执行的结论。

const (
	// mtuProbePayloadMin/Max：DF 探测的 ICMP 数据长度上下界。
	// 下界取 548（576 - 28），上界取 1472（1500 - 28）。
	mtuProbePayloadMin = 548
	mtuProbePayloadMax = 1472
	// mtuProbeTimeoutMs 单次 DF 探测的超时。
	mtuProbeTimeoutMs = 800
	// mtuHeaderBytes IPv4 头(20) + ICMP 头(8)。
	mtuHeaderBytes = 28
)

// MTUResult 路径 MTU 探测结果。
type MTUResult struct {
	// PathMTU 实测路径 MTU（DF 报文能通过的最大整包长度）；0 表示测不出。
	PathMTU int
	// LocalMTU 本地接口 MTU；0 表示查询失败。
	LocalMTU int
	// Checked 为 false 表示本次无法探测（ICMP 被拦或目标不可达），不代表正常。
	Checked bool
}

// mtuNoiseTolerance 判定黑洞时容忍的字节数。
// 单次 ICMP 偶发丢包会让实测边界偏低一两字节；真实黑洞的差值通常是
// 8 字节（1492 vs 1500）或更多，用 4 字节的门槛既能吃掉噪声又不放过真问题。
const mtuNoiseTolerance = 4

// Blackhole 判断是否存在 MTU 黑洞风险：本地 MTU 明显大于路径 MTU。
func (r MTUResult) Blackhole() bool {
	return r.Checked && r.PathMTU > 0 && r.LocalMTU-r.PathMTU >= mtuNoiseTolerance
}

// Summary 生成一行可读结论，供诊断明细与日志使用。
func (r MTUResult) Summary() string {
	if !r.Checked {
		return fmt.Sprintf("MTU：无法探测（ICMP 被拦截或目标不可达），本地 %d", r.LocalMTU)
	}
	if r.Blackhole() {
		return fmt.Sprintf("MTU：路径 %d 小于本地 %d，大包会被静默丢弃，建议把 MTU 调到 %d",
			r.PathMTU, r.LocalMTU, r.PathMTU)
	}
	return fmt.Sprintf("MTU：路径 %d，本地 %d，无黑洞风险", r.PathMTU, r.LocalMTU)
}

// mtuFallbackTargets 备用探测目标：不少网络把公网 ICMP 整体拦掉
// （本机对 223.5.5.5 就是 100% 丢包），只打默认主机永远测不出，
// 换公共 DNS 往往还有响应。
var mtuFallbackTargets = []string{"119.29.29.29", "114.114.114.114"}

// DiagnoseMTUFor 依次尝试默认探测主机、备用公共 DNS、拨号对端，
// 返回第一个真正测出结果的口径；全都不行时返回第一个目标的结果
// （Checked=false），由调用方按「测不出」展示。
func DiagnoseMTUFor(cfg model.ProbeConfig) MTUResult {
	targets := make([]string, 0, 3+len(mtuFallbackTargets))
	if cfg.Host != "" {
		targets = append(targets, cfg.Host)
	}
	targets = append(targets, mtuFallbackTargets...)
	if st := platform.ConnectionStats(model.ConnectionName); st != nil && st.ServerIP != "" {
		targets = append(targets, st.ServerIP)
	}
	var first MTUResult
	for i, h := range targets {
		res := DiagnoseMTU(h)
		if i == 0 {
			first = res
		}
		if res.Checked && res.PathMTU > 0 {
			return res
		}
	}
	return first
}

// DiagnoseMTU 二分探测访问 host 的路径 MTU。
// 先用小包验证 DF 探测本身可用：不少网络直接丢弃带 DF 的 ICMP，此时
// 结论只能是「测不出」，绝不能当成 MTU 异常。
func DiagnoseMTU(host string) MTUResult {
	res := MTUResult{}
	if mtu, ok := platform.InterfaceMtuFor(host); ok {
		res.LocalMTU = int(mtu)
	}
	// 小包必须通，否则是探测手段本身不可用
	if _, ok := platform.IcmpProbeDF(host, 64, mtuProbeTimeoutMs); !ok {
		return res
	}
	res.Checked = true

	// 上界先试一次：能过就不必二分
	if _, ok := platform.IcmpProbeDF(host, mtuProbePayloadMax, mtuProbeTimeoutMs); ok {
		res.PathMTU = mtuProbePayloadMax + mtuHeaderBytes
		return res
	}
	// 二分「可通过的最大载荷」。
	// 收敛到 1 字节而不是 8：分片边界本来就是逐字节的，粗收敛会让
	// 实测值系统性偏小（曾把 1480 的链路报成 1478，进而误判为黑洞）。
	lo, hi := mtuProbePayloadMin, mtuProbePayloadMax
	if _, ok := platform.IcmpProbeDF(host, lo, mtuProbeTimeoutMs); !ok {
		// 连下界都过不去，说明链路已异常，按测不出处理
		res.PathMTU = 0
		return res
	}
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if _, ok := platform.IcmpProbeDF(host, mid, mtuProbeTimeoutMs); ok {
			lo = mid
		} else {
			hi = mid
		}
	}
	// 复检：单次 ICMP 偶尔丢包会把边界压低一两字节。两次都失败说明探测
	// 本身不稳定，宁可报「测不出」，也不给出一个错的 MTU 结论。
	if _, ok := platform.IcmpProbeDF(host, lo, mtuProbeTimeoutMs); !ok {
		if _, retry := platform.IcmpProbeDF(host, lo, mtuProbeTimeoutMs); !retry {
			res.Checked = false
			return res
		}
	}
	res.PathMTU = lo + mtuHeaderBytes
	return res
}
