//go:build !windows && !linux && !darwin

// 其余平台桩（freebsd / openbsd / netbsd / solaris / js / wasip1…）。
//
// 平台覆盖现状：Windows 完整实现（含自绘玻璃菜单）· Linux SNI 实现（D-Bus，纯 Go）
// · macOS 仅桩（待 P2，需 cgo）· 本文件兜其余。
//
// ★ 新增平台时：新建 tray_<goos>.go 提供 run / quit / supported 等全套符号，
// 并把本文件 tag 再收窄一位（否则与该平台文件重复定义，Go 报 redeclared）。
//
// 桩的意义：让 `GOOS=freebsd go vet ./...` 这类交叉检查通过，
// 调用方不必为平台写 build tag。

package tray

// Supported 本平台不支持托盘。
const supported = false

func run(Options) error { return ErrUnsupported }

func quit() {}

// SetTooltip 非 Windows 空实现。
func SetTooltip(string) {}

// SetIcon 非 Windows 返回 ErrUnsupported。
func SetIcon([]byte) error { return ErrUnsupported }

// Balloon 非 Windows 空实现。
func Balloon(string, string) {}

// ShowBalloon 非 Windows 空实现。
func ShowBalloon(string, string, BalloonKind) {}

// SingleInstance 非 Windows 返回 (true, noop)：放行，让调用方走到 Run 那里拿到
// ErrUnsupported —— 比在这里假装「已经有一份在跑」更诚实。
func SingleInstance(string) (bool, func()) { return true, func() {} }

// SetStyle 非 Windows 空实现。
func SetStyle(Style) {}

// PreviewMenu 非 Windows 无预览能力（自绘菜单是 Windows 独有引擎）。
//
// 想在非 Windows 上核对菜单结构：ValidateMenu 自检 + 把 items 打印出来。
// Linux 的菜单由桌面环境渲染，没有「弹一次就走」的通道。
func PreviewMenu([]MenuItem, func(int)) error { return ErrNoPreview }

// PreviewMenuAt 非 Windows 无预览能力。
func PreviewMenuAt([]MenuItem, int, int, func(int)) error { return ErrNoPreview }
