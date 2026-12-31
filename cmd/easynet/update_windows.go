//go:build windows

package main

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/love486love/easynet/internal/config"
	"github.com/love486love/easynet/internal/state"
)

// uninstallKey 是 Inno Setup 写入的卸载项 AppId，用来判断是否走的安装版。
const uninstallKey = `{6D3E9B52-8C1F-4A7D-9E44-2B7A5F0C1D88}_is1`

func installedMode() bool {
	for _, root := range []string{"HKCU", "HKLM"} {
		key := root + `\Software\Microsoft\Windows\CurrentVersion\Uninstall\` + uninstallKey
		cmd := exec.Command("reg", "query", key)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err == nil {
			return true
		}
	}
	return false
}

// applyInstaller 适用于安装版：下载新版安装包、校验后静默运行。
func applyInstaller(log *slog.Logger, info UpdateInfo, emit progressEmitter) (string, error) {
	if info.setup.API == "" {
		return "", fmt.Errorf("安装版更新需要新版安装包，请到 Release 页面手动下载")
	}
	if info.sum.API == "" {
		return "", fmt.Errorf("当前发布缺少校验文件，请到 Release 页面手动下载")
	}

	sumData, err := downloadAsset(log, info.sum, nil)
	if err != nil {
		return "", fmt.Errorf("下载校验文件失败：%v", err)
	}
	want, err := parseChecksum(sumData, info.setup.Name)
	if err != nil {
		return "", err
	}
	log.Info("已获取校验值", "文件", info.setup.Name, "SHA256", want)

	data, err := downloadAsset(log, info.setup, emit)
	if err != nil {
		log.Error("下载安装包失败", "err", err)
		return "", fmt.Errorf("下载安装包失败：%v", err)
	}

	got := sha256.Sum256(data)
	if !strings.EqualFold(fmt.Sprintf("%x", got), want) {
		log.Error("安装包校验失败，已取消更新", "期望", want, "实际", fmt.Sprintf("%x", got))
		return "", fmt.Errorf("安装包校验失败，已取消更新，当前版本未改动")
	}
	log.Info("安装包校验通过", "SHA256", want)

	// 下载与校验全部通过后才停守护，失败时守护仍可继续工作。
	stopDaemonForUpdate(log)

	path := filepath.Join(os.TempDir(), "easynet-setup.exe")
	if err := os.WriteFile(path, data, 0o755); err != nil {
		log.Error("保存安装包失败", "err", err)
		return "", fmt.Errorf("保存安装包失败：%v", err)
	}

	cmd := exec.Command(path, "/SILENT", "/CLOSEAPPLICATIONS", "/NORESTART")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		log.Error("启动安装程序失败", "err", err)
		return "", fmt.Errorf("启动安装程序失败: %v", err)
	}
	log.Info("安装程序已拉起，进程即将退出")
	time.AfterFunc(300*time.Millisecond, func() { os.Exit(0) })
	return "正在安装新版本，安装完成后会自动打开", nil
}

// stopDaemonForUpdate 让守护先退出，避免新旧版本同时占用 exe。
// 写入停止标记后轮询状态快照，等守护真正退出再继续；超时也不阻塞，
// 后续更新脚本还会等进程全部退出（超时则放弃替换，旧版本保留）。
func stopDaemonForUpdate(log *slog.Logger) {
	dir, err := config.UserDir()
	if err != nil {
		return
	}
	_ = state.RequestStop(dir)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if snap, rerr := state.Read(dir); rerr == nil && snap.State == "stopped" {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	if log != nil {
		log.Warn("等待守护退出超时，更新脚本会继续等待进程结束")
	}
}

// launchHelperAfterExit 以最小化窗口运行更新脚本，由脚本等本进程退出后
// 用 .new 覆盖主程序再启动，失败则保留旧版本。启动失败时返回错误，不退出。
func launchHelperAfterExit(script string) error {
	cmd := exec.Command("cmd", "/c", "start", "", "/min", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Start(); err != nil {
		return err
	}
	time.AfterFunc(500*time.Millisecond, func() { os.Exit(0) })
	return nil
}
