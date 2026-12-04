package update

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Lexo0522/one-key-dialer/internal/i18n"
	"github.com/Lexo0522/one-key-dialer/internal/model"
	"github.com/Lexo0522/one-key-dialer/internal/platform"
)

// Prepare 把已校验的安装包展开/生成更新脚本。
// waitPIDs:安装前必须退出的进程(代理自身 + 全部 UI 进程)。
func (m *Module) Prepare(pkg *VerifiedPackage, progress Progress, waitPIDs []int) (*PreparedUpdate, error) {
	if pkg == nil || pkg.File == "" {
		return nil, ErrNoPackageFile
	}
	if _, err := os.Stat(pkg.File); err != nil {
		return nil, ErrNoPackageFile
	}
	installDir := platform.InstallDir()
	staged := filepath.Join(m.updatesDir, StagedDirPrefix+strconv.FormatInt(time.Now().UnixMilli(), 10))
	if err := os.MkdirAll(staged, 0o755); err != nil {
		return nil, err
	}
	pids := collectWaitPIDs(waitPIDs)
	lower := strings.ToLower(pkg.File)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		if progress != nil {
			progress.OnStatus(i18n.T("update.unzipping2"))
		}
		if err := unzip(pkg.File, staged, progress); err != nil {
			return nil, err
		}
		payloadRoot := findPayloadRoot(staged)
		script, err := m.writeZipApplyScript(installDir, payloadRoot, pids)
		if err != nil {
			return nil, err
		}
		return &PreparedUpdate{ApplyScript: script, Kind: "zip"}, nil
	case strings.HasSuffix(lower, ".msi"):
		script, err := m.writeMsiApplyScript(pkg.File, installDir, pids)
		if err != nil {
			return nil, err
		}
		return &PreparedUpdate{ApplyScript: script, Kind: "msi"}, nil
	case strings.HasSuffix(lower, ".exe"):
		script, err := m.writeExeApplyScript(pkg.File, installDir, pids)
		if err != nil {
			return nil, err
		}
		return &PreparedUpdate{ApplyScript: script, Kind: "exe"}, nil
	}
	return nil, errors.New(i18n.Tf("update.badType", filepath.Base(pkg.File)))
}

// collectWaitPIDs 汇总待等待的 PID:代理自身恒在首位,附加全部 UI 进程;去重去非法值。
func collectWaitPIDs(extra []int) []int {
	seen := make(map[int]bool, len(extra)+1)
	pids := make([]int, 0, len(extra)+1)
	for _, p := range append([]int{os.Getpid()}, extra...) {
		if p > 0 && !seen[p] {
			seen[p] = true
			pids = append(pids, p)
		}
	}
	return pids
}

// LaunchInstall 以隐藏控制台的方式启动更新脚本；仅当确认启动成功才返回 true。
func (m *Module) LaunchInstall(prepared *PreparedUpdate) bool {
	if prepared == nil || prepared.ApplyScript == "" {
		return false
	}
	if _, err := os.Stat(prepared.ApplyScript); err != nil {
		return false
	}
	err := platform.LaunchDetached([]string{"cmd.exe", "/c", prepared.ApplyScript},
		filepath.Dir(prepared.ApplyScript))
	return err == nil
}

// unzip 解压 zip 到目标目录（含路径逃逸检查），每 256KB 上报一次进度。
func unzip(zipPath, dest string, progress Progress) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	var total int64
	for _, f := range r.File {
		if !f.FileInfo().IsDir() {
			total += int64(f.UncompressedSize64)
		}
	}
	var done, lastReport int64

	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		out := filepath.Join(dest, filepath.FromSlash(name))
		if !strings.HasPrefix(filepath.Clean(out), filepath.Clean(dest)+string(os.PathSeparator)) &&
			filepath.Clean(out) != filepath.Clean(dest) {
			return errors.New(i18n.Tf("update.badZipPath", f.Name))
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			src.Close()
			return err
		}
		buf := make([]byte, CopyBufferBytes)
		for {
			n, rerr := src.Read(buf)
			if n > 0 {
				if _, werr := dst.Write(buf[:n]); werr != nil {
					src.Close()
					dst.Close()
					return werr
				}
				done += int64(n)
				if total > 0 && done-lastReport >= ProgressReportBytes {
					if progress != nil {
						progress.OnProgress(done, total)
					}
					lastReport = done
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				src.Close()
				dst.Close()
				return rerr
			}
		}
		src.Close()
		dst.Close()
	}
	if progress != nil && total > 0 {
		progress.OnProgress(total, total)
	}
	return nil
}

