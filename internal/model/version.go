// Package model 承载与旧版 Java model 包等价的领域结构与纯函数。
package model

import (
	"strconv"
	"strings"
)

// version 为数字版本号（打包时可用 -ldflags 覆盖）。
// 兜底值必须与 version.txt 保持一致：本地 wails build / go build 不注入时
// 用它，注入缺失只会让版本号停在旧值，不会让界面变成空白。
var version = "1.2.7"

// fallbackVersion 与 version.txt 同步的兜底版本号。
const fallbackVersion = "1.2.7"

// SetVersion 由构建脚本显式调用。
func SetVersion(v string) {
	if strings.TrimSpace(v) != "" {
		version = strings.TrimSpace(v)
	}
}

// Version 返回数字版本号，例如 1.2.0。
// -ldflags 的 -X 直接改写包变量、不经 SetVersion，空串注入会把版本打成 "";
// 这里统一收敛成兜底值，保证 Version() 永远可用于更新比较与界面展示。
func Version() string {
	if strings.TrimSpace(version) == "" {
		return fallbackVersion
	}
	return version
}

// Display 返回展示版本号，例如 v1.2.0。
// 用 StripV 归一化：-ldflags 注入的值可能自带 v / V 前缀，直接拼接会出现 vv1.x.x。
func Display() string { return "v" + StripV(Version()) }

// UserAgent 返回出站请求的 UA（探测、门户认证等自有请求）。
func UserAgent() string { return "PPPoEDialer/" + Version() }

// BrowserUserAgent 返回「当成浏览器」用的 UA，仅用于网站时延测量。
//
// 两类 UA 是刻意分开的，不是遗漏：部分站点对非浏览器 UA 直接拒答（403/405），
// 用 App UA 测量会把「站点拒绝」误判成「链路不通」。集中在这里定义，
// 避免同一串魔术字符散落在各 service 里各自漂移。
func BrowserUserAgent() string {
	return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/124.0 Safari/537.36"
}

const (
	// GitHubRepo 更新检查用的仓库（owner/name）。
	GitHubRepo = "Lexo0522/one-key-dialer"
	// GitHubURL 发布页。
	GitHubURL = "https://github.com/" + GitHubRepo
	// ReleasesAPI GitHub latest release 接口。
	ReleasesAPI = "https://api.github.com/repos/" + GitHubRepo + "/releases/latest"
	// GiteeReleasesAPI Gitee 镜像 latest release 接口。
	GiteeReleasesAPI = "https://gitee.com/api/v5/repos/kate522/one-key-dialer/releases/latest"
	// AppName 主程序可执行文件名（更新脚本钉住此名）。
	// 历史上构建产物误拼为 PPoEDialer，自 exe 统一改名起与产物一致。
	AppName = "PPPoEDialer.exe"
	// ConnectionName 固定 RAS 连接名。
	ConnectionName = "pppoe_native_java"
)

// StripV 去掉可选的前导 v / V（仅当长度 ≥ 2 时）。
func StripV(v string) string {
	s := strings.TrimSpace(v)
	if len(s) >= 2 && (s[0] == 'v' || s[0] == 'V') {
		return s[1:]
	}
	return s
}

// CompareNumeric 比较点分数字版本号；a<b 返回负，相等返回 0，a>b 返回正。
// 只取每段前导数字，非数字开头或溢出按 0 计（与旧版一致）。
func CompareNumeric(a, b string) int {
	pa := strings.Split(StripV(a), ".")
	pb := strings.Split(StripV(b), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ia, ib int
		if i < len(pa) {
			ia = parsePart(pa[i])
		}
		if i < len(pb) {
			ib = parsePart(pb[i])
		}
		if ia != ib {
			if ia < ib {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parsePart(part string) int {
	if part == "" {
		return 0
	}
	end := 0
	for end < len(part) && part[end] >= '0' && part[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	v, err := strconv.Atoi(part[:end])
	if err != nil {
		return 0
	}
	return v
}
