//go:build linux

package tray

import (
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

// SNI 相关常量（KDE/freedesktop 事实标准，GNOME 需 AppIndicator 扩展）。
const (
	sniIface      = "org.kde.StatusNotifierItem"
	sniObjPath    = dbus.ObjectPath("/StatusNotifierItem")
	sniWatcher    = "org.kde.StatusNotifierWatcher"
	sniWatcherObj = dbus.ObjectPath("/StatusNotifierWatcher")
	notifyIface   = "org.freedesktop.Notifications"
	notifyObj     = dbus.ObjectPath("/org/freedesktop/Notifications")
)

// supported Linux 上支持托盘（前提：有图形会话 + SNI 宿主）。
const supported = true

var (
	mu      sync.Mutex
	bus     *dbus.Conn
	props   *prop.Properties
	item    *sniItem
	doneCh  chan struct{}
	quitOne sync.Once
	// notifyID 上一条通知的 ID：下一条用 replacesID 替换它，屏幕上永远只留最新一条。
	// 否则连点操作会在通知中心堆一串历史通知，看上去像「通知滞后一个操作」。
	notifyID uint32
)

// sniTooltip SNI 的 ToolTip 属性，签名 `(sa(iiay)ss)`：
// 图标名 + 像素组 + 标题 + 副标题。
//
// ★ GNOME 不显示 tooltip（AppIndicator 扩展明写 Not implemented）⇒ 关键信息不能只放这里
// （契约 §4 降级规则第 1 条）。
type sniTooltip struct {
	IconName string
	Pixmaps  []iconPixmap
	Title    string
	SubTitle string
}

// sniItem 承载 org.kde.StatusNotifierItem 的四个方法。
//
// 属性不在这里 —— 它们由 prop.Export 导出，godbus 会自动响应
// org.freedesktop.DBus.Properties.Get/GetAll。
type sniItem struct {
	opts *Options
	menu *menuServer
}

// Activate 左键单击图标。
func (s *sniItem) Activate(x, y int32) *dbus.Error {
	if s.opts != nil && s.opts.OnOpen != nil {
		go s.opts.OnOpen() // 契约 C-3：回调别阻塞 D-Bus 读循环
	}
	return nil
}

// SecondaryActivate 中键单击。SNI 没有「双击」概念，统一按 OnOpen 处理。
func (s *sniItem) SecondaryActivate(x, y int32) *dbus.Error {
	if s.opts != nil && s.opts.OnOpen != nil {
		go s.opts.OnOpen()
	}
	return nil
}

// ContextMenu 右键。
//
// ★ Linux 上**什么都不用做**：宿主会自己按 Menu 属性指向的对象路径去拉 DBusMenu 布局。
// 这一点与 Windows 完全不同（那边是我们自己调 TrackPopupMenu）。
func (s *sniItem) ContextMenu(x, y int32) *dbus.Error { return nil }

// Scroll 滚轮。托盘不使用，空实现。
func (s *sniItem) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// sniIntrospectable /StatusNotifierItem 的内省数据。
//
// 方法与属性都列出来：宿主（KDE 面板 / waybar）靠它决定能不能用这个图标。
func sniIntrospectable(it *sniItem) introspect.Introspectable {
	node := &introspect.Node{
		Name: string(sniObjPath),
		Interfaces: []introspect.Interface{{
			Name:    sniIface,
			Methods: introspect.Methods(it),
			Properties: []introspect.Property{
				{Name: "Category", Type: "s", Access: "read"},
				{Name: "Id", Type: "s", Access: "read"},
				{Name: "Title", Type: "s", Access: "read"},
				{Name: "Status", Type: "s", Access: "readwrite"},
				{Name: "IconName", Type: "s", Access: "read"},
				{Name: "IconPixmap", Type: "a(iiay)", Access: "read"},
				{Name: "Menu", Type: "o", Access: "read"},
				{Name: "ItemIsMenu", Type: "b", Access: "read"},
				{Name: "ToolTip", Type: "(sa(iiay)ss)", Access: "read"},
			},
			Signals: []introspect.Signal{
				{Name: "NewTitle"},
				{Name: "NewIcon"},
				{Name: "NewAttentionIcon"},
				{Name: "NewOverlayIcon"},
				{Name: "NewToolTip"},
				{Name: "NewStatus", Args: []introspect.Arg{{Type: "s", Direction: "out"}}},
			},
		}},
	}
	return introspect.NewIntrospectable(node)
}

// run 连接 session bus、注册 SNI 并阻塞到 Quit。
//
// 与 Windows 版的差异（契约 §4）：
//   - 图标由宿主渲染，没有消息泵；阻塞靠 doneCh
//   - 菜单由宿主渲染，我们只提供 DBusMenu 数据
//   - 没有自绘玻璃菜单，Style 参数被忽略
func run(opts Options) error {
	conn, err := dbus.SessionBus()
	if err != nil {
		// 没有图形会话（纯 SSH / 容器）⇒ 让调用方明确知道，好降级到无头模式
		return fmt.Errorf("tray: 连不上 D-Bus session bus（无图形会话？）：%w", err)
	}

	serviceName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(serviceName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return fmt.Errorf("tray: 申请 D-Bus 名 %s 失败：%w", serviceName, err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("tray: D-Bus 名 %s 已被占用（是否已有一份在跑？）", serviceName)
	}

	ms := &menuServer{opts: &opts}
	it := &sniItem{opts: &opts, menu: ms}

	pixmaps, iconErr := decodeIcon(opts.Icon)
	if iconErr != nil {
		Logf("tray: 图标解码失败（%v）—— 用空图标继续，宿主可能显示占位", iconErr)
		pixmaps = nil
	}

	title := opts.Tooltip
	if title == "" {
		title = "hymuse"
	}

	mu.Lock()
	bus = conn
	item = it
	doneCh = make(chan struct{})
	mu.Unlock()

	if err := conn.Export(it, sniObjPath, sniIface); err != nil {
		return fmt.Errorf("tray: 导出 SNI 对象失败：%w", err)
	}
	if err := conn.Export(ms, dbusMenuPath, dbusMenuIface); err != nil {
		return fmt.Errorf("tray: 导出 DBusMenu 对象失败：%w", err)
	}

	// 内省数据：缺了它，busctl / d-feet 报「不实现 Introspectable」，
	// 部分宿主在发现阶段就放弃这个图标/菜单（2026-12-10 远程 Ubuntu 实测）。
	if err := conn.Export(sniIntrospectable(it), sniObjPath,
		"org.freedesktop.DBus.Introspectable"); err != nil {
		return fmt.Errorf("tray: 导出 SNI 内省数据失败：%w", err)
	}
	if err := conn.Export(menuIntrospectable(ms), dbusMenuPath,
		"org.freedesktop.DBus.Introspectable"); err != nil {
		return fmt.Errorf("tray: 导出菜单内省数据失败：%w", err)
	}
	// 菜单对象的属性（Version / TextDirection / Status / IconThemePath）
	if _, err := prop.Export(conn, dbusMenuPath, menuProperties()); err != nil {
		return fmt.Errorf("tray: 导出菜单属性失败：%w", err)
	}

	p, err := prop.Export(conn, sniObjPath, map[string]map[string]*prop.Prop{
		sniIface: {
			"Category":   {Value: "ApplicationStatus"},
			"Id":         {Value: serviceName},
			"Title":      {Value: title},
			"Status":     {Value: "Active", Writable: true},
			"IconName":   {Value: ""},
			"IconPixmap": {Value: pixmaps},
			"Menu":       {Value: dbusMenuPath},
			"ItemIsMenu": {Value: false},
			"ToolTip": {Value: sniTooltip{
				Pixmaps: pixmaps,
				Title:   title,
			}},
		},
	})
	if err != nil {
		return fmt.Errorf("tray: 导出 SNI 属性失败：%w", err)
	}
	mu.Lock()
	props = p
	mu.Unlock()

	// 注册到 watcher：宿主（KDE 面板 / GNOME 扩展 / waybar）据此发现图标。
	// ★ 失败不算致命：GNOME 默认没装 AppIndicator 扩展，此时图标不会出现，
	// 但被管理的服务照常跑 —— 托盘的定位是「看得见」，不是服务的关键路径。
	if err := conn.Object(sniWatcher, sniWatcherObj).
		Call(sniWatcher+".RegisterStatusNotifierItem", 0, serviceName).Err; err != nil {
		Logf("tray: 注册到 StatusNotifierWatcher 失败（%v）—— 桌面可能没有 SNI 宿主，"+
			"GNOME 需装 AppIndicator 扩展；托盘图标不会显示，服务不受影响", err)
	}

	if opts.OnReady != nil {
		go opts.OnReady()
	}
	Logf("tray: Linux SNI 已就绪（service=%s, menu=%s）", serviceName, dbusMenuPath)

	<-doneCh

	_, _ = conn.ReleaseName(serviceName)
	_ = conn.Close()
	return nil
}

// quit 请求 run 退出（可从任意 goroutine 调用，幂等）。
func quit() {
	quitOne.Do(func() {
		mu.Lock()
		ch := doneCh
		mu.Unlock()
		if ch != nil {
			close(ch)
		}
	})
}

// SetTooltip 更新悬停提示（SNI 的 ToolTip 属性 + NewToolTip 信号）。
func SetTooltip(s string) {
	mu.Lock()
	p, conn := props, bus
	mu.Unlock()
	if p == nil || conn == nil {
		return
	}
	p.SetMust(sniIface, "Title", s)
	p.SetMust(sniIface, "ToolTip", sniTooltip{Title: s})
	_ = conn.Emit(sniObjPath, sniIface+".NewTitle")
	_ = conn.Emit(sniObjPath, sniIface+".NewToolTip")
}

// SetIcon 换图标（重新解码 .ico 并广播 NewIcon）。
func SetIcon(ico []byte) error {
	pixmaps, err := decodeIcon(ico)
	if err != nil {
		return err
	}
	mu.Lock()
	p, conn := props, bus
	mu.Unlock()
	if p == nil || conn == nil {
		return errors.New("tray: 尚未 Run")
	}
	// ★ 用 SetMust 而非 Set：SNI 的 IconPixmap 对客户端是只读属性（规范），
	// 库内部更新应绕过 Writable 校验——Set() 会因只读返回 ErrReadOnly
	// （2026-12-10 真机实测「换一次图标」失败根因）。SetTooltip 同此路径。
	p.SetMust(sniIface, "IconPixmap", pixmaps)
	p.SetMust(sniIface, "ToolTip", sniTooltip{Pixmaps: pixmaps, Title: "hymuse"})
	return conn.Emit(sniObjPath, sniIface+".NewIcon")
}

// Balloon 弹一条系统通知（org.freedesktop.Notifications）。
func Balloon(title, msg string) { ShowBalloon(title, msg, BalloonInfo) }

// ShowBalloon 带级别的通知。
//
// 级别映射：freedesktop 通知规范只有 urgency 0/1/2，没有图标语义，
// 这里按 BalloonKind 映射到 urgency（0=low, 1=normal, 2=critical）。
func ShowBalloon(title, msg string, kind BalloonKind) {
	mu.Lock()
	conn := bus
	mu.Unlock()
	if conn == nil {
		return
	}
	urgency := byte(1)
	switch kind {
	case BalloonWarn:
		urgency = 1
	case BalloonError:
		urgency = 2
	case BalloonNone:
		urgency = 0
	}
	hints := map[string]dbus.Variant{"urgency": dbus.MakeVariant(urgency)}
	// Notify(appName, replacesID, appIcon, summary, body, actions, hints, expireTimeout)
	// ★ replacesID 用上一条通知的 ID 替换它，屏幕上永远只留最新一条。
	// 连点操作时若每次都 replacesID=0，通知中心会堆一串历史通知，
	// 用户看到的是积压队列 ⇒ 感觉「通知是上个操作的」（2026-12-10 实测）。
	mu.Lock()
	replaceID := notifyID
	mu.Unlock()
	call := conn.Object(notifyIface, notifyObj).Call(notifyIface+".Notify", 0,
		"hymuse", replaceID, "", title, msg, []string{}, hints, int32(5000))
	if call.Err != nil {
		Logf("tray: 发通知失败：%v", call.Err)
		return
	}
	// 记下新 ID，供下一条替换。Notify 返回值是 uint32。
	if len(call.Body) > 0 {
		if id, ok := call.Body[0].(uint32); ok {
			mu.Lock()
			notifyID = id
			mu.Unlock()
		}
	}
}

// SingleInstance 用 D-Bus 名做单实例锁（与 Windows 的互斥体等价）。
//
// 返回 (true, 释放函数) 表示拿到了锁；false 表示已有一份在跑。
//
// ★ name 的跨平台语义差异由本函数吸收：调用方通常传 Windows 互斥体名
// （如 `Local\hytray-demo`），反斜杠不是合法 D-Bus 名字符 —— 直接拿去
// RequestName 会必然失败，表现为「永远说已有一份在跑」。
// 这里统一净化并加 `org.hymuse.hytray.single.` 前缀，调用方不用分平台传不同名字。
func SingleInstance(name string) (bool, func()) {
	conn, err := dbus.SessionBus()
	if err != nil {
		// 无 session bus：无法判定，放行（比假装「已有一份」更诚实）
		return true, func() {}
	}
	busName := busNameFor(name)
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		return false, func() {}
	}
	return true, func() { _, _ = conn.ReleaseName(busName) }
}

// busNameFor 把任意字符串转成合法且**无损**的 D-Bus well-known name。
//
// 规则（D-Bus 规范）：元素由 `[A-Za-z0-9_-]` 组成、至少两个元素（含 `.`）、
// 每个元素不以数字开头。Windows 互斥体名里的 `\`、空格、中文都会让名字非法。
//
// ★ 为什么末尾要挂哈希：字符替换是有损的 —— `Local\a`、`Local/a`、`Local_a`、
// `Local a` 会全部塌缩成 `Local_a`，两个不同的应用就会互相踢掉单实例锁。
// 用原文的 64 位 FNV（base36）做后缀，既保证区分又不超 255 字节上限。
func busNameFor(raw string) string {
	const prefix = "org.hymuse.hytray.single."
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := b.String()
	if s == "" {
		s = "app"
	}
	// 元素不能以数字开头
	if s[0] >= '0' && s[0] <= '9' {
		s = "n" + s
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(raw))
	// 哈希段单独成一个元素，必须字母开头
	return prefix + s + ".h" + strconv.FormatUint(h.Sum64(), 36)
}

// SetStyle Linux 只有宿主原生菜单，Style 被忽略（契约 §4：不试图复刻自绘观感）。
func SetStyle(Style) {}

// PreviewMenu Linux 无预览能力：菜单由桌面环境渲染，我们只能提供数据，
// 没有「弹一次就走」的通道。核对菜单结构请用 ValidateMenu + 打印 items。
func PreviewMenu([]MenuItem, func(int)) error { return ErrNoPreview }

// PreviewMenuAt Linux 无预览能力。
func PreviewMenuAt([]MenuItem, int, int, func(int)) error { return ErrNoPreview }

// 编译期兜底：避免 time 包在裁剪后未使用（Balloon 超时参数用的是字面量）。
var _ = time.Second
