# hytray

**系统托盘 Go 库（Windows / Linux）：让没有窗口的常驻进程「看得见、点得到、停得掉」。**

零业务依赖——只用标准库 + `golang.org/x/sys`，无 cgo，`CGO_ENABLED=0` 可交叉编译。
两套菜单样式（系统原生 / 自绘玻璃）运行时可切。配套 `pkg/servectl` 提供端口探活与进程启停。

```bash
go get github.com/hymuse/hytray
```

## 快速开始

```go
//go:embed tray.ico
var icon []byte

func main() {
    err := tray.Run(tray.Options{
        Icon:    icon,
        Tooltip: "我的服务 · 右键出菜单",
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
    if err != nil {
        log.Fatal(err)
    }
}
```

`go run ./cmd/tray-demo` 跑完整示例。

## 平台支持

| 平台 | 机制 | 状态 |
|---|---|---|
| Windows | `Shell_NotifyIcon` | ✅ 完整（含自绘玻璃菜单） |
| Linux | D-Bus SNI | ✅ 已实现（GNOME 需 AppIndicator 扩展） |
| macOS | `NSStatusItem` | ⏳ 仅桩，需 cgo |
| 其它 | — | ⏳ 仅桩，返回 `ErrUnsupported` |

## 两套菜单样式

**`StyleNative`（默认）** 走系统 `TrackPopupMenuEx`：跟随系统主题，支持子菜单与快捷键列，原生无障碍。

**`StyleGlass`** 是自绘半透明玻璃窗，带状态色点与发光选中，**仅 Windows**；不支持子菜单
（遇到就整份降级原生），自绘无 UIA —— **投政企 / 等保场景请用原生**。

## 文档

| 文档 | 内容 |
|---|---|
| [`docs/TRAY-CONTRACT.md`](docs/TRAY-CONTRACT.md) | 行为语义（**唯一真源**） |
| [`docs/USAGE.md`](docs/USAGE.md) | 接入步骤、Linux systemd 接法、菜单自证通道、`pkg/servectl` 用法 |
| [`docs/API-COVERAGE.md`](docs/API-COVERAGE.md) | Win32 能力对照表与「为什么没有 X」 |

## 要求

Go 1.27.3+ · Windows（完整）或 Linux（SNI，需图形会话 + 桌面 SNI 宿主）

## License

MIT