// findPayloadRoot 定位解压后的有效负载根目录。
func findPayloadRoot(staged string) string {
	entries, err := os.ReadDir(staged)
	if err != nil || len(entries) == 0 {
		return staged
	}
	dirCount := 0
	var onlyDir string
	for _, e := range entries {
		if e.IsDir() {
			dirCount++
			onlyDir = e.Name()
		}
	}
	if dirCount == 1 && len(entries) == 1 {
		return filepath.Join(staged, onlyDir)
	}
	for _, e := range entries {
		if e.IsDir() {
			candidate := filepath.Join(staged, e.Name())
			if _, err := os.Stat(filepath.Join(candidate, model.AppName)); err == nil {
				return candidate
			}
		}
	}
	if _, err := os.Stat(filepath.Join(staged, model.AppName)); err == nil {
		return staged
	}
	if onlyDir != "" {
		return filepath.Join(staged, onlyDir)
	}
	return staged
}

func (m *Module) writeApplyScript(body func(w *scriptWriter)) (string, error) {
	scriptPath := filepath.Join(m.updatesDir, ApplyScriptName)
	f, err := os.Create(scriptPath)
	if err != nil {
		return "", err
	}
	w := &scriptWriter{f: f}
	w.line("@echo off")
	w.line("chcp 65001 >nul")
	body(w)
	w.line("exit /b 0")
	if err := w.err(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// 收紧失败同样不推翻脚本生成：脚本本身已经完整落盘、可以执行，只是
	// %APPDATA%\PPPoEDialer\updates\ 下这个 bat 会被同用户的其他进程读到。
	// 如实返回错误，让调用方决定要不要提示，而不是像之前那样无声无息。
	if err := platform.RestrictToOwner(scriptPath); err != nil {
		return "", err
	}
	return scriptPath, nil
}

func (m *Module) writeZipApplyScript(installDir, payloadRoot string, pids []int) (string, error) {
	return m.writeApplyScript(func(w *scriptWriter) {
		writeWaitForAppExit(w, pids)
		wline(w, `set "SRC=`+payloadRoot+`"`)
		wline(w, `set "DST=`+installDir+`"`)
		wline(w, `if not exist "%SRC%\" (`)
		wline(w, "  echo Source missing")
		wline(w, "  pause")
		wline(w, "  exit /b 1")
		wline(w, ")")
		wline(w, `if not exist "%DST%\" (`)
		wline(w, "  echo Install dir missing: %DST%")
		wline(w, "  pause")
		wline(w, "  exit /b 1")
		wline(w, ")")
		// 安装目录绝不能是临时目录。旧版 InstallDir() 会把 Wails 生成绑定时
		// 编译出的 %TEMP%\wailsbindings.exe 当成程序本体,导致 DST 变成
		// %TEMP% —— 新版 exe 被写进 %TEMP% 并从那里启动,开机自启动也指向
		// 那,一个会被磁盘清理掉的副本就此接管。兜底拦住,即使脚本是旧版
		// 生成、或 DST 因任何原因异常,也绝不往 %TEMP% 写。
		// 用 findstr 而非 find:/I 模式串是正则,含 \ 与 . 都会失配。
		wline(w, `echo "%DST%" | findstr /I /C:"%TEMP%" >nul 2>nul && (`)
		wline(w, "  echo Refusing to install into a temporary directory.")
		wline(w, "  pause")
		wline(w, "  exit /b 1")
		wline(w, ")")
		wline(w, `rem Writability probe - a Program Files install must use the MSI`)
		wline(w, `copy /y nul "%DST%\`+WritabilityProbeFile+`" >nul 2>nul`)
		wline(w, "if errorlevel 1 (")
		wline(w, "  echo Install dir is not writable. Use the MSI package instead.")
		wline(w, "  pause")
		wline(w, "  exit /b 1")
		wline(w, ")")
		wline(w, `del "%DST%\`+WritabilityProbeFile+`" >nul 2>nul`)
		wline(w, `xcopy "%SRC%\*" "%DST%\" /E /Y /I /Q`)
		wline(w, "if errorlevel 1 (")
		wline(w, "  echo Copy failed")
		wline(w, "  pause")
		wline(w, "  exit /b 1")
		wline(w, ")")
		wline(w, `echo Applying PPPoEDialer update...`)
		writeRelaunch(w, installDir)
		wline(w, "endlocal")
	})
}

func (m *Module) writeMsiApplyScript(msiPath, installDir string, pids []int) (string, error) {
	// 必须是完全静默的安装。msiexec /i 省略 /q 时，UI 级别走的是
	// MsiSetInternalUI 文档里的 DEFAULT，落到 GUI 进程是 FULL(5) 而不是
	// 静默(2)：不传 /qn 的话，升级时会把整套欢迎页/许可协议页弹给用户，
	// 包括里面新增的两个安装选项复选框，而用户此刻只是在等程序自己更新完。
	//
	// SILENTUPDATE=1 同时告诉 MSI 别执行装完即启动那个自定义动作：
	// 重启由本脚本末尾的 writeRelaunch 负责，两边都启动只会和单实例
	// 互斥体打架，还会让用户以为更新卡住了。这是调用方与 MSI 之间的
	// 显式约定——UILevel 在升级路径上拦不住这件事。
	//
	// 提权是另一回事，不能靠 /qn 省掉：脚本由 CreateProcess 启动，直接跑
	// msiexec 继承的是标准用户令牌。per-machine 包的 MajorUpgrade 要先删旧
	// 版本，标准用户做不到——实测 error 1730 + 退出码 1603。这里让脚本自己
	// 用 PowerShell Start-Process -Verb RunAs 带开关重跑一次（内部是
	// ShellExecute "runas"），UAC 对话框在系统安全桌面上弹出，脚本的
	// CREATE_NO_WINDOW 不影响它。
	//
	// 退出码不能靠 -PassThru：UAC 跨令牌（标准用户输入另一管理员凭据）时
	// Start-Process 拿不到 ExitCode，null 会被当成 0、把失败报成成功。改为
	// 提权实例自己把 msiexec 的 %errorlevel% 写进 MsiResultName，外层读它。
	// 提权是新进程、不继承环境变量，因此所有路径都以字面量写进两个分支。
	logPath := filepath.Join(m.updatesDir, MsiLogName)
	resultPath := filepath.Join(m.updatesDir, MsiResultName)
	markerPath := filepath.Join(m.updatesDir, FailureMarkerName)
	return m.writeApplyScript(func(w *scriptWriter) {
		// 提权分支必须放最前：%~1 命中开关就跳过去，不重复等待进程退出。
		wline(w, `if "%~1"=="`+ElevatedMsiArg+`" goto msi_install_elevated`)
		wline(w, "echo Installing MSI update (administrator privileges may be requested)...")
		writeWaitForAppExit(w, pids)
		// 清掉上一轮的标记与结果：否则上一轮失败会在这一轮成功时被误报，
		// 或者残留结果让外层把这次的 UAC 拒绝读成上一次的成功码。
		wline(w, `if exist "`+markerPath+`" del "`+markerPath+`" >nul 2>nul`)
		wline(w, `if exist "`+resultPath+`" del "`+resultPath+`" >nul 2>nul`)
		wline(w, `if exist "`+logPath+`" del "`+logPath+`" >nul 2>nul`)
		wline(w, `powershell -NoProfile -Command "try { Start-Process -FilePath '%~f0' -ArgumentList '`+ElevatedMsiArg+`' -Verb RunAs -Wait -ErrorAction Stop; exit 0 } catch { exit 1223 }"`)
		// UAC 被拒 / 提权失败：PowerShell 以 1223 退出
		wline(w, "if errorlevel 1 if not errorlevel 1224 goto msi_uac_denied")
		// 提权实例没写结果文件 = 脚本没跑起来，也按提权失败处理
		wline(w, `if not exist "`+resultPath+`" goto msi_uac_denied`)
		wline(w, `set "MSI_CODE="`)
		wline(w, `set /p MSI_CODE=<"`+resultPath+`"`)
		// echo 重定向可能带尾随空格，set /a 归一化成纯数字再比较
		wline(w, `set /a MSI_CODE=MSI_CODE+0 >nul 2>nul`)
		wline(w, `if not "%MSI_CODE%"=="0" if not "%MSI_CODE%"=="3010" goto msi_failed`)
		wline(w, `if exist "`+filepath.Join(installDir, model.AppName)+`" (`)
		writeRelaunch(w, installDir)
		wline(w, ")")
		wline(w, "exit /b 0")
		wline(w, ":msi_uac_denied")
		wline(w, "echo Administrator privileges were not granted.")
		// 失败对用户不可见：脚本跑在隐藏控制台里，pause 等不到输入。把退出码
		// 写成标记文件，应用下次启动读取后以托盘气泡告知（见 app_update.go
		// 的 reportLastUpdateFailure）。echo 重定向可能带前导空格，读取端
		// 已做 TrimSpace。1223 特指 UAC 被拒，应用据此给出准确提示。
		wline(w, `> "`+markerPath+`" echo `+strconv.Itoa(UacDeniedExitCode))
		writeRelaunch(w, installDir)
		wline(w, "exit /b 1")
		wline(w, ":msi_failed")
		wline(w, `echo MSI install failed (code %MSI_CODE%). See "`+logPath+`" for details.`)
		wline(w, `> "`+markerPath+`" echo %MSI_CODE%`)
		writeRelaunch(w, installDir)
		wline(w, "exit /b 1")
		wline(w, ":msi_install_elevated")
		wline(w, `msiexec /i "`+msiPath+`" /qn /norestart /l*v "`+logPath+`" SILENTUPDATE=1`)
		wline(w, `> "`+resultPath+`" echo %errorlevel%`)
		wline(w, "exit /b 0")
	})
}

func (m *Module) writeExeApplyScript(exePath, installDir string, pids []int) (string, error) {
	return m.writeApplyScript(func(w *scriptWriter) {
		wline(w, "echo Launching installer...")
		writeWaitForAppExit(w, pids)
		wline(w, `start "" /D "`+installDir+`" "`+exePath+`"`)
	})
}

// writeWaitForAppExit 依次等待每个进程退出(代理 + 全部 UI)。
// PID 列表已由 Prepare 经 collectWaitPIDs 汇总去重。
func writeWaitForAppExit(w *scriptWriter, pids []int) {
	for _, pid := range pids {
		wline(w, fmt.Sprintf("rem Wait up to %ds for the running app to exit (PID %d)", WaitForExitLoopCount, pid))
		wline(w, fmt.Sprintf("for /L %%%%i in (1,1,%d) do (", WaitForExitLoopCount))
		// 休眠必须用 WaitSleepCmd：本脚本在隐藏控制台 + NUL stdin 下运行，
		// timeout 在这里不会睡（详见 WaitSleepCmd 的注释）。进程已退出时
		// tasklist | find 失败，&& 短路，整轮循环瞬间跑完，不会白等。
		wline(w, fmt.Sprintf(`  tasklist /FI "PID eq %d" 2>nul | find /I "%d" >nul 2>nul && %s`, pid, pid, WaitSleepCmd))
		wline(w, ")")
	}
}

func writeRelaunch(w *scriptWriter, installDir string) {
	exe := filepath.Join(installDir, model.AppName)
	wline(w, `start "" /D "`+installDir+`" "`+exe+`"`)
}

func wline(w *scriptWriter, s string) { w.line(s) }

// scriptWriter 包装文件写入并记住首个错误。
type scriptWriter struct {
	f     io.Writer
	first error
}

func (w *scriptWriter) line(s string) {
	if w.first != nil {
		return
	}
	_, err := io.WriteString(w.f, s+"\r\n")
	if err != nil && w.first == nil {
		w.first = err
	}
}

func (w *scriptWriter) err() error { return w.first }
