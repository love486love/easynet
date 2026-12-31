package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestIsAccessDenied(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"permission", fs.ErrPermission, true},
		{"windows文案", errors.New(`rename a b: Access is denied.`), true},
		{"中文文案", errors.New("对路径的访问被拒绝"), false}, // 该文案不在匹配集（保持最小面）
		{"包装后", wrapErr(fs.ErrPermission), true},
		{"无关错误", errors.New("file not found"), false},
	}
	for _, c := range cases {
		if got := isAccessDenied(c.err); got != c.want {
			t.Errorf("%s: isAccessDenied=%v want %v", c.name, got, c.want)
		}
	}
}

// wrapErr 模拟 selfupdate 对底层错误的包装（保留错误链）。
func wrapErr(err error) error { return fmt.Errorf("apply failed: %w", err) }

func TestWriteUpdateHelper(t *testing.T) {
	dir := t.TempDir()
	path := writeUpdateHelper(dir)
	if path == "" {
		t.Fatal("应生成脚本路径")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取脚本失败: %v", err)
	}
	script := string(raw)
	// 关键步骤：等待旧进程 / 备份但不改名 / 原子覆盖替换 / 失败保留旧版 / 回传结果
	for _, needle := range []string{
		".easynet.exe.old", ".easynet.exe.new", "easynet.exe", "start",
		"move /y", "copy /y", "update-result.txt", "timeout", "denied",
	} {
		if !strings.Contains(script, needle) {
			t.Errorf("脚本缺少 %q", needle)
		}
	}
	// 不能再出现「先把 easynet.exe 改名成 .old」：那会在新文件落盘失败时丢失主程序。
	if strings.Contains(script, `ren "easynet.exe" ".easynet.exe.old"`) {
		t.Error("脚本不应先把 easynet.exe 改名为备份")
	}
	// 失败时不返回路径
	if p := writeUpdateHelper(filepath.Join(dir, "not-exist", "sub")); p != "" && !filepath.IsAbs(p) {
		t.Errorf("返回路径应为绝对路径: %q", p)
	}
}

// 成功升级后残留的旧版本备份应在下次启动时清掉。
func TestCleanupUpdateResidueRemovesBackup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "easynet.exe")
	if err := os.WriteFile(target, []byte("new"), 0o644); err != nil {
		t.Fatalf("写目标失败: %v", err)
	}
	_, old := updatePaths(target)
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatalf("写备份失败: %v", err)
	}

	if !cleanupUpdateResidueAt(target) {
		t.Fatal("应删除旧版本备份")
	}
	if fileExists(old) {
		t.Fatal("备份仍然存在")
	}
	if !fileExists(target) {
		t.Fatal("当前版本不应被删除")
	}
}

// 目标文件缺失时，备份是唯一的可执行文件：应恢复到目标位置，而不是删掉。
func TestCleanupUpdateResidueRestoresMissingTarget(t *testing.T) {
	for _, suffix := range []string{"", ".probe"} {
		t.Run("suffix="+suffix, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "easynet.exe")
			_, old := updatePaths(target)
			src := old + suffix
			if err := os.WriteFile(src, []byte("only"), 0o644); err != nil {
				t.Fatalf("写备份失败: %v", err)
			}

			cleanupUpdateResidueAt(target)
			if !fileExists(target) {
				t.Fatal("目标文件应被恢复")
			}
			if fileExists(src) {
				t.Fatal("恢复后不应留下残留")
			}
			if raw, err := os.ReadFile(target); err != nil || string(raw) != "only" {
				t.Fatalf("恢复内容错误: %v", err)
			}
		})
	}
}

// 目标缺失且没有旧备份时，上次下载好的新文件也能把程序恢复出来。
func TestCleanupUpdateResidueRestoresMissingTargetFromNew(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "easynet.exe")
	neu, _ := updatePaths(target)
	if err := os.WriteFile(neu, []byte("new"), 0o644); err != nil {
		t.Fatalf("写新文件失败: %v", err)
	}

	cleanupUpdateResidueAt(target)
	if !fileExists(target) {
		t.Fatal("目标文件应由新文件恢复")
	}
	if fileExists(neu) {
		t.Fatal("恢复后不应留下 .new")
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "new" {
		t.Fatalf("恢复内容错误: %v", err)
	}
}

// 目标存在时，上次失败留下的 .new 属于残留，应清掉避免占用空间。
func TestCleanupUpdateResidueRemovesNewResidue(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "easynet.exe")
	neu, _ := updatePaths(target)
	for _, p := range []string{target, neu} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("写入 %s 失败: %v", p, err)
		}
	}

	cleanupUpdateResidueAt(target)
	if !fileExists(target) {
		t.Fatal("当前版本不应被删除")
	}
	if fileExists(neu) {
		t.Fatal("目标存在时应清掉 .new 残留")
	}
}

