package service

import (
	"strings"
	"testing"
)

// 主源必须是 HTTPS：明文查询会暴露出口身份，响应也可被中间人改写。
func TestIPQueryURLIsHTTPS(t *testing.T) {
	if !strings.HasPrefix(ipQueryURL, "https://") {
		t.Fatalf("ipQueryURL = %q, want https", ipQueryURL)
	}
}

// ipwho.is 响应解析：中文字段、ISP 与 ASN 分两行展示。
func TestApplyIpwho(t *testing.T) {
	raw := []byte(`{
		"success": true,
		"ip": "219.154.201.151",
		"country": "中国",
		"region": "河南省",
		"city": "郑州",
		"timezone": {"id": "Asia/Shanghai"},
		"connection": {"asn": 4837, "org": "China Unicom IP network",
			"isp": "CHINA UNICOM China169 Backbone"}
	}`)
	info := IPInfo{LocalIp: "10.0.0.2", Egress: EgressDirect}
	if !applyIpwho(raw, &info) {
		t.Fatal("applyIpwho should succeed")
	}
	if info.Ip != "219.154.201.151" || info.Country != "中国" ||
		info.RegionName != "河南省" || info.City != "郑州" {
		t.Fatalf("unexpected geo: %+v", info)
	}
	if info.Isp != "CHINA UNICOM China169 Backbone" {
		t.Fatalf("isp = %q", info.Isp)
	}
	if info.As != "AS4837" {
		t.Fatalf("as = %q, want AS4837", info.As)
	}
	if info.Timezone != "Asia/Shanghai" {
		t.Fatalf("timezone = %q", info.Timezone)
	}
	// 出口标识由调用方给定，解析不得覆盖
	if info.Egress != EgressDirect || info.LocalIp != "10.0.0.2" {
		t.Fatalf("applyIpwho must not touch egress/localIp: %+v", info)
	}
}

// isp 为空时退回 org，避免运营商一行空白。
func TestApplyIpwhoFallsBackToOrg(t *testing.T) {
	raw := []byte(`{"success": true, "ip": "1.1.1.1",
		"connection": {"asn": 13335, "org": "Cloudflare, Inc.", "isp": ""}}`)
	info := IPInfo{}
	if !applyIpwho(raw, &info) {
		t.Fatal("applyIpwho should succeed")
	}
	if info.Isp != "Cloudflare, Inc." || info.As != "AS13335" {
		t.Fatalf("isp=%q as=%q", info.Isp, info.As)
	}
}

// 失败响应（success=false / 无 IP / 非 JSON）必须判为失败，好让调用方回退。
func TestApplyIpwhoRejectsBadPayload(t *testing.T) {
	for _, raw := range []string{
		`{"success": false, "message": "reserved range"}`,
		`{"success": true, "ip": ""}`,
		`<html>502 Bad Gateway</html>`,
	} {
		info := IPInfo{}
		if applyIpwho([]byte(raw), &info) {
			t.Fatalf("payload should be rejected: %s", raw)
		}
	}
}

// 回退源 ipinfo.io 的解析与拆分口径保持不变。
func TestApplyIpinfo(t *testing.T) {
	raw := []byte(`{"ip":"1.2.3.4","city":"Hangzhou","region":"Zhejiang",
		"country":"CN","org":"AS4134 Chinanet","timezone":"Asia/Shanghai"}`)
	info := IPInfo{}
	if !applyIpinfo(raw, &info) {
		t.Fatal("applyIpinfo should succeed")
	}
	if info.Ip != "1.2.3.4" || info.Isp != "Chinanet" || info.As != "AS4134" {
		t.Fatalf("unexpected: %+v", info)
	}
	if applyIpinfo([]byte(`{"city":"x"}`), &info) {
		t.Fatal("payload without ip must be rejected")
	}
}
