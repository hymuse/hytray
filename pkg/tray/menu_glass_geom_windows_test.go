//go:build windows

// 玻璃菜单的纯计算函数测试：主题色映射、点到线段距离、圆角命中、y→项下标。
//
// 这些函数原先 0% 覆盖，但都不碰 Win32 —— 改色值、改几何算法时没有测试拦，
// 现象是「菜单点着点着选中错项」或「深色下状态点看不见」，得靠人眼盯截图发现。

package tray

import "testing"

// TestDotColorDistinctPerTheme 同一个语义色在亮/暗主题下必须不同，
// 否则深色板上画深色点 = 看不见。
func TestDotColorDistinctPerTheme(t *testing.T) {
	for _, k := range []DotKind{DotRun, DotWarn, DotIdle} {
		light, dark := dotColor(k, false), dotColor(k, true)
		if light == 0 || dark == 0 {
			t.Errorf("DotKind(%d) 两个主题都不该返回 0", k)
		}
		if light == dark {
			t.Errorf("DotKind(%d) 亮暗主题返回了同色 0x%06X —— 深色下会看不见", k, light)
		}
	}
	if got := dotColor(DotNone, true); got != 0 {
		t.Errorf("DotNone 不该画色，实得 0x%06X", got)
	}
}

// TestDotColorThreeKindsDiffer 运行/警告/空闲三色必须互不相同，否则状态无法区分。
func TestDotColorThreeKindsDiffer(t *testing.T) {
	for _, dark := range []bool{false, true} {
		run, warn, idle := dotColor(DotRun, dark), dotColor(DotWarn, dark), dotColor(DotIdle, dark)
		if run == warn || warn == idle || run == idle {
			t.Errorf("dark=%v 时三态色撞车：run=0x%06X warn=0x%06X idle=0x%06X", dark, run, warn, idle)
		}
	}
}

// TestMenuPaletteContrast 文字色与底板色必须分得开，否则菜单读不清。
func TestMenuPaletteContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := menuPalette(dark)
		if p.text == p.hover {
			t.Errorf("dark=%v 时文字色与 hover 底色相同，选中项会看不见文字", dark)
		}
		if p.text == p.disabled {
			t.Errorf("dark=%v 时禁用项与正常项同色，用户分不出能不能点", dark)
		}
		if dark && p.text != 0x00FFFFFF {
			t.Errorf("暗色主题文字应为白，实得 0x%06X", p.text)
		}
		if !dark && p.text == 0x00FFFFFF {
			t.Errorf("亮色主题文字不该是纯白，实得 0x%06X", p.text)
		}
	}
}

// TestSegDist2 点到线段的距离平方：垂足落在线段内取垂距，落在线段外取端点距。
func TestSegDist2(t *testing.T) {
	cases := []struct {
		name                   string
		px, py, ax, ay, bx, by float64
		want                   float64
	}{
		{"点在线段上", 5, 0, 0, 0, 10, 0, 0},
		{"垂足在线段内", 5, 3, 0, 0, 10, 0, 9},
		{"垂足在起点外", -4, 3, 0, 0, 10, 0, 25},
		{"垂足在终点外", 14, 3, 0, 0, 10, 0, 25},
		{"退化线段按点算", 3, 4, 0, 0, 0, 0, 25},
	}
	for _, c := range cases {
		got := segDist2(c.px, c.py, c.ax, c.ay, c.bx, c.by)
		if got != c.want {
			t.Errorf("%s：segDist2 = %v，要 %v", c.name, got, c.want)
		}
	}
}

// TestInsideRounded 矩形四角被圆角切掉，其余区域全算板内。
func TestInsideRounded(t *testing.T) {
	const w, h, r = 100, 50, 10
	cases := []struct {
		name string
		x, y int
		want bool
	}{
		{"正中", 50, 25, true},
		{"左上角外（被圆角切掉）", 0, 0, false},
		{"左上角内（圆心处）", 10, 10, true},
		{"左边界内", 0, 25, true},
		{"上边界内", 50, 0, true},
		{"右侧越界", 100, 25, false},
		{"下侧越界", 50, 50, false},
		{"负坐标", -1, 10, false},
	}
	for _, c := range cases {
		if got := insideRounded(w, h, r, c.x, c.y); got != c.want {
			t.Errorf("%s：insideRounded(%d,%d) = %v，要 %v", c.name, c.x, c.y, got, c.want)
		}
	}
}

// TestItemAt 客户区 y 落到分隔线或空隙时不算命中 —— 否则点分隔线会触发相邻项。
func TestItemAt(t *testing.T) {
	s := &menuState{
		padV:  4,
		itemH: 20,
		sepH:  6,
		items: []MenuItem{
			{ID: 1, Label: "第一项"},
			{Separator: true},
			{ID: 2, Label: "第二项"},
		},
	}
	cases := []struct {
		y      int
		wantID int
		wantOK bool
	}{
		{0, -1, false},  // 上边距
		{4, 0, true},    // 第一项起点
		{23, 0, true},   // 第一项末行
		{24, -1, false}, // 分隔线
		{29, -1, false}, // 分隔线末行
		{30, 2, true},   // 第二项起点
		{49, 2, true},   // 第二项末行
		{50, -1, false}, // 越出
	}
	for _, c := range cases {
		id, ok := s.itemAt(c.y)
		if ok != c.wantOK || id != c.wantID {
			t.Errorf("itemAt(%d) = (%d,%v)，要 (%d,%v)", c.y, id, ok, c.wantID, c.wantOK)
		}
	}
}

// TestItemAtEmptyMenu 空菜单不该 panic（菜单构建返回空切片的场景）。
func TestItemAtEmptyMenu(t *testing.T) {
	s := &menuState{padV: 4, itemH: 20, sepH: 6}
	if _, ok := s.itemAt(10); ok {
		t.Error("空菜单不该命中任何项")
	}
}

// TestUTF16Count 码元数 ≠ 码点数：BMP 外字符在 UTF-16 里占 2 个 WCHAR。
// 这是 DrawTextW / GetTextExtentPoint32 的 cchText 单位，算少了标签就被腰斩。
func TestUTF16Count(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"中文", 2},
		{"😀", 2},   // U+1F600，代理对
		{"a😀b", 4}, // 混排
		{"𠀀", 2},   // U+20000，增补平面汉字
	}
	for _, c := range cases {
		if got := utf16Count(c.s); got != c.want {
			t.Errorf("utf16Count(%q) = %d，要 %d", c.s, got, c.want)
		}
	}
}

// TestTrimUTF16NeverSplitsSurrogate 截断点落在代理对中间时必须整体丢弃该字符 ——
// 切出半个代理对会产出非法 UTF-16，写进 szTip 就是乱码。
func TestTrimUTF16NeverSplitsSurrogate(t *testing.T) {
	// 两个 emoji = 4 个 WCHAR；max=3 只装得下 1 个
	if got := trimUTF16("😀😀", 3); got != "😀" {
		t.Errorf("trimUTF16(😀😀, 3) = %q，要 %q（不能切出半个代理对）", got, "😀")
	}
	if n := utf16Count(trimUTF16("😀😀", 3)); n > 3 {
		t.Errorf("截断后码元数 %d 超过上限 3", n)
	}
	// ASCII 行为不变：先 trim 再按码元截
	if got := trimUTF16("  abc  ", 2); got != "ab" {
		t.Errorf("trimUTF16 应先 trim 再截，实得 %q", got)
	}
	// 未超限时原样返回（除首尾空白）
	if got := trimUTF16("  短标签 ", 127); got != "短标签" {
		t.Errorf("未超限应原样返回，实得 %q", got)
	}
}
