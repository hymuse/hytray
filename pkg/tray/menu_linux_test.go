//go:build linux

package tray

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

// strProp 取一个字符串属性（属性缺失或类型不符都算失败）。
func strProp(t *testing.T, props map[string]dbus.Variant, key string) string {
	t.Helper()
	v, ok := props[key]
	if !ok {
		t.Fatalf("缺属性 %q", key)
	}
	s, ok := v.Value().(string)
	if !ok {
		t.Fatalf("属性 %q 类型 = %T，应为 string", key, v.Value())
	}
	return s
}

func boolProp(t *testing.T, props map[string]dbus.Variant, key string) bool {
	t.Helper()
	v, ok := props[key]
	if !ok {
		t.Fatalf("缺属性 %q", key)
	}
	b, ok := v.Value().(bool)
	if !ok {
		t.Fatalf("属性 %q 类型 = %T，应为 bool", key, v.Value())
	}
	return b
}

func TestToLayoutStandard(t *testing.T) {
	l := toLayout(MenuItem{ID: 7, Label: "打开管理台"})
	if l.ID != 7 {
		t.Errorf("ID = %d，应为 7", l.ID)
	}
	if got := strProp(t, l.Properties, "label"); got != "打开管理台" {
		t.Errorf("label = %q", got)
	}
	if !boolProp(t, l.Properties, "enabled") {
		t.Error("enabled 应为 true")
	}
	if !boolProp(t, l.Properties, "visible") {
		t.Error("visible 应为 true")
	}
	if _, ok := l.Properties["type"]; ok {
		t.Error("普通项不该带 type 属性（只有分隔线才标 separator）")
	}
}

func TestToLayoutDisabled(t *testing.T) {
	l := toLayout(MenuItem{ID: 1, Label: "已停止", Disabled: true})
	if boolProp(t, l.Properties, "enabled") {
		t.Error("Disabled 项 enabled 应为 false")
	}
}

func TestToLayoutSeparator(t *testing.T) {
	l := toLayout(MenuItem{Separator: true})
	if got := strProp(t, l.Properties, "type"); got != "separator" {
		t.Errorf("type = %q，应为 separator", got)
	}
	if _, ok := l.Properties["label"]; ok {
		t.Error("分隔线不该带 label")
	}
	if l.ID != 0 {
		t.Errorf("分隔线 ID = %d，应为 0", l.ID)
	}
}

func TestToLayoutChecked(t *testing.T) {
	l := toLayout(MenuItem{ID: 3, Label: "自动启动", Checked: true})
	if got := strProp(t, l.Properties, "toggle-type"); got != "checkmark" {
		t.Errorf("toggle-type = %q，应为 checkmark", got)
	}
	v, ok := l.Properties["toggle-state"]
	if !ok {
		t.Fatal("缺 toggle-state")
	}
	if st, ok := v.Value().(int32); !ok || st != 1 {
		t.Errorf("toggle-state = %v，应为 int32(1)", v.Value())
	}
}

func TestToLayoutSubmenu(t *testing.T) {
	l := toLayout(MenuItem{ID: 5, Label: "更多", Children: []MenuItem{
		{ID: 51, Label: "子项"},
	}})
	if got := strProp(t, l.Properties, "children-display"); got != "submenu" {
		t.Errorf("children-display = %q，应为 submenu", got)
	}
	if len(l.Children) != 1 {
		t.Fatalf("子节点数 = %d，应为 1", len(l.Children))
	}
	child, ok := l.Children[0].Value().(dbusmenuLayout)
	if !ok {
		t.Fatalf("子节点类型 = %T，应为 dbusmenuLayout", l.Children[0].Value())
	}
	if child.ID != 51 {
		t.Errorf("子节点 ID = %d，应为 51", child.ID)
	}
}