// 上次更新的结果文件要写进日志并被清掉。
func TestReportUpdateResult(t *testing.T) {
	for _, tc := range []struct {
		res  string
		want string
	}{
		{"ok", "上次更新已完成"},
		{"denied", "替换程序文件被拒绝"},
		{"timeout", "旧进程未在超时前退出"},
		{"missing-new", "缺少新版本文件"},
	} {
		t.Run(tc.res, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "update-result.txt"), []byte(tc.res+"\r\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			reportUpdateResultAt(dir, slog.New(slog.NewTextHandler(&buf, nil)))
			if !strings.Contains(buf.String(), tc.want) {
				t.Fatalf("日志缺少 %q，实际 %q", tc.want, buf.String())
			}
			if fileExists(filepath.Join(dir, "update-result.txt")) {
				t.Fatal("结果文件应被删除")
			}
		})
	}
}

// 落盘后的新版本要读回校验大小与 SHA256，避免磁盘上留下半个文件。
func TestVerifyStagedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "staged")
	want := []byte("new-binary-content")
	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyStagedFile(path, want); err != nil {
		t.Fatalf("内容一致时不应报错: %v", err)
	}
	if err := verifyStagedFile(path, []byte("other")); err == nil {
		t.Fatal("内容不符时应报错")
	}
	if err := verifyStagedFile(path, append(append([]byte{}, want...), 'x')); err == nil {
		t.Fatal("大小不符时应报错")
	}
}

// helperForTest 生成去掉真实进程等待与启动动作的脚本，避免测试受本机 easynet 进程影响。
func helperForTest(t *testing.T, dir string) string {
	t.Helper()
	script := writeUpdateHelper(dir)
	if script == "" {
		t.Fatal("应生成脚本")
	}
	raw, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	s = strings.ReplaceAll(s, `tasklist /nh /fi "imagename eq easynet.exe" 2>nul | find /i "easynet.exe" >nul`, "cmd /c exit /b 1")
	s = strings.ReplaceAll(s, `start "" "easynet.exe"`, "rem start skipped")
	// 缩短占用场景的重试等待
	s = strings.Replace(s, "if %TRY% lss 5", "if %TRY% lss 2", 1)
	if err := os.WriteFile(script, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return script
}

func runHelper(t *testing.T, dir, script string) int {
	t.Helper()
	cmd := exec.Command("cmd", "/c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		t.Logf("脚本输出（退出码 %d）:\n%s", ee.ExitCode(), out)
		return ee.ExitCode()
	}
	t.Fatalf("运行脚本失败: %v", err)
	return -1
}

// 正常场景：旧进程已退出，新文件覆盖主程序，备份保留旧版。
func TestUpdateHelperReplacesProgram(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "easynet.exe")
	neu, old := updatePaths(target)
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(neu, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	script := helperForTest(t, dir)
	if code := runHelper(t, dir, script); code != 0 {
		t.Fatalf("替换应成功，退出码 %d", code)
	}
	if raw, _ := os.ReadFile(target); string(raw) != "new" {
		t.Fatalf("主程序应更新为新版本，实际 %q", raw)
	}
	if raw, _ := os.ReadFile(old); string(raw) != "old" {
		t.Fatalf("应保留旧版本备份，实际 %q", raw)
	}
	if fileExists(neu) {
		t.Fatal("替换成功后不应留下 .new")
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "update-result.txt")); strings.TrimSpace(string(raw)) != "ok" {
		t.Fatalf("结果应为 ok，实际 %q", raw)
	}
}

// 最关键的场景：主程序被占用（安全软件或旧进程）导致替换被拒时，
// easynet.exe 必须还在原位、内容仍是旧版本，不能被改名或删除。
func TestUpdateHelperKeepsOldProgramWhenReplaceDenied(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "easynet.exe")
	neu, _ := updatePaths(target)
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(neu, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 以独占方式打开主程序，模拟被安全软件/旧进程锁定。
	p, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("锁定测试文件失败: %v", err)
	}

	script := helperForTest(t, dir)
	code := runHelper(t, dir, script)
	// 先释放测试持有的独占句柄，再检查磁盘上的文件。
	_ = syscall.CloseHandle(h)
	if code != 4 {
		t.Fatalf("替换被拒应返回 4，实际 %d", code)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "old" {
		t.Fatalf("替换失败后旧程序必须完好留在原位: err=%v 内容=%q", err, raw)
	}
	if !fileExists(neu) {
		t.Fatal("替换失败时应保留 .new 供下次重试")
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "update-result.txt")); strings.TrimSpace(string(raw)) != "denied" {
		t.Fatalf("结果应为 denied，实际 %q", raw)
	}
}

// 缺少新文件时不动主程序，只回传失败原因。
func TestUpdateHelperMissingNew(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "easynet.exe")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := helperForTest(t, dir)
	if code := runHelper(t, dir, script); code != 3 {
		t.Fatalf("缺少新文件应返回 3，实际 %d", code)
	}
	if raw, _ := os.ReadFile(target); string(raw) != "old" {
		t.Fatalf("主程序不应被改动，实际 %q", raw)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "update-result.txt")); strings.TrimSpace(string(raw)) != "missing-new" {
		t.Fatalf("结果应为 missing-new，实际 %q", raw)
	}
}
