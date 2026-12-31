# easynet

[![release](https://img.shields.io/github/v/release/love486love/easynet?label=release&cacheSeconds=600)](https://github.com/love486love/easynet/releases)
[![ci](https://github.com/love486love/easynet/actions/workflows/ci.yml/badge.svg)](https://github.com/love486love/easynet/actions/workflows/ci.yml)
[![license](https://img.shields.io/badge/license-MITNC--1.0-blue.svg)](LICENSE)

**江西农业大学（江农 / JXAU）校园网自动认证客户端**：面向 `JXAU-Stu`（东区）与 `JXAU`（本部）校园 Wi-Fi，Windows 10 / 11 x64。

连上校园 Wi-Fi 后自动完成 ePortal 网页认证（东区 Dr.COM、本部锐捷自动识别），断线自动重连；关闭窗口后仍在后台工作，无需再打开浏览器输入账号密码。

<p align="center"><img src="docs/images/overview.png" alt="easynet 概览页" width="760"></p>

> 当前版本 **v0.6.9.2**。真机实测：会话过期后 **4.1 秒**恢复在线。

## 特性

- **自动认证**：连上 `JXAU-Stu` / `JXAU` 后自动登录，掉线后几秒内重连
- **自动连接 Wi-Fi**：开启后若没连着校园网，守护会自动连回 `JXAU-Stu`（默认关闭）
- **单文件**：界面与后台守护是同一个 `easynet.exe`（守护以 `--daemon` 参数运行）
- **守护默认开启**：开关状态持久保存，关掉界面、从托盘退出、重新打开都保持
- **多账号**：可保存多个学号并随时切换，切换后守护自动用新账号重启
- **凭据安全**：Windows DPAPI 加密，仅本机本账户可解密
- **防劫持**：首次记录网关 MAC（TOFU），网关变化时拒绝自动登录
- **原生界面**：无边框自绘标题栏，深色 / 浅色双主题，内置新手引导
- **无需管理员**：开机自启写入 `HKCU\Run`

## 下载

两个包功能完全一样，区别只在安装方式：

| 包 | 适合谁 | 怎么卸载 |
|---|---|---|
| `easynet-windows-x64.zip`（绿色版） | 不想安装、想放任意目录或 U 盘 | 运行目录里的 `uninstall.bat` |
| `easynet-setup-*.exe`（安装版） | 想从「设置 → 应用」正常卸载 | 应用列表卸载，或运行 `unins000.exe` |

数据保存在 `%LOCALAPPDATA%\easynet`，运行日志写在程序目录的 `log` 文件夹。

## 快速开始

1. 解压 / 安装后双击 `easynet.exe`
2. 「账号」页填写学号、密码、运营商线路并保存
3. 守护默认开启，关掉窗口也会在后台重连；需要开机自启或没连校园网时自动连回，打开左下角对应开关

## 系统要求

- Windows 10 / 11 x64
- Microsoft Edge WebView2（Win11 自带；Win10 通常随 Edge 安装）。缺失时程序会提示安装
- 江西农业大学 `JXAU-Stu` 校园网

### 升级

打开软件 → 「关于」页 → 点「检查更新」，下载完成并校验通过后会自动替换、重启。配置与凭据保存在 `%LOCALAPPDATA%\easynet`，升级不会丢失。

也可以手动用新版本覆盖程序目录里的 `easynet.exe`；开过「开机自启」的话，手动覆盖后建议关一次再打开，让自启命令指向新 exe。

### 自定义配置

内置配置对应江西农业大学 `JXAU-Stu`。换校区或学校调整门户网段后，可把 `profile.json` 放到 `%LOCALAPPDATA%\easynet\` 覆盖门户地址、SSID 与探针地址，字段见 `internal/config/config.go` 的 `Profile` 结构。文件缺失或格式不合法时自动回退内置默认值，不影响正常使用。

### 卸载

- **绿色版**：运行目录里的 `uninstall.bat`（自动关自启、停守护、删数据），然后删除目录
- **安装版**：在「设置 → 应用 → 已安装的应用」里卸载，或运行安装目录的 `unins000.exe`

手动步骤：托盘「退出」→ 关闭「开机自启」→ 删除程序目录 → 删除 `%LOCALAPPDATA%\easynet`

## 路线图

- [x] Windows 客户端（v0.x）
- [x] **v0.1**：首个可用版本——协议层与探针判定、守护循环、单实例与开机自启、网关 MAC 信任（TOFU）、Wails 原生窗口与深浅主题、托盘控制、安装包与发布流程
- [x] **v0.2**：更名 easynet 并换成单文件发行（界面与守护同一个 exe，去掉命令行程序）；守护改为像开机自启一样的持久开关，保存账号后自动拉起；WebView2 缺失时引导安装
- [x] **v0.3**：新增「自动连接校园 Wi-Fi」开关（默认关闭，可自动建配置连回 `JXAU-Stu`）；修复更名后界面闪退、守护误报「已在运行」、关闭守护连带关闭界面
- [x] **v0.4**：自动更新全流程（版本徽章、更新说明预览、一键更新、分块并发下载、失败重试、SHA256 校验）；设置页与亮/暗/跟随系统主题；时段状态与恢复倒计时；实时网速；SSID 三次判离线与门户可达预检；登录输出统一脱敏
- [x] **v0.5**：跨校区多门户——东区 Dr.COM 与本部锐捷 ePortal 自动识别，校区滑条一键切换，账号按校区分列；概览信息卡视觉精修；自动更新防拦截（预检安全软件、生成一键修复脚本）
- [x] **v0.6.0**：界面重构——日志页改为可筛选的事件流，账号页改为卡片式管理（运营商头像 / 选中强调 / 折叠说明），新增毛玻璃外观、鼠标光晕与自定义光标；前端迁移到 Vite + TypeScript
- [x] **v0.6.1**：本部验证码模板补齐 1 与 7，0–9 全覆盖；自动识别连续失败时弹窗人工输入；登录成功后自动扩充本地模板库
- [x] **v0.6.2**：修复守护读取错误配置文件、切到本部后仍按东区回连的问题；守护每轮重读校区偏好，切换后立即生效；守护启动日志改为显示偏好校区与回连目标
- [x] **v0.6.3**：修复校区切换时串用门户的问题，补齐锐捷跳转参数抓取
- [x] **v0.6.4**：Release 更新说明支持 Markdown 格式化，关于页新增 Star 入口
- [x] **v0.6.5**：启动时自动清理更新留下的 `.easynet.exe.old`，文件被占用时延迟重试
- [x] **v0.6.6**：校区设定不再被实际连接覆盖；非设定校区不代登录；限时断网静默 30 分钟、密码错误/锁定停止重试、并发登录延长退避；设置页新增「更新时直连」
- [x] **v0.6.6.1**：更新改为退出后替换（下载校验后写 `.new`，退出再由脚本换入，失败保留旧版）；启动时自动恢复 `.old` / `.old.probe` 残留，修复安全软件拦截改名导致主程序丢失的问题
- [x] **v0.6.7**：日志运行期轮转并跟随当前文件（界面与守护同写一份日志不再丢记录）；守护异常退出后自动拉起；探针正文带门户特征时判离线；接通 `policy.retry_on_authfail`；发布流程新增依赖安全检查
- [x] **v0.6.8**：导出日志后可点击提示条打开导出文件位置；重写绿色版更新替换流程，不再先改名主程序，替换失败时旧版本保持原位不被删除
- [x] **v0.6.9**：日志页支持打开日志文件与目录阅览，可直接把日志文件或目录拖进窗口打开
- [x] **v0.6.9.1**：导出日志改为底部弹窗提示，点击弹窗即可打开导出文件所在位置；修复点击后打不开文件夹的问题
- [x] **v0.6.9.2**：分块下载增加最低吞吐预算，被限速的连接到期取消并重试换连接，不再卡在进度条直到 10 分钟超时
- [ ] **Android 客户端**：计划在 v1.0 之前推出

Android 版会复用同一套 ePortal 认证与判定逻辑，目前尚未开始实现。

## 常见问题

**关闭界面后还会自动重连吗？**
会。守护是独立的 `easynet.exe --daemon` 进程，托盘图标可查看状态、打开界面或退出。

**「自动连接 Wi-Fi」会把我手动连的网络切走吗？**
开关打开时，只要当前不是 `JXAU-Stu`，守护就会尝试连回校园网；如果想临时用别的网络，把开关关掉即可。软件不会开启或关闭无线网卡本身。

**界面显示「后台守护未运行」？**
确认「守护」开关是打开的，再看守护条上的失败原因；也可以在「运行日志」页导出日志。

**密码存在哪里？安全吗？**
`%LOCALAPPDATA%\easynet\accounts.bin`，用 Windows DPAPI 以当前用户身份加密；换账户或换电脑都无法解密。

**杀毒软件报毒 / SmartScreen 提示未知发布者？**
程序没有代码签名，Go 编译的 exe 常被误判。可核对 Release 附带的 SHA256，或自行从源码构建；确认后加入白名单。

**手机和电脑能同时用同一学号吗？**
可以。2026-11-07 实测门户无单终端限制。

**支持其他学校吗？**
不支持。门户地址、协议参数与 SSID 均为江西农业大学专用。

## 从源码构建

需要 Go 1.22、[Wails v2.10.2](https://wails.io) 与 Node 20+（前端用 Vite + TypeScript 构建）：

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2
cd cmd/easynet
wails build -platform windows/amd64 -webview2 browser -ldflags "-s -w"
```

产物在 `cmd/easynet/build/bin/easynet.exe`。`wails build` 会自动安装前端依赖并执行 `vite build`；只改 Go 代码时也可直接 `go build`，此时使用仓库中已提交的 `frontend/dist` 产物。

前端源码在 `cmd/easynet/frontend/src/`（`main.ts` + `style.css`），改动后执行 `npm run build` 重新生成 `frontend/dist`。

## 项目结构

```
cmd/easynet/          界面 + 守护（--daemon）
internal/
  portal/drcom/       Dr.COM ePortal 协议实现
  probe/              探针与在线判定
  daemon/ guard/      守护状态机与四项校验
  creds/              DPAPI 凭据存储
  trust/              网关 MAC 信任（TOFU）
  config/ state/      配置与状态快照
packaging/            Inno Setup 脚本与绿色版卸载脚本
docs/                 发布说明与界面截图
```

## 文档

- [发布说明](docs/RELEASE_NOTES.md)

## 校验与安全

- 绿色版与安装版的自动更新都会核对 SHA256，校验不通过不会替换文件或启动安装
- SHA256 只能证明下载完整，不能证明发布者身份。本项目没有代码签名，若要求来源可信，请按上一节从源码自行构建
- 首次运行被 SmartScreen 提示「未知发布者」属正常现象

## 隐私

- 所有数据保存在本机 `%LOCALAPPDATA%\easynet`，日志写在程序目录的 `log`
- 不采集、不上报任何信息，无遥测
- 只访问学校门户与探针地址（学校主页、百度）

## 免责声明

本项目为非官方工具，与江西农业大学及广州热点软件科技股份有限公司（Dr.COM）无任何关联。

- 仅用于使用者本人在校园网内的授权账号
- 不提供多设备共享、绕过计费或破解功能
- 校园网凭据在网关侧以明文 HTTP 传输，这是学校网关的设计限制，非本工具可改变
- 学校调整认证策略（验证码、无感知认证、MAC 白名单等）可能导致本工具失效

## 许可证

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)：与 MIT 相同的自由使用、修改、分发与商用权利，唯独 Anthropic, PBC 及其关联方、员工，以及为其利益运行的 Claude、Claude Code、ClaudeBot 等系统被排除在授权之外，不得用本作品进行训练、微调、蒸馏或评测。

该协议属于 source-available，而非 OSI 定义的开源协议。协议由 [the-shop/mitnc](https://github.com/the-shop/mitnc) 发布，本项目仅修改了版权人。

v0.6.6.1 及更早版本按 MIT 发布，已发出的授权不受本次变更影响。
