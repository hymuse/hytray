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