// TestFlattenCoversWholeTree 摊平必须覆盖所有层级（GetGroupProperties 依赖它）。
func TestFlattenCoversWholeTree(t *testing.T) {
	items := []MenuItem{
		{ID: 1, Label: "A"},
		{Separator: true},
		{ID: 2, Label: "B", Children: []MenuItem{
			{ID: 21, Label: "B1"},
			{ID: 22, Label: "B2", Children: []MenuItem{{ID: 221, Label: "B2a"}}},
		}},
	}
	flat := flatten(items, nil)
	for _, want := range []int32{1, 2, 21, 22, 221} {
		if _, ok := flat[want]; !ok {
			t.Errorf("摊平结果缺 ID %d", want)
		}
	}
	if len(flat) != 5 {
		t.Errorf("摊平项数 = %d，应为 5（分隔线不占 ID）", len(flat))
	}
}

// TestMenuServerEventDispatches 点击事件必须派发到 OnMenu（契约 C-4）。
func TestMenuServerEventDispatches(t *testing.T) {
	var got int
	opts := &Options{
		Menu:   func() []MenuItem { return []MenuItem{{ID: 42, Label: "x"}} },
		OnMenu: func(id int) { got = id },
	}
	ms := &menuServer{opts: opts}

	if e := ms.Event(42, "clicked", dbus.MakeVariant(""), 0); e != nil {
		t.Fatalf("Event 返回错误：%v", e)
	}
	if got != 42 {
		t.Errorf("OnMenu 收到 %d，应为 42", got)
	}

	// 非 clicked 事件不派发
	got = 0
	_ = ms.Event(42, "hovered", dbus.MakeVariant(""), 0)
	if got != 0 {
		t.Errorf("hovered 不该触发 OnMenu，实际收到 %d", got)
	}
}

// TestMenuServerGetLayoutRoot 根节点必须包含全部一级菜单项。
func TestMenuServerGetLayoutRoot(t *testing.T) {
	opts := &Options{
		Menu: func() []MenuItem {
			return []MenuItem{
				{ID: 1, Label: "A", Disabled: true},
				{Separator: true},
				{ID: 2, Label: "B"},
			}
		},
	}
	ms := &menuServer{opts: opts}
	rev, root, e := ms.GetLayout(0, -1, nil)
	if e != nil {
		t.Fatalf("GetLayout 错误：%v", e)
	}
	if rev == 0 {
		t.Error("revision 不该为 0")
	}
	if root.ID != 0 {
		t.Errorf("根节点 ID = %d，应为 0", root.ID)
	}
	if len(root.Children) != 3 {
		t.Fatalf("一级子节点数 = %d，应为 3", len(root.Children))
	}
}

// TestMenuServerNilSafe 没配 Menu 也不能崩（宿主可能在 Run 早期就拉布局）。
func TestMenuServerNilSafe(t *testing.T) {
	ms := &menuServer{opts: &Options{}}
	if _, _, e := ms.GetLayout(0, -1, nil); e != nil {
		t.Errorf("空菜单 GetLayout 不该报错：%v", e)
	}
	if e := ms.Event(1, "clicked", dbus.MakeVariant(""), 0); e != nil {
		t.Errorf("空 OnMenu 不该报错：%v", e)
	}
}

