# hytray

**系统托盘 Go 库（Windows / Linux）：让没有窗口的常驻进程「看得见、点得到、停得掉」。**

`pkg/tray` 是 GUI 内核，零业务依赖（标准库 + `golang.org/x/sys/windows`），图标由调用方注入。
两套菜单样式——系统原生与自绘玻璃——运行时可切换。托盘要显示运行状态、点「重启」真要重启
进程时，配合同 module 的 `pkg/servectl`。

```bash
go get github.com/hymuse/hytray
```

## 快速开始

```go
import tray "github.com/hymuse/hytray/pkg/tray"

//go:embed tray.ico
var icon []byte

func main() {
    err := tray.Run(tray.Options{
        Icon:    icon,
        Tooltip: "我的服务 · 右键出菜单",
        Style:   tray.StyleNative, // 或 StyleGlass（自绘玻璃，仅 Windows）
        Menu: func() []tray.MenuItem {
            return []tray.MenuItem{
                {ID: 1, Label: "打开管理台"},
                {ID: 2, Label: "运行中", Disabled: true, Dot: tray.DotRun},
                {Separator: true},
                {ID: 3, Label: "退出"},
            }
        },
        OnMenu: func(id int) { /* 处理点击 */ },
    })
    if err != nil { /* ... */ }
}
```

`go run ./cmd/tray-demo` 跑最小示例。托盘是隐身进程，CI / 远程会话里点不到 ——
`--menu-print` 可打印菜单结构做核对，见 [USAGE 的自证通道](docs/USAGE.md#自证通道菜单不用点也能核对)。

## 平台支持

| 平台 | 机制 | 状态 | 备注 |
|---|---|---|---|
| Windows | `Shell_NotifyIcon` | ✅ 完整 | 含自绘玻璃菜单 |
| Linux | D-Bus SNI | ✅ 已实现 | GNOME 需装 AppIndicator 扩展，否则图标不显示 |
| macOS | `NSStatusItem` | ⏳ 仅桩 | 需 cgo，无法从 Windows 交叉编译 |
| 其它 | — | ⏳ 仅桩 | `Run` 返回 `ErrUnsupported` |

## 两套菜单样式

| | `StyleNative`（默认） | `StyleGlass` |
|---|---|---|
| 绘制 | `TrackPopupMenuEx`，系统画 | 自绘半透明玻璃窗 |
| 观感 | 跟随系统主题 | 毛玻璃、圆角、状态色点与发光选中标记 |
| 子菜单 | 支持 | 不支持（遇到 `Children` 整份降级原生） |
| 快捷键列 | 支持 | 忽略 |
| 无障碍 | 系统原生支持 | 自绘无 UIA——**投政企/等保场景请用原生** |
| 平台 | Windows | 仅 Windows；不可用时自动降级原生 |

零值 `Style` = 原生，`SetStyle` 可运行时热切，`Dot` 只在玻璃样式下生效。

## 能力

- **图标**：按 `SM_CXSMICON` 多档选尺寸，换屏 / 改缩放后重选；Explorer 重启后自动重挂
- **可靠性**：Shell 注册退避重试、单实例互斥、`ValidateMenu` 菜单树自检
- **交互**：V4 回调语义（键盘可达 / 中键 / 悬停）、系统明暗跟随
- **通知**：分级气泡、点击回调、落盘式节流
- **Linux**：D-Bus SNI，纯 Go（`godbus/dbus/v5`，无 cgo），图标自动从 `.ico` 解成 ARGB32
- **跨平台**：build tag 隔离，`CGO_ENABLED=0` 可交叉编译，不碰别家平台 API

## 配套的运行管理（`pkg/servectl`）

托盘菜单要显示「运行中 / 已停止」、点「重启」要真的重启被管理的进程。`pkg/servectl`
提供端口探活、运行态判定（常驻 / dev / 停止 / 端口被占）、启停与重启。
**配置由调用方通过 `HYTRAY_*` 环境变量注入，库内无项目默认值。**

```go
servectl.Configure(servectl.Config{
    Port:         os.Getenv("HYTRAY_ADDR"), // ":18301"
    TaskResident: os.Getenv("HYTRAY_TASK_RESIDENT"),
    ImageServer:  os.Getenv("HYTRAY_IMAGE_SERVER"),
})
// 菜单回调里：servectl.Mode() 读状态，servectl.Restart() 执行重启
```

`service` 指业务语境的「常驻服务」，不是 Windows Service —— 用计划任务 / systemd user unit
与普通进程，不碰 SCM 也不碰 systemd 系统级 unit。Windows（`schtasks` + `taskkill`）与
Linux（`systemctl --user` + procfs 信号）都完整实现，其余平台为桩、返回「尚未实现」。
`Config.TaskResident` 在 Linux 上填 user unit 名（`.service` 可省）。

## 设计取舍

- **不引第三方托盘库**：`getlantern/systray` 为一颗图标带进 8 个间接依赖；`fyne.io/systray`
  要 cgo，破坏单二进制与交叉编译。直接调 Win32 / D-Bus 更轻、更可控。
- **内核不认业务**：端口、服务名、任务名、URL 都不进 `pkg/tray`；图标以 `[]byte` 传入，
  库不 embed 资源。
- **跨平台靠 build tag，不靠抽象层**：两套实现互不引用（实测零 import），共用只有 API 类型、
  菜单校验、通知节流、图标解码。新增平台 = 新建 `tray_<goos>.go` + 收窄桩文件 tag。

## 文档

| 文档 | 内容 |
|---|---|
| [`docs/TRAY-CONTRACT.md`](docs/TRAY-CONTRACT.md) | 行为语义（**唯一真源**） |
| [`docs/USAGE.md`](docs/USAGE.md) | 接入步骤、Linux systemd 接法、自证通道 |
| [`docs/API-COVERAGE.md`](docs/API-COVERAGE.md) | Win32 能力对照表与「为什么没有 X」 |

## 要求

- Go 1.27.3+
- Windows（完整）或 Linux（SNI，需图形会话 + 桌面 SNI 宿主）
- 其它平台编译通过但 `Run` 返回 `ErrUnsupported`

## License

MIT
