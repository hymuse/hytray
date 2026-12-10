//go:build darwin

// macOS 平台桩：尚未实现 NSStatusItem。
//
// ★ 为什么先留桩而不是直接不支持：tray_unsupported.go 的 tag 已收窄为
// `!windows && !linux && !darwin`，darwin 必须自己提供 run / quit / supported，
// 否则 `GOOS=darwin go build` 在链接期报 undefined。
//
// 实现时的硬约束（P2 开工前必读）：
//  1. **必须 cgo** —— AppKit 是 Objective-C，没有纯 Go 路径；这意味着无法从
//     Windows 交叉编译，需要 macOS 机器或 CI runner。
//  2. 图标是 22pt **单色 template**，系统自动反色适配深色菜单栏 ⇒ 彩色图标会被压成
//     剪影（契约 §4）。DotKind 状态色点在此平台不可用，状态必须靠文字。
//  3. 菜单由系统渲染 NSMenu，自绘玻璃菜单不可能复刻。

package tray

// Supported 本平台暂不支持托盘。
const supported = false

func run(Options) error { return ErrUnsupported }

func quit() {}

// SetTooltip 空实现。
func SetTooltip(string) {}

// SetIcon 返回 ErrUnsupported。
func SetIcon([]byte) error { return ErrUnsupported }

// Balloon 空实现。
func Balloon(string, string) {}

// ShowBalloon 空实现。
func ShowBalloon(string, string, BalloonKind) {}

// SingleInstance 放行，让调用方走到 Run 拿到 ErrUnsupported。
func SingleInstance(string) (bool, func()) { return true, func() {} }

// SetStyle 空实现。
func SetStyle(Style) {}

// PreviewMenu macOS 无预览能力（与 Windows 自绘引擎无关）。
func PreviewMenu([]MenuItem, func(int)) error { return ErrNoPreview }

// PreviewMenuAt macOS 无预览能力。
func PreviewMenuAt([]MenuItem, int, int, func(int)) error { return ErrNoPreview }
