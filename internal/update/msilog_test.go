package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMsiLogErrorCode(t *testing.T) {
	t.Run("取最后一个错误码", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "msi.log")
		log := "MSI (s) (10:10) [10:00:00]: Note: 1: 2262\n" +
			"产品: PPPoEDialer -- 错误 1730。你必须是 Administrator 才能删除此应用程序。\n" +
			"MSI (s) (10:10) [10:00:01]: Product: PPPoEDialer -- Installation failed.\n" +
			"MSI (s) (10:10) [10:00:01]: Windows Installer 已安装产品。安装成功或错误状态: 1603。\n"
		if err := os.WriteFile(p, []byte(log), 0o644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		// 中文系统的日志行是「错误 1730。」，必须能识别；1603 写在
		// 「错误状态: 1603」里，不是错误码行，不应被误当成根因。
		if got := MsiLogErrorCode(p); got != 1730 {
			t.Fatalf("中文错误行未识别，got %d, want 1730", got)
		}
	})

	t.Run("多错误码取最后一个", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "msi.log")
		log := "Error 1708. A setup file could not be found.\n" +
			"MSI (c): Product: PPPoEDialer -- Error 1730.\n"
		if err := os.WriteFile(p, []byte(log), 0o644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		if got := MsiLogErrorCode(p); got != 1730 {
			t.Fatalf("MsiLogErrorCode = %d, want 1730 (last error wins)", got)
		}
	})

	t.Run("无日志返回零", func(t *testing.T) {
		if got := MsiLogErrorCode(filepath.Join(t.TempDir(), "missing.log")); got != 0 {
			t.Fatalf("MsiLogErrorCode(missing) = %d, want 0", got)
		}
	})

	t.Run("超大日志只读尾部", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "big.log")
		head := strings.Repeat("MSI (s): unrelated line\n", 60_000)
		if err := os.WriteFile(p, []byte(head+"Error 1730.\n"), 0o644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		if got := MsiLogErrorCode(p); got != 1730 {
			t.Fatalf("MsiLogErrorCode(big) = %d, want 1730", got)
		}
	})
}
