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
				// 只改属性、不动树结构的刷新信号（开关文字用这个，避免整树重建叠加菜单项）
				{Name: "ItemsPropertiesUpdated", Args: []introspect.Arg{
					{Type: "a(ia{sv})", Direction: "out"}, {Type: "a(ias)", Direction: "out"},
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

// dbusPropUpdate 是 ItemsPropertiesUpdated 的一项，签名 `(ia{sv})`。
type dbusPropUpdate struct {
	ID    int32
	Props map[string]dbus.Variant
}

// dbusPropRemoval 是 ItemsPropertiesUpdated 第二参数的一项，签名 `(ias)`。
type dbusPropRemoval struct {
	ID    int32
	Names []string
}

// collectProps 按当前菜单状态构造每个节点的属性表，供 ItemsPropertiesUpdated 用。
// ID 分配规则必须与 toLayoutDbus 一致（分隔线/无 ID 子菜单用负数），否则宿主
// 按 ID propertySet 时匹配不上，文字还是不更新。
func collectProps(items []MenuItem) []dbusPropUpdate {
	alloc := &separatorIDAlloc{next: -1}
	var out []dbusPropUpdate
	var walk func([]MenuItem)
	walk = func(list []MenuItem) {
		for _, it := range list {
			l := toLayoutDbus(it, alloc)
			out = append(out, dbusPropUpdate{ID: l.ID, Props: l.Properties})
			if len(it.Children) > 0 {
				walk(it.Children)
			}
		}
	}
	walk(items)
	return out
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
	// ★ 回调改了菜单文字（开关/单选等）必须通知宿主更新属性。
	// 用 ItemsPropertiesUpdated（只改属性、不动树），**不能用 LayoutUpdated**：
	// 后者让 AppIndicator 走 _requestLayoutUpdate 整树重建，
	// _doLayoutUpdate 的 addChild/moveChild 增量逻辑在反复重建时会把菜单项叠加
	// → 出现两条分隔线、两个子菜单（2026-12-10 真机实测）。
	// ItemsPropertiesUpdated 对匹配 ID propertySet，树结构不变，不会叠加。
	m.revision++
	mu.Lock()
	c := bus
	mu.Unlock()
	if c != nil && m.opts != nil {
		updated := collectProps(m.menuItems())
		// 签名 a(ia{sv})：每个节点 ID + 它的属性表；a(ias) 删除表传空
		_ = c.Emit(dbusMenuPath, dbusMenuIface+".ItemsPropertiesUpdated",
			updated, []dbusPropRemoval{})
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

// AboutToShow 在菜单即将展开时被调用。
//
// ★ 必须返回 false（布局未变）。返回 true 会让 ubuntu-appindicators 扩展
// 调 _requestLayoutUpdate() → 重拉整棵树 → _doLayoutUpdate 销毁并重建所有菜单项
// （addChild emit 'child-added'）→ 正在展开的子菜单项被替换 → 菜单「闪一下」消失
// （2026-12-10 真机实测）。我们的菜单本来就在 GetLayout 时实时求值 opts.Menu()，
// 不需要靠 AboutToShow 触发刷新。
func (m *menuServer) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

// AboutToShowGroup 批量版本：第一组 returnedIds 表示需要重拉的 ID，返回空。
func (m *menuServer) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return nil, nil, nil
}

// menuItems 取一次实时菜单（Menu 为 nil 时给空树，不让宿主崩）。
func (m *menuServer) menuItems() []MenuItem {
	if m.opts == nil || m.opts.Menu == nil {
		return nil
	}
	return m.opts.Menu()
}

// toVariants 把菜单项列表包成 `av`。
//
// ★ 分隔线必须拿到唯一非零 ID：DBusMenu 规范里 ID 0 是根节点保留，
// 而 ubuntu-appindicators 扩展的 _gcItems 从根 [0] 广度遍历子树，
// 若分隔线子项也用 ID 0，根节点会被挂成自己的子节点 → 队列无限膨胀 →
// GNOME Shell JS GC 风暴直至被 SIGKILL（2026-12-10 Hyper-V Ubuntu 实测复现）。
// 业务 ID 由调用方给（正数），这里对分隔线派生负数 ID，天然不冲突且按层级顺序稳定。
func toVariants(items []MenuItem) []dbus.Variant {
	return toVariantsWithAlloc(items, &separatorIDAlloc{next: -1})
}

// separatorIDAlloc 给分隔线分配稳定的合成 ID（负数递减）。
type separatorIDAlloc struct {
	next int32
}

func (a *separatorIDAlloc) take() int32 {
	id := a.next
	a.next--
	return id
}

// toVariantsWithAlloc 每次 GetLayout 新建 allocator，从 -1 开始按遍历顺序分配，
// 保证同一棵菜单树里所有分隔线 ID 唯一且稳定（结构不变则 ID 不变）。
func toVariantsWithAlloc(items []MenuItem, alloc *separatorIDAlloc) []dbus.Variant {
	out := make([]dbus.Variant, 0, len(items))
	for _, it := range items {
		out = append(out, dbus.MakeVariant(toLayoutDbus(it, alloc)))
	}
	return out
}

// toLayoutDbus 生成供 D-Bus 传输的布局节点：需要合成 ID 的节点取负数 ID，
// 普通项保留调用方 ID，子节点递归共用同一个 allocator（避免跨层 ID 撞车）。
//
// ★ 必须合成 ID 的两类节点（2026-12-10 Hyper-V Ubuntu 实测）：
//  1. 分隔线：契约固定 ID=0，但 DBusMenu 里 0 是根节点保留。
//  2. 子菜单节点（Children 非空）：Windows 侧 ID 被忽略故调用方常留 0，
//     但 DBusMenu 里它要有自己的 ID；否则 _items.get(0) 命中根节点，
//     宿主 _gcItems 从根 [0] 遍历时会把根挂成自己子节点 → 死循环 → SIGKILL。
func toLayoutDbus(it MenuItem, alloc *separatorIDAlloc) dbusmenuLayout {
	l := toLayout(it)
	if it.Separator || (len(it.Children) > 0 && it.ID == 0) {
		l.ID = alloc.take()
	}
	if len(it.Children) > 0 {
		l.Children = toVariantsWithAlloc(it.Children, alloc)
	}
	return l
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
	// ★ toggle-state 必须始终输出（选中=1，未选中=0），不能只在 Checked 时输出：
	// ItemsPropertiesUpdated 靠 propertySet 更新属性，若未勾选时不发 toggle-state，
	// 宿主端该菜单项残留上一次的 state=1 ⇒ 切换 A/B 时两个都显示勾、去不掉
	// （2026-12-10 真机实测）。toggle-type 只在有勾选语义的项上给，避免普通项画出勾选框。
	if it.Checked {
		props["toggle-type"] = dbus.MakeVariant("checkmark")
		props["toggle-state"] = dbus.MakeVariant(int32(1))
	} else {
		props["toggle-state"] = dbus.MakeVariant(int32(0))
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
	alloc := &separatorIDAlloc{next: -1}
	flattenWithAlloc(items, into, alloc)
	return into
}

func flattenWithAlloc(items []MenuItem, into map[int32]map[string]dbus.Variant, alloc *separatorIDAlloc) {
	for _, it := range items {
		l := toLayoutDbus(it, alloc)
		// 分隔线不进属性查询表（它没有可查的业务属性），但仍消耗了 allocator 编号，
		// 保证与 GetLayout 的分隔线 ID 一致（宿主 getGroupProperties 拿同一 ID 时可不认）。
		if !it.Separator && l.ID != 0 {
			into[l.ID] = l.Properties
		}
		if len(it.Children) > 0 {
			flattenWithAlloc(it.Children, into, alloc)
		}
	}
}

// findSubtree 在树里找指定「传输层 ID」的节点（子菜单被宿主单独请求时用）。
//
// ★ 必须按 toLayoutDbus 的同一顺序、同一规则推进 allocator：
// 分隔线与无 ID 子菜单会消耗负数号，业务 ID 节点不消耗。
// 宿主拿到的是传输层 ID（可能是合成负数），用业务 ID 匹配会永远找不到 ⇒ 子菜单空白。
func findSubtree(items []MenuItem, id int32) (dbusmenuLayout, bool) {
	alloc := &separatorIDAlloc{next: -1}
	return findSubtreeWithAlloc(items, id, alloc)
}

func findSubtreeWithAlloc(items []MenuItem, id int32, alloc *separatorIDAlloc) (dbusmenuLayout, bool) {
	for _, it := range items {
		// 先算出这个节点在传输层的 ID（消耗 allocator 的规则必须与 toLayoutDbus 一致）
		needsSynthetic := it.Separator || (len(it.Children) > 0 && it.ID == 0)
		var transportID int32
		if needsSynthetic {
			transportID = alloc.take()
		} else {
			transportID = int32(it.ID)
		}

		if !it.Separator && transportID == id {
			// 命中：当前节点号已被上面 take（或本来就是业务 ID），alloc.next 指向
			// 下一个可用号。子节点必须用**当前** alloc 继续分配，才能与 GetLayout(0)
			// 返回的整棵树 ID 一致（宿主缓存按 ID 匹配，不一致会导致菜单项对不上）。
			l := toLayout(it) // 内部递归会被下面覆盖（浪费一次，但保持构造复用）
			l.ID = transportID
			l.Children = toVariantsWithAlloc(it.Children, alloc)
			return l, true
		}

		if len(it.Children) > 0 {
			if got, ok := findSubtreeWithAlloc(it.Children, id, alloc); ok {
				return got, true
			}
		}
	}
	return dbusmenuLayout{}, false
}
