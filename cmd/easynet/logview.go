package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/love486love/easynet/internal/config"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// maxLogRead 是界面阅览单个日志文件时最多读取的字节数，
// 超过部分截断并标记，避免超大文件把界面卡死。
const maxLogRead = 4 << 20

// maxLogDirFiles 是目录列表最多返回的文件数。
const maxLogDirFiles = 200

// LogFile 是一份已读取到界面的日志文件。
type LogFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
}

// LogFileEntry 是目录中的一个日志文件条目。
type LogFileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

// LogDir 是一个目录下的日志文件列表。
type LogDir struct {
	Path  string         `json:"path"`
	Files []LogFileEntry `json:"files"`
}

// LogOpen 是拖入路径的打开结果：kind 为 file 或 dir。
type LogOpen struct {
	Kind string  `json:"kind"`
	File LogFile `json:"file"`
	Dir  LogDir  `json:"dir"`
}

// PickLogFile 弹出文件选择对话框打开日志文件。取消时返回空 Path。
func (a *App) PickLogFile() (LogFile, error) {
	if a.ctx == nil {
		return LogFile{}, fmt.Errorf("界面尚未就绪，请稍后重试")
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "打开日志文件",
		DefaultDirectory: config.LogDir(),
		Filters: []runtime.FileFilter{
			{DisplayName: "日志文件 (*.log;*.txt;*.json)", Pattern: "*.log;*.txt;*.json"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return LogFile{}, fmt.Errorf("打开文件对话框失败: %w", err)
	}
	if path == "" {
		return LogFile{}, nil
	}
	return readLogFileAt(path)
}

// PickLogDir 弹出目录选择对话框并列出目录下的日志文件。取消时返回空 Path。
func (a *App) PickLogDir() (LogDir, error) {
	if a.ctx == nil {
		return LogDir{}, fmt.Errorf("界面尚未就绪，请稍后重试")
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "选择日志目录",
		DefaultDirectory: config.LogDir(),
	})
	if err != nil {
		return LogDir{}, fmt.Errorf("打开目录对话框失败: %w", err)
	}
	if dir == "" {
		return LogDir{}, nil
	}
	return listLogDirAt(dir)
}

// ReadLogFile 读取指定路径的日志文件（点击目录列表或拖入文件时使用）。
func (a *App) ReadLogFile(path string) (LogFile, error) {
	return readLogFileAt(path)
}

// ListLogDir 列出指定目录下的日志文件（拖入目录时使用）。
func (a *App) ListLogDir(dir string) (LogDir, error) {
	return listLogDirAt(dir)
}

// OpenLogPath 打开拖入的路径：文件直接读取，目录列出其中的日志文件。
func (a *App) OpenLogPath(path string) (LogOpen, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return LogOpen{}, fmt.Errorf("路径为空")
	}
	st, err := os.Stat(path)
	if err != nil {
		return LogOpen{}, fmt.Errorf("无法访问该路径: %v", err)
	}
	if st.IsDir() {
		d, err := listLogDirAt(path)
		if err != nil {
			return LogOpen{}, err
		}
		return LogOpen{Kind: "dir", Dir: d}, nil
	}
	f, err := readLogFileAt(path)
	if err != nil {
		return LogOpen{}, err
	}
	return LogOpen{Kind: "file", File: f}, nil
}

func readLogFileAt(path string) (LogFile, error) {
	st, err := os.Stat(path)
	if err != nil {
		return LogFile{}, fmt.Errorf("无法打开文件: %v", err)
	}
	if st.IsDir() {
		return LogFile{}, fmt.Errorf("这是一个文件夹，请选择日志文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return LogFile{}, fmt.Errorf("无法打开文件: %v", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLogRead))
	if err != nil {
		return LogFile{}, fmt.Errorf("读取文件失败: %v", err)
	}
	return LogFile{
		Path:      path,
		Name:      filepath.Base(path),
		Size:      st.Size(),
		Content:   string(data),
		Truncated: st.Size() > maxLogRead,
	}, nil
}

func listLogDirAt(dir string) (LogDir, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return LogDir{}, fmt.Errorf("无法读取目录: %v", err)
	}
	out := LogDir{Path: dir, Files: []LogFileEntry{}}
	for _, e := range entries {
		if e.IsDir() || !isLogFileName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out.Files = append(out.Files, LogFileEntry{
			Name:    e.Name(),
			Path:    filepath.Join(dir, e.Name()),
			Size:    info.Size(),
			ModTime: info.ModTime().Unix(),
		})
	}
	// 最新修改的排在最前，方便直接看到刚产生的日志。
	sort.Slice(out.Files, func(i, j int) bool {
		return out.Files[i].ModTime > out.Files[j].ModTime
	})
	if len(out.Files) > maxLogDirFiles {
		out.Files = out.Files[:maxLogDirFiles]
	}
	return out, nil
}

// isLogFileName 判断文件名是否像日志：.log/.txt/.json 结尾，
// 或者归档名（easynet.log.1 这类包含 .log. 的名字）。
func isLogFileName(name string) bool {
	lower := strings.ToLower(name)
	switch filepath.Ext(lower) {
	case ".log", ".txt", ".json":
		return true
	}
	return strings.Contains(lower, ".log.")
}
