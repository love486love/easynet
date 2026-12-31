// Package logx 提供结构化日志、脱敏与轮转。
// 任何可能包含凭据的字段都必须先过 MaskURL / MaskAccount。
package logx

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// maxLogSize 是单个日志文件的上限。写成变量是为了让测试能用小阈值。
var maxLogSize int64 = 5 << 20 // 5 MB

const keepFiles = 3

var sensitiveParams = regexp.MustCompile(`(user_password|wlan_user_mac|usermac|user_account)=([^&"'\s]+)`)

// New 在 dir 下创建 easynet.log 并返回 JSON 行格式的 logger。
// 返回的 close 函数必须在退出前调用。
func New(dir string) (*slog.Logger, func() error, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, "easynet.log")
	// 启动时先把超限的旧文件归档一次；失败也不影响运行，写入时还会再试。
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLogSize {
		_ = shift(path)
	}

	rf, err := openLog(path)
	if err != nil {
		return nil, nil, err
	}
	handler := slog.NewJSONHandler(rf, &slog.HandlerOptions{Level: slog.LevelInfo})
	return slog.New(handler), rf.Close, nil
}

// logFile 是带轮转的日志文件，界面与守护两个进程会同时写同一个路径。
//
// 两个隐患在这里一并处理：
//  1. 运行期轮转：每次写入前检查大小，超限就归档，不再只在启动时检查一次；
//  2. 跟随当前文件：另一个进程轮转后，本进程手里的旧句柄会指向已改名的
//     归档文件，日志就此"消失"。写入前比对路径与句柄是否同一个文件，
//     不是就重新打开主文件。
type logFile struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func openLog(path string) (*logFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	lf := &logFile{path: path, f: f}
	if fi, err := f.Stat(); err == nil {
		lf.size = fi.Size()
	}
	return lf, nil
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.f == nil {
		// 上一轮轮转没能重新打开文件：再试一次，仍失败就如实报错，不静默丢日志。
		l.reopen()
		if l.f == nil {
			return 0, fmt.Errorf("日志文件不可写")
		}
	}

	l.followCurrentFile()
	if l.f != nil && l.size+int64(len(p)) > maxLogSize {
		l.rotate()
	}
	if l.f == nil {
		return 0, fmt.Errorf("日志文件不可写")
	}

	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// followCurrentFile 保证写入的始终是当前路径指向的文件。
func (l *logFile) followCurrentFile() {
	if l.f == nil {
		l.reopen()
		return
	}
	cur, err := os.Stat(l.path)
	if err != nil {
		// 主文件不存在（被别的进程归档或被删）：重新创建，日志回到主文件。
		l.reopen()
		return
	}
	ours, err := l.f.Stat()
	if err != nil || !os.SameFile(cur, ours) {
		// 路径已指向别的文件：本进程持有的是被归档的旧句柄。
		l.reopen()
		return
	}
	// 同一个文件但被别的进程追加过：同步大小，避免轮转判断失准。
	if cur.Size() > l.size {
		l.size = cur.Size()
	}
}

// reopen 换成指向当前路径的新句柄；打不开就保持原状，下次写入再试。
func (l *logFile) reopen() {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	if l.f != nil {
		_ = l.f.Close()
	}
	l.f = f
	l.size = 0
	if fi, err := f.Stat(); err == nil {
		l.size = fi.Size()
	}
}

// rotate 归档当前文件并重新打开主文件。
//
// Windows 不允许对已打开的文件改名或删除（实测：本进程自己持有句柄也不行），
// 所以必须先关掉自己的句柄再归档。若另一个进程也正打开着同一个文件，
// 归档同样会被拒绝——此时恢复写入、等下次再试，绝不因为轮转丢日志。
func (l *logFile) rotate() {
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	_ = shift(l.path)
	l.reopen()
}

func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// shift 把 path 归档为 path.1，并把旧的归档依次后推。
func shift(path string) error {
	_ = os.Remove(fmt.Sprintf("%s.%d", path, keepFiles-1))
	for i := keepFiles - 2; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1))
	}
	return os.Rename(path, path+".1")
}

// MaskURL 把 URL 中的密码、MAC 等敏感参数替换为 ***。
func MaskURL(s string) string {
	return sensitiveParams.ReplaceAllString(s, "$1=***")
}

// MaskAccount 保留账号首尾各两位，其余打码。
func MaskAccount(s string) string {
	r := []rune(s)
	if len(r) <= 4 {
		return "***"
	}
	return string(r[:2]) + "****" + string(r[len(r)-2:])
}
