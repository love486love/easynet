package logx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withSmallLimit 把轮转阈值临时调小，测试不必真的写 5 MB。
func withSmallLimit(t *testing.T, n int64) {
	t.Helper()
	old := maxLogSize
	maxLogSize = n
	t.Cleanup(func() { maxLogSize = old })
}

// 运行期超过阈值就要归档，不能只在启动时检查一次。
func TestRotatesWhileRunning(t *testing.T) {
	withSmallLimit(t, 512)
	dir := t.TempDir()

	lg, closeLog, err := New(dir)
	if err != nil {
		t.Fatalf("创建日志失败: %v", err)
	}
	for i := 0; i < 30; i++ {
		lg.Info("填充", "序号", i, "内容", strings.Repeat("x", 64))
	}
	if err := closeLog(); err != nil {
		t.Fatalf("关闭日志失败: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "easynet.log.1")); err != nil {
		t.Fatalf("运行期应产生归档文件: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, "easynet.log"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > maxLogSize+1024 {
		t.Fatalf("主文件应保持在小体积内，实际 %d 字节", fi.Size())
	}
}

// 两个进程同时持有文件时轮转必然被 Windows 拒绝，但日志一条都不能丢。
func TestRotateDeferredWhenFileHeldByAnotherWriter(t *testing.T) {
	withSmallLimit(t, 512)
	dir := t.TempDir()
	path := filepath.Join(dir, "easynet.log")

	a, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	if _, err := a.Write([]byte(strings.Repeat("a", 700) + "\n")); err != nil {
		t.Fatalf("触发轮转的写入不应报错: %v", err)
	}
	if _, err := b.Write([]byte("来自另一个进程\n")); err != nil {
		t.Fatalf("另一进程写入失败: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "来自另一个进程") {
		t.Fatalf("轮转失败时丢了日志: %q", data)
	}
	if !strings.Contains(string(data), "aaaa") {
		t.Fatalf("触发轮转的那条日志也不应丢: %q", data)
	}
}

// 路径指向的文件被换掉后（外部归档、杀软移动等），写入必须跟随当前路径。
func TestFollowsCurrentPath(t *testing.T) {
	dir := t.TempDir()
	origin := filepath.Join(dir, "easynet.log")
	moved := filepath.Join(dir, "elsewhere.log")

	lf, err := openLog(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	if _, err := lf.Write([]byte("第一条\n")); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(moved, []byte("原有内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lf.path = moved
	if _, err := lf.Write([]byte("第二条\n")); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(moved)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "第二条") {
		t.Fatalf("应写入当前路径指向的文件: %q", data)
	}
	old, err := os.ReadFile(origin)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(old), "第二条") {
		t.Fatalf("不应继续写入已被换走的旧文件: %q", old)
	}
}

func TestMaskURLAndMaskAccount(t *testing.T) {
	raw := "http://172.16.121.9:801/eportal/portal/login?user_account=2023001&user_password=hunter2&wlan_user_mac=aabbcc"
	got := MaskURL(raw)
	for _, secret := range []string{"hunter2", "2023001", "aabbcc"} {
		if strings.Contains(got, secret) {
			t.Fatalf("敏感值 %q 泄漏: %q", secret, got)
		}
	}
	if !strings.Contains(got, "user_password=***") {
		t.Fatalf("应保留参数名并打码: %q", got)
	}

	if got := MaskAccount("2023001"); got != "20****01" {
		t.Fatalf("账号打码结果不符: %q", got)
	}
	if got := MaskAccount("123"); got != "***" {
		t.Fatalf("短账号应整体打码: %q", got)
	}
}