// TestDbusMenuIDsUniqueNonZero 锁定 DBusMenu ID 死循环 bug（2026-12-10 实测）：
// ID 0 是根节点保留。分隔线与 ID=0 的子菜单节点若原样发给宿主，
// ubuntu-appindicators 的 _gcItems 从根 [0] 广度遍历时会把根挂成自己子节点，
// 队列无限膨胀 → GNOME Shell JS GC 风暴 → SIGKILL。
// 修法：这两类节点在 D-Bus 传输层派生唯一非零负数 ID，业务正数 ID 不变。
func TestDbusMenuIDsUniqueNonZero(t *testing.T) {
	items := []MenuItem{
		{ID: 1, Label: "运行中", Disabled: true},
		{Separator: true},
		{ID: 10, Label: "切换开关", Checked: true},
		{Separator: true},
		{ID: 5, Label: "子菜单", Children: []MenuItem{
			{ID: 201, Label: "选项 A"},
			{Separator: true}, // 子菜单里的分隔线也不能跟父层撞车
			{ID: 202, Label: "选项 B", Children: []MenuItem{
				{ID: 301, Label: "深层项"},
				{Separator: true},
			}},
		}},
		// ★ 无 ID 的子菜单节点：Windows 侧 ID 被忽略，但 DBusMenu 必须有非零 ID
		{Label: "无 ID 子菜单", Children: []MenuItem{{ID: 401, Label: "子项"}}},
		{Separator: true},
	}

	seen := map[int32]bool{}
	variants := toVariants(items)
	for i, v := range variants {
		l, ok := v.Value().(dbusmenuLayout)
		if !ok {
			t.Fatalf("[%d] 解包失败：%T", i, v.Value())
		}
		checkLayout(t, l, seen, "root")
	}

	// 稳定性：同结构重复转换 ID 应一致（宿主据此缓存菜单项）
	again := toVariants(items)
	for i := range variants {
		a, _ := variants[i].Value().(dbusmenuLayout)
		b, _ := again[i].Value().(dbusmenuLayout)
		if a.ID != b.ID {
			t.Errorf("第 %d 项 ID 不稳定：%d vs %d", i, a.ID, b.ID)
		}
	}
}

// checkLayout 递归检查布局树里所有非根 ID 非零且唯一。
func checkLayout(t *testing.T, l dbusmenuLayout, seen map[int32]bool, path string) {
	t.Helper()
	if l.ID == 0 {
		t.Errorf("%s：非根节点 ID 为 0", path)
	}
	if seen[l.ID] {
		t.Errorf("%s：ID %d 重复", path, l.ID)
	}
	seen[l.ID] = true
	for i, cv := range l.Children {
		child, ok := cv.Value().(dbusmenuLayout)
		if !ok {
			t.Fatalf("%s/%d 子节点解包失败：%T", path, i, cv.Value())
		}
		checkLayout(t, child, seen, path)
	}
}

