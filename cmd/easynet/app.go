package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/love486love/easynet/internal/app"
	"github.com/love486love/easynet/internal/autostart"
	"github.com/love486love/easynet/internal/config"
	"github.com/love486love/easynet/internal/creds"
	"github.com/love486love/easynet/internal/logx"
	"github.com/love486love/easynet/internal/netinfo"
	"github.com/love486love/easynet/internal/portal"
	"github.com/love486love/easynet/internal/portal/drcom"
	"github.com/love486love/easynet/internal/portal/ruijie"
	"github.com/love486love/easynet/internal/session"
	"github.com/love486love/easynet/internal/state"
	"github.com/love486love/easynet/internal/trust"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App 是绑定到前端的后端对象。
type App struct {
	ctx  context.Context
	prof config.Profile
	dir  string
	// log 是界面进程的日志器。界面与守护写同一个 easynet.log，
	// 排查问题时才能在一个文件里看到完整过程（含检查更新、下载、替换）。
	log      *slog.Logger
	closeLog func() error
	// pendingRuijie 保留一次 OCR 失败的本部登录会话，供用户人工输入验证码；
	// pendingCred 是对应的凭据（账号密码从磁盘重新读取后填充）。
	pendingRuijie *ruijie.Client
	pendingCred   portal.Credential
}

// Status 是状态接口的返回结构（字段名会原样序列化给前端）。
type Status struct {
	State      string `json:"state"`
	SSID       string `json:"ssid"`
	IPv4       string `json:"ipv4"`
	Gateway    string `json:"gateway"`
	GatewayMAC string `json:"gateway_mac"`
	MAC        string `json:"mac"`
	RandomMAC  bool   `json:"random_mac"`
	HasCred    bool   `json:"has_cred"`
	HasTrust   bool   `json:"has_trust"`
	Message    string `json:"message"`
	Detail     string `json:"detail"`
}

// AutostartState 是自启状态。
type AutostartState struct {
	Enabled bool   `json:"enabled"`
	Value   string `json:"value"`
}

