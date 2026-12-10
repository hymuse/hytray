//go:build linux

package tray

import (
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

// dbusMenuPath 菜单对象路径（SNI 的 Menu 属性指向它）。
const dbusMenuPath = dbus.ObjectPath("/MenuBar")

// dbusMenuIface com.canonical.dbusmenu 接口名。
const dbusMenuIface = "com.canonical.dbusmenu"

// menuProperties /MenuBar 上的属性（DBusMenu 规范要求 Version 可读）。
func menuProperties() map[string]map[string]*prop.Prop {
	return map[string]map[string]*prop.Prop{
		dbusMenuIface: {
			"Version":       {Value: uint32(3)},
			"TextDirection": {Value: "ltr"},
			"Status":        {Value: "normal"},
			"IconThemePath": {Value: []string{}},
		},
	}
}

// menuIntrospectable /MenuBar 的内省数据。
//
// ★ 没有它会怎样：busctl / d-feet 这类工具报
// 「Object does not implement the interface 'org.freedesktop.DBus.Introspectable'」，
// 部分宿主在发现阶段就放弃这个菜单 —— 实测（2026-12-10 远程 Ubuntu）确认必须补。
func menuIntrospectable(ms *menuServer) introspect.Introspectable {
	node := &introspect.Node{
		Name: string(dbusMenuPath),
		Interfaces: []introspect.Interface{{
			Name:    dbusMenuIface,
			Methods: introspect.Methods(ms),
			Properties: []introspect.Property{
				{Name: "Version", Type: "u", Access: "read"},
				{Name: "TextDirection", Type: "s", Access: "read"},
				{Name: "Status", Type: "s", Access: "read"},
				{Name: "IconThemePath", Type: "as", Access: "read"},
			},
			Signals: []introspect.Signal{
				{Name: "LayoutUpdated", Args: []introspect.Arg{
					{Type: "u", Direction: "out"}, {Type: "i", Direction: "out"},
				}},
				{Name: "ItemActivationRequested", Args: []introspect.Arg{
					{Type: "i", Direction: "out"}, {Type: "u", Direction: "out"},
				}},
			},
		}},
	}
	return introspect.NewIntrospectable(node)
}

// dbusmenuLayout 是 GetLayout 的布局节点，签名 `(ia{sv}av)`：
// ID + 属性表 + 子节点（每个子节点是 variant 包裹的同结构）。
//
// godbus 按字段顺序与类型推断签名，字段名/顺序不能随意改。
type dbusmenuLayout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

// menuServer 承载 com.canonical.dbusmenu 的实现。
//
// ★ 菜单渲染权在桌面环境：我们只提供数据，弹出、绘制、主题全由 SNI 宿主做。
// 所以 StyleGlass（自绘）在 Linux 上无对应物 —— 契约 §4 已定为「非 Windows 一律原生」。
type menuServer struct {
	opts *Options

	// revision 每次布局求值递增：桌面环境据此判断要不要重画。
	revision uint32
}

// GetLayout 返回整棵（或某子树）菜单布局。
//
// ★ 每次调用都重新执行 opts.Menu() —— 契约 C-1 要求「右键时按实时状态求值」。
// 桌面环境的调用时机就是用户要展开菜单，等价于 Windows 的 WM_RBUTTONUP。
func (m *menuServer) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, dbusmenuLayout, *dbus.Error) {
	m.revision++
	items := m.menuItems()

	var root dbusmenuLayout
	if parentID == 0 {
		root = dbusmenuLayout{ID: 0, Properties: map[string]dbus.Variant{}, Children: toVariants(items)}
	} else {
		// 子菜单单独请求：在树里找这个 ID，把它当根返回
		if found, ok := findSubtree(items, parentID); ok {
			root = found
		} else {
			root = dbusmenuLayout{ID: parentID, Properties: map[string]dbus.Variant{}}
		}
	}
	return m.revision, root, nil
}

// dbusmenuGroup 是 GetGroupProperties 的一项，签名 `(ia{sv})`。
type dbusmenuGroup struct {
	ID         int32
	Properties map[string]dbus.Variant
}

// dbusmenuEvent 是 EventGroup 的一项，签名 `(isvu)`。
type dbusmenuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

// GetGroupProperties 批量取属性。桌面环境有时用它替代 GetLayout 做增量刷新。
func (m *menuServer) GetGroupProperties(ids []int32, propertyNames []string) ([]dbusmenuGroup, *dbus.Error) {
	flat := flatten(m.menuItems(), nil)
	want := map[int32]bool{}
	for _, id := range ids {
		want[id] = true
	}
	out := make([]dbusmenuGroup, 0, len(flat))
	for id, props := range flat {
		if len(want) > 0 && !want[id] {
			continue
		}
		out = append(out, dbusmenuGroup{ID: id, Properties: props})
	}
	return out, nil
}