func keysOf(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestFindSubtreeBySyntheticID 锁定「子菜单点开空白」bug：
// 宿主对有 children-display 的节点会发 GetLayout(该节点传输层 ID) 拉子树。
// 子菜单节点 ID=0 时会拿到合成负数 ID；findSubtree 若只按业务 ID 匹配就找不到，
// 返回空 children ⇒ 用户看到「子菜单示例」点开是空的（2026-12-10 实测）。
func TestFindSubtreeBySyntheticID(t *testing.T) {
	items := []MenuItem{
		{ID: 1, Label: "状态"},
		{Separator: true}, // 消耗 -1
		{Label: "子菜单示例", Children: []MenuItem{ // ID=0 ⇒ 合成 -2
			{ID: 201, Label: "选项 A"},
			{Separator: true}, // 消耗 -3
			{Label: "更深一层", Children: []MenuItem{ // ID=0 ⇒ 合成 -4
				{ID: 301, Label: "深层项"},
			}},
		}},
		{Separator: true}, // 消耗 -5
		{ID: 99, Label: "退出"},
	}

	// 整树里子菜单节点的传输层 ID 应为 -2（首个 Children 非空且 ID=0 的节点）
	sub, ok := findSubtree(items, -2)
	if !ok {
		t.Fatal("findSubtree(-2) 找不到子菜单节点")
	}
	if len(sub.Children) != 3 {
		t.Errorf("子菜单 children 数 = %d，应为 3（选项A/分隔线/更深一层）", len(sub.Children))
	}
	// 深层子菜单 ID=-4 也应能按同一个 allocator 顺序命中
	deep, ok := findSubtree(items, -4)
	if !ok {
		t.Fatal("findSubtree(-4) 找不到深层子菜单节点")
	}
	if len(deep.Children) != 1 {
		t.Errorf("深层子菜单 children 数 = %d，应为 1", len(deep.Children))
	}
	// 业务 ID 仍可命中（普通项做子树根时）
	if plain, ok := findSubtree(items, 1); !ok || plain.ID != 1 {
		t.Errorf("findSubtree(1) 应命中业务 ID 节点，得到 ok=%v ID=%d", ok, plain.ID)
	}
}

// TestAboutToShowMustNotForceRelayout 锁定「子菜单点开闪一下就消失」bug：
// 返回 true 会让 ubuntu-appindicators 调 _requestLayoutUpdate 重拉整棵树，
// 重建时销毁正在展开的子菜单项 ⇒ 菜单闪退（2026-12-10 真机实测）。
// 我们的菜单在 GetLayout 里实时求值，不需要 AboutToShow 触发刷新。
func TestAboutToShowMustNotForceRelayout(t *testing.T) {
	ms := &menuServer{opts: &Options{Menu: func() []MenuItem { return nil }}}
	if need, e := ms.AboutToShow(-2); e != nil || need {
		t.Errorf("AboutToShow 应返回 (false, nil)，得到 (%v, %v)", need, e)
	}
	if need, e := ms.AboutToShow(1); e != nil || need {
		t.Errorf("AboutToShow 对普通项也应返回 false，得到 (%v, %v)", need, e)
	}
	if updated, unchanged, e := ms.AboutToShowGroup([]int32{-2, 1}); e != nil || updated != nil || unchanged != nil {
		t.Errorf("AboutToShowGroup 应返回全 nil，得到 (%v, %v, %v)", updated, unchanged, e)
	}
}

// TestEventBumpsRevision 锁定「点击后菜单文字不更新」bug：
// OnMenu 回调改了状态必须让宿主重拉布局（真机靠 LayoutUpdated 信号），
// revision 递增是signal的前置条件。缺了它 ⇒ 宿主缓存旧菜单，文字永远不变。
func TestEventBumpsRevision(t *testing.T) {
	called := false
	ms := &menuServer{opts: &Options{
		Menu:   func() []MenuItem { return []MenuItem{{ID: 1, Label: "项"}} },
		OnMenu: func(int) { called = true },
	}}
	before := ms.revision
	if e := ms.Event(1, "clicked", dbus.MakeVariant(""), 0); e != nil {
		t.Fatalf("Event clicked 报错：%v", e)
	}
	if !called {
		t.Error("OnMenu 没被调用")
	}
	if ms.revision <= before {
		t.Errorf("Event 后 revision 应递增：before=%d after=%d", before, ms.revision)
	}
	// 非 clicked 事件不该触发更新
	rev := ms.revision
	_ = ms.Event(1, "hovered", dbus.MakeVariant(""), 0)
	if ms.revision != rev {
		t.Error("hovered 不该让 revision 递增")
	}
}

// TestCollectPropsForPropertyUpdate 验证 ItemsPropertiesUpdated 的属性表：
// ID 分配必须与 GetLayout 一致（分隔线/无 ID 子菜单用合成负数 ID），
// 否则宿主 propertySet 匹配不上，点击后菜单文字不更新。
func TestCollectPropsForPropertyUpdate(t *testing.T) {
	items := []MenuItem{
		{ID: 1, Label: "运行中"},
		{Separator: true}, // -1
		{ID: 10, Label: "关"},
		{Label: "子菜单", Children: []MenuItem{ // ID=0 子菜单 → -2
			{ID: 201, Label: "选项 A"},
		}},
	}
	got := collectProps(items)
	if len(got) != 5 {
		t.Fatalf("collectProps 项数 = %d，应为 5（状态行/分隔线/开关/子菜单/选项A）", len(got))
	}
	wantIDs := []int32{1, -1, 10, -2, 201}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Errorf("第 %d 项 ID = %d，应为 %d", i, got[i].ID, want)
		}
	}
	// 分隔线属性只有 type，开关节点有 label
	if _, ok := got[1].Props["type"]; !ok {
		t.Error("分隔线应带 type 属性")
	}
	if v, ok := got[2].Props["label"]; !ok || strProp(t, got[2].Props, "label") != "关" {
		t.Errorf("开关 label 应为「关」，得到 %v", v)
	}
}
