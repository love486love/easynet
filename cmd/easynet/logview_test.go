package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadLogFileAt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "easynet.log")
	content := `{"time":"2026-01-01T00:00:00+08:00","level":"INFO","msg":"第一行"}` + "\n" + `{"time":"2026-01-01T00:00:01+08:00","level":"ERROR","msg":"第二行"}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := readLogFileAt(path)
	if err != nil {
		t.Fatalf("读取日志失败: %v", err)
	}
	if f.Name != "easynet.log" || f.Path != path {
		t.Fatalf("路径信息不符: %+v", f)
	}
	if f.Content != content {
		t.Fatalf("内容不符: %q", f.Content)
	}
	if f.Truncated {
		t.Fatal("小文件不应标记截断")
	}
}

func TestReadLogFileAtTruncatesLargeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.log")
	big := strings.Repeat("a", maxLogRead+128)
	if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := readLogFileAt(path)
	if err != nil {
		t.Fatalf("读取大文件失败: %v", err)
	}
	if !f.Truncated {
		t.Fatal("超过上限的文件应标记截断")
	}
	if len(f.Content) != maxLogRead {
		t.Fatalf("应只读取 %d 字节，实际 %d", maxLogRead, len(f.Content))
	}
}

func TestReadLogFileAtRejectsDir(t *testing.T) {
	if _, err := readLogFileAt(t.TempDir()); err == nil {
		t.Fatal("目录应报错而不是当文件读取")
	}
}

func TestListLogDirAtFiltersAndSorts(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	files := []struct {
		name string
		age  time.Duration
	}{
		{"easynet.log", 0},
		{"easynet.log.1", time.Minute},
		{"export.txt", 2 * time.Minute},
		{"other.json", 3 * time.Minute},
		{"image.png", 4 * time.Minute},
		{"readme", 5 * time.Minute},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-f.age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.log"), 0o755); err != nil {
		t.Fatal(err)
	}

	d, err := listLogDirAt(dir)
	if err != nil {
		t.Fatalf("列出目录失败: %v", err)
	}
	if len(d.Files) != 4 {
		t.Fatalf("应只列出 4 个日志文件，实际 %d: %+v", len(d.Files), d.Files)
	}
	want := []string{"easynet.log", "easynet.log.1", "export.txt", "other.json"}
	for i, name := range want {
		if d.Files[i].Name != name {
			t.Fatalf("第 %d 项应为 %s，实际 %s", i, name, d.Files[i].Name)
		}
	}
}

func TestIsLogFileName(t *testing.T) {
	for _, name := range []string{"easynet.log", "easynet.log.1", "easynet.log.2", "导出.TXT", "a.json"} {
		if !isLogFileName(name) {
			t.Errorf("%q 应识别为日志文件", name)
		}
	}
	for _, name := range []string{"easynet.exe", "image.png", "readme", "notes.md"} {
		if isLogFileName(name) {
			t.Errorf("%q 不应识别为日志文件", name)
		}
	}
}