// GetProperty 取单项单属性。
func (m *menuServer) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	flat := flatten(m.menuItems(), nil)
	if props, ok := flat[id]; ok {
		if v, ok := props[name]; ok {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

// Event 是菜单交互的唯一入口：桌面环境把点击、悬停都从这里送进来。
//
// 只处理 "clicked"（契约 C-4：整棵树 ID 唯一，所以直接按 ID 派发）。
// "hovered" / "opened" / "closed" 忽略 —— 托盘的菜单不需要这些语义。
func (m *menuServer) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	if m.opts != nil && m.opts.OnMenu != nil {
		// ★ 回调在 D-Bus 读循环线程上执行，别在里面做长阻塞（契约 C-3）
		m.opts.OnMenu(int(id))
	}
	return nil
}

// EventGroup 批量事件（多数宿主不用，给个空实现避免方法缺失报错）。
func (m *menuServer) EventGroup(events []dbusmenuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		_ = m.Event(e.ID, e.EventID, e.Data, e.Timestamp)
	}
	return nil, nil
}

// AboutToShow 在菜单即将展开时被调用 —— 正是重新求值的最佳时机。
//
// 返回 true 表示「布局变了，请重新 GetLayout」。我们恒返回 true：
// 菜单内容本来就依赖实时状态（运行中 / 已停止），保守一点让宿主重拉最稳。
func (m *menuServer) AboutToShow(id int32) (bool, *dbus.Error) {
	m.revision++
	return true, nil
}

// AboutToShowGroup 批量版本。
func (m *menuServer) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	m.revision++
	return ids, nil, nil
}

// menuItems 取一次实时菜单（Menu 为 nil 时给空树，不让宿主崩）。
func (m *menuServer) menuItems() []MenuItem {
	if m.opts == nil || m.opts.Menu == nil {
		return nil
	}
	return m.opts.Menu()
}

// toVariants 把菜单项列表包成 `av`。
func toVariants(items []MenuItem) []dbus.Variant {
	out := make([]dbus.Variant, 0, len(items))
	for _, it := range items {
		out = append(out, dbus.MakeVariant(toLayout(it)))
	}
	return out
}

// toLayout 把一条 MenuItem 转成 DBusMenu 节点。
//
// 属性映射（DBusMenu 规范）：
//
//	label          → 文字（分隔线不带）
//	enabled        → !Disabled
//	visible        → 恒 true（不做的项由调用方直接不放进菜单）
//	type           → "separator" / "standard"
//	toggle-type    → 有 Checked 时 "checkmark"
//	toggle-state   → 1 / 0
//	children-display → 有子菜单时 "submenu"
//
// ★ 不映射的字段（契约 §4 平台能力矩阵）：
//   - Dot：DBusMenu 菜单项没有装饰能力，状态必须由 Label 文字承载
//   - Accel：宿主基本忽略，不塞进 label 里拼 "\t"（契约禁止）
func toLayout(it MenuItem) dbusmenuLayout {
	if it.Separator {
		return dbusmenuLayout{
			ID:         0,
			Properties: map[string]dbus.Variant{"type": dbus.MakeVariant("separator")},
		}
	}

	props := map[string]dbus.Variant{
		"label":   dbus.MakeVariant(it.Label),
		"enabled": dbus.MakeVariant(!it.Disabled),
		"visible": dbus.MakeVariant(true),
	}
	if it.Checked {
		props["toggle-type"] = dbus.MakeVariant("checkmark")
		props["toggle-state"] = dbus.MakeVariant(int32(1))
	}
	if len(it.Children) > 0 {
		props["children-display"] = dbus.MakeVariant("submenu")
	}
	return dbusmenuLayout{
		ID:         int32(it.ID),
		Properties: props,
		Children:   toVariants(it.Children),
	}
}

// flatten 把整棵树摊平成 id → 属性表（GetGroupProperties / GetProperty 用）。
func flatten(items []MenuItem, into map[int32]map[string]dbus.Variant) map[int32]map[string]dbus.Variant {
	if into == nil {
		into = map[int32]map[string]dbus.Variant{}
	}
	for _, it := range items {
		l := toLayout(it)
		if l.ID != 0 {
			into[l.ID] = l.Properties
		}
		if len(it.Children) > 0 {
			flatten(it.Children, into)
		}
	}
	return into
}

// findSubtree 在树里找指定 ID 的节点（子菜单被单独请求时用）。
func findSubtree(items []MenuItem, id int32) (dbusmenuLayout, bool) {
	for _, it := range items {
		if int32(it.ID) == id {
			return toLayout(it), true
		}
		if len(it.Children) > 0 {
			if got, ok := findSubtree(it.Children, id); ok {
				return got, true
			}
		}
	}
	return dbusmenuLayout{}, false
}
