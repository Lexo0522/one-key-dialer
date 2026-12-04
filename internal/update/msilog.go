package update

import (
	"os"
	"regexp"
	"strconv"
)

// msiErrorLine 匹配 Windows Installer 详细日志里的 "error 1730" /
// "Error 1730." / "错误 1730。" 这类行。中文系统里事件日志与 /l*v 日志
// 用的是「错误 NNNN」，英文系统用 "error NNNN"，两种都要认。
// /qn 静默安装失败时只有这些日志能说明根因，msiexec 自己的退出码（1603）
// 是通用失败码，不区分权限/文件占用/策略拦截。
var msiErrorLine = regexp.MustCompile(`(?i)(?:\berror\b|错误)\s+(\d{4})\b`)

// MsiLogErrorCode 从 MSI /l*v 日志中取出最后一个错误码；没有找到返回 0。
//
// 取最后一个而非第一个：安装事务里会不断出现无害的非致命错误（如某些
// ICE 校验提示、RegisterProduct 前的探测失败），真正让事务失败的是收尾
// 那个。日志上限 1MB 只读尾部，避免损坏/异常大的文件拖慢启动。
func MsiLogErrorCode(logPath string) int {
	data, err := os.ReadFile(logPath)
	if err != nil || len(data) == 0 {
		return 0
	}
	const maxTail = 1 << 20
	if len(data) > maxTail {
		data = data[len(data)-maxTail:]
	}
	matches := msiErrorLine.FindAllSubmatch(data, -1)
	if len(matches) == 0 {
		return 0
	}
	last := matches[len(matches)-1]
	code, err := strconv.Atoi(string(last[1]))
	if err != nil {
		return 0
	}
	return code
}
