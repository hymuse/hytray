# Changelog

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；版本号遵循 SemVer。

## [Unreleased]

- **开源合规整改**：`.memory/` 移出 git 跟踪（`.gitignore` 早已声明「公开仓不入库」，
  但两份 handoff 在规则生效前就被 add 了）· 玻璃菜单调试钩子 `HYMUSE_*` → `HYTRAY_*`
  （内部项目名前缀进了公开库，违反契约 §2.3）· `githooks/` 去掉本机绝对路径
- **CI 补 Linux job 与交叉编译矩阵**：此前只在 `windows-latest` 跑，带 `//go:build linux`
  的测试一个都不执行；新增 `test-linux`（ubuntu）与 `cross-build`（darwin/freebsd/openbsd）
- **新增社区健康文件**：`CONTRIBUTING.md` · `SECURITY.md` · `CODE_OF_CONDUCT.md` ·
  `.github/ISSUE_TEMPLATE/`（bug / feature）· `.github/PULL_REQUEST_TEMPLATE.md`
- **`cmd/tray-demo` 新增自证通道**：`--menu-print`（打印菜单结构，不弹窗不常驻不建日志
  不申请单实例 ⇒ 托盘在跑时也能查）· `--menu-preview [--real] [--pos x,y]`（弹一次做
  观感/点选验收）· `--glass` / `--state-off`（切换渲染形态与状态行）。两条通道排在单实例
  检查之前，这是「托盘正跑着也能核对」的关键
- **补全跨平台 API 面**：`PreviewMenu` / `PreviewMenuAt` 此前只有 Windows 实现，非 Windows
  缺符号 ⇒ 消费方调用会编译失败。现补桩，并新增 `ErrNoPreview`（与 `ErrUnsupported` 分开：
  Linux 支持托盘但菜单由桌面环境渲染，没有预览通道）
- `ErrUnsupported` 文案改为「当前平台未实现系统托盘」（原文案「只支持 Windows」在 Linux
  已支持托盘后不再准确）
- **新增 Linux 托盘实现**：D-Bus `StatusNotifierItem`（`tray_linux.go`）+ DBusMenu
  （`menu_linux.go`）。纯 Go，唯一新依赖 `github.com/godbus/dbus/v5`（无 cgo，
  `CGO_ENABLED=0` 可交叉编译）。Windows 构建不编译任何 Linux 文件
- **新增 ICO → ARGB32 解码**（`icon.go`，平台无关）：SNI 要像素数组而 `Options.Icon`
  是 `.ico`，标准库无 ICO/BMP 解码器 ⇒ 手写 DIB 解析（bottom-up + BGRA→ARGB32 +
  alpha 全 0 时按不透明），PNG 内嵌档走 `image/png`
- **macOS 桩**（`tray_darwin.go`）：为 tag 收窄留位，文件头写明 cgo / 单色 template /
  无法交叉编译三条硬约束
- 平台桩 `tray_unsupported.go` 的 tag 收窄为 `!windows && !linux && !darwin`
- 文档：README 增「平台支持现状」表；契约 §4 更新现状（Linux 两个现实前提：
  GNOME 需 AppIndicator 扩展、`servectl` 启停仍仅 Windows）
- 内部：`pkg/tray` 按职责拆分 —— `ValidateMenu` 移入 `validate.go`、`Throttle` 移入
  `throttle.go`，`tray.go` 只留跨平台 API 与类型（277 → 176 行）。纯文件重组，
  公共 API 与行为零变化
- 内部：`tray_other.go` 改名 `tray_unsupported.go`，文件头写明新增平台实现的
  build tag 收窄规则（tag 仍为 `!windows`，收窄与平台桩必须同批做，否则重复定义）

## [v0.8.0] - 2026-12-09

- **新增 `pkg/servectl`**：托盘配套的运行管理后端，提供端口探活、运行态判定（常驻 / dev /
  停止 / 端口被占）、启停与重启。配置由调用方经 `HYTRAY_*` 环境变量注入，库内无项目默认值；
  不碰 Windows Service / SCM，启停动作仅 Windows 有效
- **契约边界**：`TRAY-CONTRACT.md` §2.3「内核不认业务」限定到 `pkg/tray`，明确 `pkg/servectl`
  为配套运维后端（禁止项未放宽）
- 文档：README 新增「配套的运行管理」节；三篇文档补齐 `状态/定位` 头部字段
- 治理：恢复双钩子守卫（项目体检门 + 身份门同目录）；`.local/` 按 XDG 六类归档

## [v0.7.6] - 2026-11-25

- 修复：按时间窗去重双击，避免 `OnOpen` 触发两次
- 修复：按回调版本收窄左键事件映射，根治双标签

## [v0.7.5] - 2026-11-16

- 修复：补齐 `NOTIFYICONDATA` 尾部字段并在 `NIM_ADD` 写入 V4，恢复标准 tooltip

## [v0.7.4] - 2026-11-16

首个公开发布版本。

- **双菜单样式**：`StyleNative`（系统原生，支持子菜单与快捷键列）与 `StyleGlass`
  （自绘液态玻璃：半透明底板、圆角、状态色点、发光选中标记、明暗跟随），
  运行时 `SetStyle` 热切；玻璃遇子菜单整份降级原生
- **V4 回调语义**（`NIM_SETVERSION`）：键盘可达（`Win+B` → Enter）、通知点击回调、
  事件带坐标；升级失败自动退回 V0 并记日志
- **图标质量**：DPI 感知声明 + 按 `SM_CXSMICON` 多档选尺寸 + `WM_DISPLAYCHANGE`
  换屏后重选档
- **可靠性**：Explorer 重启恢复（`TaskbarCreated`，先删再挂）、Shell 注册退避重试、
  单实例互斥
- **通知**：分级气泡（Info / Warn / Error）、`OnBalloonClick`、落盘式节流
  （24h 内只弹一次）
- **周边**：`ValidateMenu` 菜单结构自检、运行时 `SetIcon` / `SetTooltip`、
  非 Windows 平台返回 `ErrUnsupported`（交叉编译不碰 Win32 符号）