// DaemonInfo 是守护进程的当前状态（由 state.json 快照推断）。
type DaemonInfo struct {
	Running bool   `json:"running"`
	State   string `json:"state"`
	Message string `json:"message"`
	// Reason 是自动认证暂停的原因：time_policy / credential / locked。
	Reason string `json:"reason"`
	// RetryAt 是定时恢复的 Unix 秒，0 表示需人工处理。
	RetryAt   int64     `json:"retry_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AccountInfo 是已保存账号的可展示信息（不含密码）。
type AccountInfo struct {
	Username string `json:"username"`
	Carrier  string `json:"carrier"`
	Campus   string `json:"campus"`
	Current  bool   `json:"current"`
}

// CampusInfo 是概览页校区状态。
type CampusInfo struct {
	// Prefer 是用户设定的校区（dongqu/benbu）。设定是唯一权威：
	// 界面滑条只显示它，实际连接单独展示，不覆盖设定。
	Prefer string `json:"prefer"`
	// Auto 是「自动连接校园 Wi-Fi」开关当前是否开启。
	Auto bool `json:"auto"`
	// Connected 是当前连上的校区（dongqu/benbu），未连校园网为空。
	Connected string `json:"connected"`
	SSID      string `json:"ssid"`
}

// NewApp 读取 profile 与用户目录。凭据缺失不视为错误，界面里再引导填写。
func NewApp() *App {
	dir, err := config.UserDir()
	if err != nil {
		dir = filepath.Join(os.TempDir(), "easynet")
	}

	// 用户目录下的 profile.json 可覆盖内置配置（换校区、改门户网段等）；
	// 文件缺失或格式不合法时回退内置默认值，保证界面照常可用。
	// 走 app.LoadProfile 与守护共用同一套查找顺序，避免两边读到不同配置。
	prof, _ := app.LoadProfile("")

	// 界面进程也要写日志：更新检查、下载、替换这些动作只发生在界面进程，
	// 不记下来的话出了问题（例如替换失败）日志里一点痕迹都没有。
	// 日志不可写时退回黑洞，界面照常可用。
	lg, closeLog, lerr := logx.New(config.LogDir())
	if lerr != nil {
		lg = slog.New(slog.NewTextHandler(io.Discard, nil))
		closeLog = func() error { return nil }
	}
	// 更新直连设置随进程启动生效，检查更新与下载共用同一开关。
	initUpdateProxy(dir)
	// 上一次退出后替换的结果写进运行日志（成功 / 被拒 / 超时）。
	reportUpdateResult(lg)
	return &App{prof: prof, dir: dir, log: lg, closeLog: closeLog}
}

// logger 返回日志器，调用方不必判空。
func (a *App) logger() *slog.Logger {
	if a == nil || a.log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return a.log
}

// shutdown 在界面退出前关闭日志文件句柄。
func (a *App) shutdown() {
	if a != nil && a.closeLog != nil {
		_ = a.closeLog()
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.logger().Info("界面启动", "版本", Version)
	// 守护开关默认开启：界面就绪后自动补上，用户不必每次手动点一次。
	go func() {
		// 自启键一致性：旧副本残留（绿色版与安装版混用、目录被移动）
		// 会在开机时抢先启动老版本挤掉新版本，启动时把 Run 键刷回自己。
		if self, err := os.Executable(); err == nil {
			if changed, err := autostart.Ensure(self, daemonArg); err != nil {
				a.logger().Warn("自启动路径校验失败", "err", err)
			} else if changed {
				a.logger().Info("自启动路径已刷新为当前程序", "exe", self)
			}
		}
		time.Sleep(1500 * time.Millisecond)
		_, _ = a.EnsureDaemon()
	}()
	// 守护异常退出（panic、运行错误）时自动拉起，用户不必手动重开。
	go a.watchDaemon()
}

// 异常退出后的自动拉起限制：10 分钟内最多 3 次，
// 守护反复崩溃时不去无限重启。
const (
	crashRestartWindow = 10 * time.Minute
	crashRestartMax    = 3
)

// watchDaemon 监视守护是否异常退出，异常时自动拉起。
// 只认守护自己写下的 crash 原因：用户主动停止（守护开关关闭、托盘退出）
// 走的是正常退出路径，不会被重新拉起。
func (a *App) watchDaemon() {
	var restarts []time.Time
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if a.ctx != nil && a.ctx.Err() != nil {
			return
		}
		snap, err := state.Read(a.dir)
		if err != nil || snap.State != "stopped" || snap.Reason != app.CrashReason {
			continue
		}
		// 先清标记再决定，避免同一次崩溃被反复处理。
		snap.Reason = ""
		_ = state.Write(a.dir, snap)

		if !a.DaemonEnabled() {
			continue
		}
		if _, err := creds.Load(a.dir); err != nil {
			continue
		}
		now := time.Now()
		kept := restarts[:0]
		for _, t := range restarts {
			if now.Sub(t) < crashRestartWindow {
				kept = append(kept, t)
			}
		}
		restarts = kept
		if len(restarts) >= crashRestartMax {
			a.logger().Warn("守护多次异常退出，已停止自动拉起，请查看运行日志")
			continue
		}
		restarts = append(restarts, now)
		a.logger().Warn("检测到守护异常退出，自动重新拉起", "窗口内次数", len(restarts))
		if _, err := a.StartDaemon(); err != nil {
			a.logger().Warn("自动拉起守护失败", "err", err)
		}
	}
}

// Version 返回当前程序版本，供界面显示。
func (a *App) Version() string {
	return Version
}

// Status 采集本机网络与认证状态。
func (a *App) Status() Status {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var st Status
	if ni, err := netinfo.Get(); err == nil {
		st.SSID = ni.SSID
		st.IPv4 = ni.IPv4
		st.Gateway = ni.Gateway
		st.GatewayMAC = ni.GatewayMAC
		st.MAC = ni.MAC
		st.RandomMAC = ni.RandomMAC
	}

	state, _, err := session.ProbeOnce(ctx, a.prof)
	if err != nil {
		st.State = "unknown"
		st.Message = networkHint(err, st.SSID)
		st.Detail = err.Error()
	} else {
		st.State = state.String()
	}

	if store, err := creds.LoadStore(a.dir); err == nil && len(store.Accounts) > 0 {
		st.HasCred = true
	}
	if list, err := trust.Load(a.dir); err == nil && len(list) > 0 {
		st.HasTrust = true
	}
	return st
}

// NetIO 是默认路由网卡的累计收发字节。
type NetIO struct {
	In  uint64 `json:"in"`
	Out uint64 `json:"out"`
}

// Counters 返回默认路由网卡累计收发字节，前端按轮询差分计算实时网速。
func (a *App) Counters() (NetIO, error) {
	in, out, err := netinfo.Counters()
	if err != nil {
		return NetIO{}, err
	}
	return NetIO{In: in, Out: out}, nil
}

// Campus 返回概览页校区状态：用户设定的校区 + 实际连接情况。
// 设定是唯一权威，界面滑条只显示它；实际连接单独展示，不覆盖设定。
func (a *App) Campus() CampusInfo {
	// 设定以磁盘为准：界面与守护读同一个 profile.json，
	// 避免界面拿启动时的内存快照显示过期的设定。
	prof := a.prof
	if p, err := app.LoadProfile(""); err == nil {
		prof = p
	}
	info := CampusInfo{Prefer: prof.Network.PreferCampus, Auto: a.WifiAutoEnabled()}
	if info.Prefer == "" {
		info.Prefer = config.CampusDongqu
	}
	if ni, err := netinfo.Get(); err == nil {
		info.SSID = ni.SSID
		if strings.EqualFold(ni.SSID, prof.Network.SSID) {
			info.Connected = config.CampusDongqu
		}
		for _, s := range prof.Network.ExtraSSIDs {
			if strings.EqualFold(ni.SSID, s) {
				info.Connected = config.CampusBenbu
			}
		}
	}
	return info
}

// SetCampus 设定优先校区并立即请求连接该校区 Wi-Fi。
// 登录仍由守护按探测指纹自动完成（连上哪个校区就连哪个门户）。
func (a *App) SetCampus(campus string) (string, error) {
	if campus != config.CampusDongqu && campus != config.CampusBenbu {
		return "", fmt.Errorf("未知校区: %s", campus)
	}
	name := "东区"
	if campus == config.CampusBenbu {
		name = "本部"
	}

	// 已连该校区任一 SSID：只记录偏好，不重复请求连接。
	ssids := a.prof.SSIDsForCampus(campus)
	if ni, err := netinfo.Get(); err == nil {
		for _, s := range ssids {
			if strings.EqualFold(ni.SSID, s) {
				a.prof.Network.PreferCampus = campus
				if err := config.Save(filepath.Join(a.dir, "profile.json"), a.prof); err != nil {
					return "", fmt.Errorf("保存校区偏好失败: %w", err)
				}
				a.logger().Info("滑条切换", "校区", name, "当前已连接", ni.SSID)
				return "当前已连接" + name + "校园网 " + ni.SSID, nil
			}
		}
	}

	// 按优先级逐个尝试（本部：JXAU 优先，不行再 CMCC-JXAU）。
	var lastErr error
	for _, ssid := range ssids {
		if err := netinfo.Connect(ssid); err != nil {
			lastErr = err
			continue
		}
		a.prof.Network.PreferCampus = campus
		if err := config.Save(filepath.Join(a.dir, "profile.json"), a.prof); err != nil {
			return "", fmt.Errorf("保存校区偏好失败: %w", err)
		}
		a.logger().Info("滑条切换", "校区", name, "请求连接", ssid)
		return "已请求连接" + name + "校园网 " + ssid + "，守护将自动登录", nil
	}
	a.logger().Warn("切换校区连接失败", "校区", name, "ssid", strings.Join(ssids, ","), "err", lastErr)
	return "", fmt.Errorf("连接 %s 失败: %w", strings.Join(ssids, "/"), lastErr)
}

// Login 执行一次认证，返回可展示的结果文案。
func (a *App) Login() (string, error) {
	if store, err := creds.LoadStore(a.dir); err != nil || len(store.Accounts) == 0 {
		return "", fmt.Errorf("尚未保存凭据，请先填写账号密码并保存")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	state, ev, err := session.ProbeOnce(ctx, a.prof)
	if err != nil {
		ni, _ := netinfo.Get()
		a.logger().Warn("手动认证前探测失败", "err", err, "ssid", ni.SSID)
		return "", fmt.Errorf("%s", networkHint(err, ni.SSID))
	}
	if state == portal.StateOnline {
		a.logger().Info("手动认证", "结果", "已在线，跳过")
		return "当前已在线，无需登录", nil
	}

	// 与守护一致：按用户选择的校区锁定门户与协议，不按探测指纹猜。
	plan := session.Plan(a.prof)
	ep, warns := session.EndpointForCampus(a.prof, ev)
	for _, w := range warns {
		a.logger().Warn("网关参数告警", "detail", w)
	}
	useRuijie := plan.UseRuijie
	campus := plan.Campus
	secret, err := creds.LoadForCampus(a.dir, campus)
	if err != nil {
		return "", err
	}

	cred := portal.Credential{Username: secret.Username, Password: secret.Password, Carrier: secret.Carrier}
	if cred.Carrier == "" {
		cred.Carrier = a.prof.Login.Carrier
	}

	var client portal.Portal
	if useRuijie {
		rj := ruijie.New()
		rj.CaptchaDir = filepath.Join(a.dir, "captcha")
		client = rj
	} else {
		client = drcom.NewWithSuffixes(a.prof.Login.CarrierSuffixes)
	}
	res, err := client.Login(ctx, ep, cred)
	if err != nil {
		// 登录网络错误可能携带完整登录网址（query 含明文密码），日志与界面提示前脱敏。
		masked := logx.MaskURL(err.Error())
		a.logger().Warn("手动认证失败", "门户", ep.Host, "err", masked)
		return "", fmt.Errorf("%s", masked)
	}
	if !res.OK {
		if res.Code == 7 && useRuijie {
			// OCR 连续失败：保留会话与验证码图，交由界面弹窗让用户手动输入。
			if rj, ok := client.(*ruijie.Client); ok {
				a.pendingRuijie = rj
				a.pendingCred = cred
				a.logger().Warn("验证码识别连续失败，转人工输入", "门户", ep.Host)
			}
			return "需要手动输入验证码", nil
		}
		a.logger().Warn("手动认证被网关拒绝", "门户", ep.Host, "code", res.Code, "消息", logx.MaskURL(res.Message))
		return "认证被拒: " + logx.MaskURL(res.Message), nil
	}

	a.logger().Info("手动认证成功", "门户", ep.Host, "账号", logx.MaskAccount(cred.Username))
	msg := "认证成功"
	if len(warns) > 0 {
		msg += "（" + strings.Join(warns, "；") + "）"
	}
	return msg, nil
}

// CaptchaChallenge 返回等待人工输入的验证码图（data URL）；无待处理会话时返回空串。
func (a *App) CaptchaChallenge() string {
	if a.pendingRuijie == nil {
		return ""
	}
	raw := a.pendingRuijie.PendingCaptcha()
	if len(raw) == 0 {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
}

// SubmitCaptcha 提交用户手动输入的 4 位验证码，完成后清除待处理会话。
func (a *App) SubmitCaptcha(code string) (string, error) {
	code = strings.TrimSpace(code)
	if len(code) != 4 {
		return "", fmt.Errorf("请输入 4 位验证码")
	}
	if a.pendingRuijie == nil {
		return "", fmt.Errorf("没有待处理的验证码，请重新点击登录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	res, err := a.pendingRuijie.LoginWithCaptcha(ctx, a.pendingCred, code)
	if err != nil {
		return "", fmt.Errorf("%s", logx.MaskURL(err.Error()))
	}
	a.pendingRuijie = nil
	if !res.OK {
		a.logger().Warn("手动验证码认证被拒", "code", res.Code, "消息", logx.MaskURL(res.Message))
		return "认证被拒: " + logx.MaskURL(res.Message), nil
	}
	a.logger().Info("手动验证码认证成功")
	return "认证成功", nil
}

// SaveCred 新增或更新账号（DPAPI 加密），并把它设为所属校区的当前账号。
// campus 为 dongqu/benbu，空值按东区处理。
func (a *App) SaveCred(username, password, carrier, campus string) (string, error) {
	if username == "" || password == "" {
		return "", fmt.Errorf("账号和密码不能为空")
	}
	if campus != creds.CampusDongqu && campus != creds.CampusBenbu {
		campus = creds.CampusDongqu
	}
	if carrier == "" {
		carrier = a.prof.Login.Carrier
	}

	store, loadErr := creds.LoadStore(a.dir)
	if loadErr == nil {
		for _, acc := range store.Accounts {
			if acc.Username == username && acc.Password == password && acc.Carrier == carrier && acc.CampusID() == campus {
				if store.Currents[campus] != username {
					if _, err := creds.SelectAccount(a.dir, username); err != nil {
						return "", err
					}
					return "已切换到该账号（重启守护后生效）", nil
				}
				return "该账号已保存，无需重复添加", nil
			}
		}
	}

	if _, err := creds.SaveAccount(a.dir, creds.Secret{
		Username: username, Password: password, Carrier: carrier, Campus: campus,
	}); err != nil {
		return "", err
	}
	a.logger().Info("保存账号", "账号", logx.MaskAccount(username), "运营商", carrier, "校区", campus)
	return "账号已保存（重启守护后生效）", nil
}

// Accounts 返回全部已保存账号；密码不会返回给前端。
// Current 表示该账号是否为所属校区的当前使用账号。
func (a *App) Accounts() []AccountInfo {
	store, err := creds.LoadStore(a.dir)
	if err != nil {
		return []AccountInfo{}
	}
	out := make([]AccountInfo, 0, len(store.Accounts))
	for _, acc := range store.Accounts {
		out = append(out, AccountInfo{
			Username: acc.Username,
			Carrier:  acc.Carrier,
			Campus:   acc.CampusID(),
			Current:  store.Currents[acc.CampusID()] == acc.Username,
		})
	}
	return out
}

// SelectAccount 切换当前账号；守护若在运行则用新账号重启。
func (a *App) SelectAccount(username string) (string, error) {
	if _, err := creds.SelectAccount(a.dir, username); err != nil {
		return "", err
	}
	if a.Daemon().Running {
		_ = state.RequestStop(a.dir)
		go a.restartDaemon()
		return "已切换账号，守护正在用新账号重启", nil
	}
	return "已切换账号", nil
}

// DeleteAccount 删除指定账号；删除当前账号且守护在运行时重启守护。
func (a *App) DeleteAccount(username string) (string, error) {
	if username == "" {
		return "", fmt.Errorf("未指定账号")
	}
	if _, err := creds.DeleteAccount(a.dir, username); err != nil {
		return "", err
	}
	if a.Daemon().Running {
		_ = state.RequestStop(a.dir)
		go a.restartDaemon()
		return "账号已删除，守护正在重启", nil
	}
	return "账号已删除", nil
}

// Autostart 返回当前开机自启状态。
func (a *App) Autostart() AutostartState {
	v, _ := autostart.Value()
	return AutostartState{Enabled: v != "", Value: v}
}

// SetAutostart 开启或关闭开机自启。
func (a *App) SetAutostart(enabled bool) (string, error) {
	if !enabled {
		if err := autostart.Disable(); err != nil {
			a.logger().Warn("关闭开机自启失败", "err", err)
			return "", err
		}
		a.logger().Info("已关闭开机自启")
		return "已关闭开机自启", nil
	}

	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if err := autostart.Enable(exe, daemonArg); err != nil {
		a.logger().Warn("开启开机自启失败", "err", err)
		return "", err
	}
	a.logger().Info("已开启开机自启", "exe", exe)
	return "已开启开机自启", nil
}

// Logs 返回日志尾部 40 行。
func (a *App) Logs() []string {
	data, err := os.ReadFile(filepath.Join(config.LogDir(), "easynet.log"))
	if err != nil {
		return []string{}
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	return lines
}

// TutorialDone 报告新手引导是否已经播放过（标记文件在用户目录）。
func (a *App) TutorialDone() bool {
	_, err := os.Stat(filepath.Join(a.dir, "tutorial_done"))
	return err == nil
}

// MarkTutorialDone 记录新手引导已播放，之后启动不再自动弹出。
func (a *App) MarkTutorialDone() error {
	return os.WriteFile(filepath.Join(a.dir, "tutorial_done"), []byte("1"), 0o644)
}

// SaveLogAs 弹出系统保存对话框并导出完整日志，返回导出的文件路径。
// 返回空字符串表示用户取消。
func (a *App) SaveLogAs() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("界面尚未就绪，请稍后重试")
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出运行日志",
		DefaultFilename: "easynet-log-" + time.Now().Format("2006-01-02-15-04-05") + ".txt",
		Filters:         []runtime.FileFilter{{DisplayName: "文本文件 (*.txt)", Pattern: "*.txt"}},
	})
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(config.LogDir(), "easynet.log"))
	if err != nil {
		return "", fmt.Errorf("读取日志失败: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("写入文件失败: %w", err)
	}
	return path, nil
}

// explorerPath 返回资源管理器的完整路径，避免 PATH 异常时找不到 explorer.exe。
func explorerPath() string {
	if win := os.Getenv("WINDIR"); win != "" {
		p := filepath.Join(win, "explorer.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "explorer.exe"
}

// RevealPath 用资源管理器打开指定路径并选中它，供导出日志后点击提示跳转到文件位置。
// 传入目录时直接打开该目录。
// 不能给 explorer 设 HideWindow：explorer 会按隐藏窗口启动，点击后看不到任何窗口。
func (a *App) RevealPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("没有可打开的路径")
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("文件不存在，可能已被移动或删除")
	}
	var cmd *exec.Cmd
	if st.IsDir() {
		cmd = exec.Command(explorerPath(), path)
	} else {
		cmd = exec.Command(explorerPath(), "/select,"+path)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("打开文件位置失败: %w", err)
	}
	return "已打开文件位置", nil
}

// OpenLogsDir 用资源管理器打开日志目录。
func (a *App) OpenLogsDir() (string, error) {
	dir := config.LogDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := exec.Command(explorerPath(), dir).Start(); err != nil {
		return "", fmt.Errorf("打开目录失败: %w", err)
	}
	return "已打开日志目录", nil
}

// networkHint 把探针的底层错误翻译成普通用户能理解的提示。
// 原始错误仍由 Detail 字段展示，供排查使用。
func networkHint(err error, ssid string) string {
	msg := err.Error()
	switch {
	case ssid == "":
		return "请先在系统里打开 Wi-Fi 并选择校园网"
	case strings.Contains(msg, "no such host"):
		return "网络未连通：域名解析失败，请检查 Wi-Fi 是否正常"
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "网络无响应，请稍后重试"
	case strings.Contains(msg, "connection refused"):
		return "网络被拦截，请尝试打开学校门户完成认证"
	default:
		return "暂时无法判断网络状态，请稍后点刷新"
	}
}

// Daemon 返回后台守护的运行状态。超过 20 秒没有快照更新视为未运行。
func (a *App) Daemon() DaemonInfo {
	snap, err := state.Read(a.dir)
	if err != nil {
		return DaemonInfo{}
	}
	return DaemonInfo{
		Running:   snap.State != "stopped" && time.Since(snap.UpdatedAt) <= 20*time.Second,
		State:     snap.State,
		Message:   snap.Message,
		Reason:    snap.Reason,
		RetryAt:   snap.RetryAt,
		UpdatedAt: snap.UpdatedAt,
	}
}

// StartDaemon 拉起本程序的守护模式。守护是独立进程，关闭界面后仍在运行。
func (a *App) StartDaemon() (string, error) {
	if a.Daemon().Running {
		return "守护已在运行", nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if err := state.ClearStop(a.dir); err != nil {
		return "", err
	}
	cmd := exec.Command(exe, daemonArg)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动守护失败: %w", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		if a.Daemon().Running {
			a.logger().Info("守护已启动")
			return "守护已启动", nil
		}
	}
	a.logger().Warn("守护启动后未收到状态快照")
	return "已启动，但尚未收到状态快照，请查看运行日志", nil
}

// StopDaemon 写停止标记让守护优雅退出，避免跨进程强杀。
func (a *App) StopDaemon() (string, error) {
	if !a.Daemon().Running {
		return "守护未在运行", nil
	}
	if err := state.RequestStop(a.dir); err != nil {
		return "", err
	}
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		if !a.Daemon().Running {
			a.logger().Info("守护已停止")
			return "守护已停止", nil
		}
	}
	a.logger().Warn("已发送停止请求，守护未在超时前退出")
	return "已发送停止请求，守护将在下一轮检查后退出", nil
}

// daemonOffFile 是「守护开关已关闭」的标记文件；不存在时视为开启，因此默认就是开着。
const daemonOffFile = "daemon_off"

// wifiAutoFile 是「自动连接校园 Wi-Fi」开关的标记文件；不存在即视为关闭，因此默认关闭。
const wifiAutoFile = "wifi_auto"

// WifiAutoEnabled 报告自动连接校园 Wi-Fi 是否开启。默认关闭。
func (a *App) WifiAutoEnabled() bool {
	_, err := os.Stat(filepath.Join(a.dir, wifiAutoFile))
	return err == nil
}

// SetWifiAutoEnabled 持久化开关；开启时立即尝试连接一次，给用户即时反馈。
func (a *App) SetWifiAutoEnabled(enabled bool) (string, error) {
	path := filepath.Join(a.dir, wifiAutoFile)
	if !enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return "已关闭自动连接校园 Wi-Fi", nil
	}
	if err := os.WriteFile(path, []byte("1"), 0o644); err != nil {
		return "", err
	}
	if ni, err := netinfo.Get(); err == nil && ni.SSID != a.prof.Network.SSID {
		if err := netinfo.Connect(a.prof.Network.SSID); err != nil {
			return "已开启；本次连接失败：" + err.Error(), nil
		}
	}
	return "已开启自动连接校园 Wi-Fi", nil
}

// DaemonEnabled 报告守护开关是否开启。默认开启。
func (a *App) DaemonEnabled() bool {
	_, err := os.Stat(filepath.Join(a.dir, daemonOffFile))
	return os.IsNotExist(err)
}

// SetDaemonEnabled 持久化守护开关，并按需启停守护进程。
// 开启状态会一直保留：关掉界面、甚至从托盘退出后，重新打开界面都会自动恢复守护。
func (a *App) SetDaemonEnabled(enabled bool) (string, error) {
	marker := filepath.Join(a.dir, daemonOffFile)
	if enabled {
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if a.Daemon().Running {
			return "守护已在运行", nil
		}
		return a.StartDaemon()
	}
	if err := os.WriteFile(marker, []byte("1"), 0o644); err != nil {
		return "", err
	}
	return a.StopDaemon()
}

// EnsureDaemon 在开关开启且已有账号时拉起守护；不满足条件时静默跳过。
func (a *App) EnsureDaemon() (string, error) {
	if !a.DaemonEnabled() {
		return "", nil
	}
	if a.Daemon().Running {
		return "", nil
	}
	if _, err := creds.Load(a.dir); err != nil {
		return "", nil
	}
	return a.StartDaemon()
}

// restartDaemon 等旧守护退出后，按开关决定是否用新账号重新拉起。
func (a *App) restartDaemon() {
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if !a.Daemon().Running {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	_ = state.ClearStop(a.dir)
	_, _ = a.EnsureDaemon()
}
