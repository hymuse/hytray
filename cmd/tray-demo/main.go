// demo 用最小可运行例子自证内核：图标能不能挂上、菜单能不能弹出、子菜单是不是空灰条。
//
//	go run ./examples/demo
//
// 跑起来后看任务栏右下角（Win11 会折进 ^ 溢出区）。右键出菜单，点「退出」结束。
// 排障日志在 %TEMP%\hytray-demo.log —— 托盘出问题时先看它，别猜。
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	tray "github.com/hymuse/hytray/pkg/tray"
)

// 三张图标轮换，点「换图标」依次切换，用来肉眼验证 SetIcon 运行时换图。
// 文件名按 HY 图案主色命名（背景均透明）：蓝 / 白 / 黑。
//
//go:embed assets/tray-blue.ico
var icoBlue []byte

//go:embed assets/tray-white.ico
var icoWhite []byte

//go:embed assets/tray-black.ico
var icoBlack []byte

var allIcons = [][]byte{icoBlue, icoWhite, icoBlack}
var iconNames = []string{"蓝色图标", "白色图标", "黑色图标"}

const (
	idStatus = 1
	idToggle = 10
	idIcon   = 11
	idWarn   = 12
	idStyle  = 13
	idA      = 201
	idB      = 202
	idDeep   = 301
	idQuit   = 99
)

func main() {
	// ── 自证通道 ─────────────────────────────────────────────────────────
	// 托盘是隐身进程，CI / 远程会话里根本点不到 —— 「菜单长什么样」「某模式该不该出现某项」
	// 只能靠打印与预览核对。这两条必须在**建日志、申请单实例之前**处理：托盘正跑着的时候
	// 也要能查，不能因为「已经有一份在跑」就查不了。
	fs := flag.NewFlagSet("tray-demo", flag.ExitOnError)
	printMenu := fs.Bool("menu-print", false, "打印菜单结构（不弹窗、不常驻、不建日志）")
	preview := fs.Bool("menu-preview", false, "弹一次菜单做观感/点选验收（选中即退）")
	realMenu := fs.Bool("real", false, "配 --menu-preview：用真实菜单，否则用形态全集样本")
	glassFlag := fs.Bool("glass", false, "玻璃样式（等价 HYTRAY_DEMO_GLASS=1）")
	stateOff := fs.Bool("state-off", false, "状态行显示「已停止」而不是「运行中」")
	pos := fs.String("pos", "", "预览菜单弹出坐标 x,y（配 --menu-preview）")
	_ = fs.Parse(os.Args[1:])

	// HYTRAY_DEMO_GLASS=1 用自绘玻璃菜单（第二种样式）。玻璃不支持子菜单，
	// 所以这个模式下换成扁平菜单 —— 也能顺便验证「含子菜单时自动降级原生」。
	glass := os.Getenv("HYTRAY_DEMO_GLASS") != "" || *glassFlag
	// HYTRAY_DEMO_GLASS_SUB=1：玻璃样式 + 带子菜单的菜单，用来验证「自动降级原生」
	glassWithSub := os.Getenv("HYTRAY_DEMO_GLASS_SUB") != ""
	menuStyle := tray.StyleNative
	if glass || glassWithSub {
		menuStyle = tray.StyleGlass
	}

	on := !*stateOff
	pick := "A"
	iconIndex := 0 // 当前图标索引（原始 0 → 1 → 2 → 0 轮换）

	if *printMenu {
		items := demoMenu(&on, &pick)
		if glass {
			items = demoMenuFlat(&on, &pick)
		}
		fmt.Printf("样式=%s 状态=%s\n", styleLabel(glass), stateLabel(on))
		printMenuTree(items)
		return
	}

	if *preview {
		// 预览态把日志接到 stderr：菜单「点了没反应」的排障全靠它（隐身托盘没 stdout）。
		tray.Logf = func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, time.Now().Format("15:04:05.000")+" "+format+"\n", a...)
		}
		items := demoMenu(&on, &pick)
		if glass {
			items = demoMenuFlat(&on, &pick)
		}
		if !*realMenu {
			items = sampleMenu()
		}
		picked := 0
		var perr error
		if *pos != "" {
			var px, py int
			if _, e := fmt.Sscanf(*pos, "%d,%d", &px, &py); e == nil {
				perr = tray.PreviewMenuAt(items, px, py, func(id int) { picked = id })
			} else {
				perr = tray.PreviewMenu(items, func(id int) { picked = id })
			}
		} else {
			perr = tray.PreviewMenu(items, func(id int) { picked = id })
		}
		if perr != nil {
			fmt.Fprintf(os.Stderr, "预览失败：%v\n"+
				"（自绘菜单预览仅 Windows 可用；其它平台用 --menu-print 核对结构）\n", perr)
			os.Exit(1)
		}
		fmt.Printf("menu-pick=%d\n", picked)
		return
	}

	logPath := filepath.Join(os.TempDir(), "hytray-demo.log")
	lf, err := os.Create(logPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "建日志失败：%v\n", err)
		os.Exit(1)
	}
	defer lf.Close()
	tray.Logf = func(format string, a ...any) {
		fmt.Fprintf(lf, time.Now().Format("15:04:05.000")+" "+format+"\n", a...)
	}
	fmt.Printf("托盘日志：%s\n", logPath)

	// 单实例：计划任务、手动、开机启动三处都可能拉起托盘，互斥体是唯一可靠判据。
	ok, release := tray.SingleInstance(`Local\hytray-demo`)
	if !ok {
		fmt.Println("已经有一份在跑了 —— 看任务栏右下角的隐藏图标区（^ 箭头里）")
		return
	}
	defer release()

	// 通知节流（契约 C-9）：24h 内只弹一次。时间戳落盘，进程重启也不会重弹 ——
	// 托盘由计划任务保活，「重启就重弹一条通知」是真实骚扰。
	th := tray.NewThrottle(filepath.Join(os.TempDir(), "hytray-demo.stamp"), 24*time.Hour)

	// 自证契约 C-4：菜单树 ID 唯一、可点击项有 ID。这类错肉眼看不出来。
	if err := tray.ValidateMenu(demoMenu(&on, &pick)); err != nil {
		fmt.Fprintf(os.Stderr, "菜单结构不合契约：%v\n", err)
		os.Exit(1)
	}

	// 调试钩子：HYTRAY_DEMO_AUTOCHECK=1 时启动后自动跑一遍 SetTooltip / SetIcon / ShowBalloon，
	// 用来在无人值守的情况下自证这三个 API（观感验收还是要人看）。
	// HYTRAY_DEMO_AUTOBACK=1：玻璃启动后自动切回原生（复现切换卡死用）。
	if os.Getenv("HYTRAY_DEMO_AUTOBACK") != "" {
		go func() {
			time.Sleep(1500 * time.Millisecond)
			glass = false
			tray.SetStyle(tray.StyleNative)
			tray.Logf("已自动切回原生样式")
		}()
	}

	// HYTRAY_DEMO_AUTOTOGGLE=1：启动后自动切到玻璃，用来无人值守验证 SetStyle。
	if os.Getenv("HYTRAY_DEMO_AUTOTOGGLE") != "" {
		go func() {
			time.Sleep(2 * time.Second)
			glass = true
			tray.SetStyle(tray.StyleGlass)
			tray.Logf("已自动切换到玻璃样式")
		}()
	}

	if os.Getenv("HYTRAY_DEMO_AUTOCHECK") != "" {
		go func() {
			time.Sleep(1500 * time.Millisecond)
			tray.SetTooltip("hytray demo · 自检改过 tooltip")
			if err := tray.SetIcon(icoBlue); err != nil {
				tray.Logf("自检 SetIcon 失败：%v", err)
			} else {
				tray.Logf("自检 SetIcon 成功")
			}
			tray.ShowBalloon("自检通知", "这是一条 BalloonWarn 级别通知", tray.BalloonWarn)
			tray.Logf("自检完成")
		}()
	}

	err = tray.Run(tray.Options{
		Icon:    icoBlue,
		Tooltip: "hytray demo · 右键出菜单",
		Style:   menuStyle,
		Theme:   tray.ThemeAuto, // 跟随系统明暗：深色系统下用深色菜单
		Menu: func() []tray.MenuItem {
			if glass && !glassWithSub {
				return demoMenuFlat(&on, &pick)
			}
			return demoMenu(&on, &pick)
		},
		OnMenu: func(id int) {
			tray.Logf("OnMenu 收到 id=%d", id)
			switch id {
			case idToggle:
				// label 显示「点击后会变成什么」：运行中显示「关」，已停止显示「开」。
				// 所以点击时 on 即将取反 —— 动作就是切换前的 label，切换后 label 反过来。
				act, next := "关", "已停止"
				if !on { // 切换前是「关」状态 ⇒ 这次动作是「开」
					act, next = "开", "运行中"
				}
				on = !on
				tray.SetTooltip(fmt.Sprintf("hytray demo · 开关=%v", on))
				// tooltip 在 GNOME AppIndicator 里不显示，菜单点完就收起 ⇒ 不弹通知等于没反应。
				// ★ 通知只讲「刚点了什么 + 顶部变成什么」，不描述菜单 label
				// （label 此时已翻成相反值，宿主还缓存着旧快照，对着看就像"反了"）。
				tray.ShowBalloon("已切到「"+act+"」", "顶部状态现在是「"+next+"」", tray.BalloonInfo)
			case idA:
				pick = "A"
				tray.ShowBalloon("选了 A", "选项 A 已勾选，选项 B 已取消——下次右键子菜单能看到", tray.BalloonInfo)
			case idB:
				pick = "B"
				tray.ShowBalloon("选了 B", "选项 B 已勾选，选项 A 已取消——下次右键子菜单能看到", tray.BalloonInfo)
			case idDeep:
				tray.Logf("点了深层项")
			case idIcon:
				// 运行时换图标：三张 ico 依次轮换（蓝 → 白 → 黑 → 蓝）。
				iconIndex = (iconIndex + 1) % len(allIcons)
				ico := allIcons[iconIndex]
				name := iconNames[iconIndex]
				if err := tray.SetIcon(ico); err != nil {
					tray.Logf("SetIcon 失败：%v", err)
					tray.ShowBalloon("换图标失败", err.Error(), tray.BalloonWarn)
				} else {
					// 通知立即发：ShowBalloon 已用 replacesID 替换上一条，屏幕只留最新，
					// 连点也不会积压成「滞后一个操作」的历史队列。
					tray.ShowBalloon("图标换好了", "现在是"+name+"——看顶栏托盘图标", tray.BalloonInfo)
				}
			case idWarn:
				tray.ShowBalloon("测试警告", "这是一条 BalloonWarn 级别的通知", tray.BalloonWarn)
			case idStyle:
				// 运行时切样式（下次右键生效）：一份 demo 就能对比两种观感。
				glass = !glass
				if glass {
					tray.SetStyle(tray.StyleGlass)
				} else {
					tray.SetStyle(tray.StyleNative)
				}
				tray.Logf("样式已切到 %v（glass=%v）", map[bool]string{true: "玻璃", false: "原生"}[glass], glass)
			case idQuit:
				tray.Logf("用户点退出")
				tray.Quit()
			}
		},
		OnOpen: func() { tray.Logf("左键：demo 没有主界面，只记一条") },
		OnReady: func() {
			if th.Allow() {
				tray.ShowBalloon("hytray demo 已就绪",
					"右键出菜单；图标找不到就点 ^ 展开", tray.BalloonInfo)
			} else {
				tray.Logf("「已就绪」通知已节流（24h 内弹过）")
			}
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "托盘退出：%v\n", err)
		os.Exit(1)
	}
	fmt.Println("已退出")
}

// demoMenu 每次右键重新求值（契约 C-1）—— 所以开关与勾选态是实时的。
func demoMenu(on *bool, pick *string) []tray.MenuItem {
	state, dot := "已停止", tray.DotIdle
	if *on {
		state, dot = "运行中 · demo", tray.DotRun
	}
	// 玻璃菜单自绘仅 Windows 支持；Linux 下点了没观感变化（降级原生），
	// 留着只会误导 ⇒ 非 Windows 不放这一项（主人 2026-12-10 定）。
	style := []tray.MenuItem{}
	if runtime.GOOS == "windows" {
		style = append(style, tray.MenuItem{ID: idStyle, Label: "切换为玻璃菜单"})
	}
	return append([]tray.MenuItem{
		{ID: idStatus, Label: state, Disabled: true, Dot: dot},
		{Separator: true},
		// 用「开/关」文字切换而非对勾：对勾是「选中态」语义，点一次取消一次，
		// 但菜单收起后看不出来；文字直接陈述当前状态，一眼就懂。
		{ID: idToggle, Label: onOffLabel(!*on)},
		{ID: idIcon, Label: "换图标"},
		{ID: idWarn, Label: "弹一条警告通知"},
	}, append(style, []tray.MenuItem{
		{Label: "子菜单示例", Children: []tray.MenuItem{
			{ID: idA, Label: "选项 A", Checked: *pick == "A"},
			{ID: idB, Label: "选项 B", Checked: *pick == "B"},
			{Separator: true},
			{Label: "更深一层", Children: []tray.MenuItem{
				{ID: idDeep, Label: "深层项（验证多层递归）"},
			}},
		}},
		{Separator: true},
		{ID: idQuit, Label: "退出"},
	}...)...)
}

// onOffLabel 把「点击后的目标状态」转成菜单文字（开 / 关）。
// 菜单项显示的是「点它会变成什么」，不是当前状态：
// 运行中显示「关」（点它关闭），已停止显示「开」（点它开启）。
func onOffLabel(on bool) string {
	if on {
		return "开"
	}
	return "关"
}

// demoMenuFlat 给玻璃样式用的扁平菜单：无子菜单（自绘引擎不支持）、无快捷键列。
func demoMenuFlat(on *bool, pick *string) []tray.MenuItem {
	state, dot := "已停止", tray.DotIdle
	if *on {
		state, dot = "运行中 · demo", tray.DotRun
	}
	return []tray.MenuItem{
		{ID: idStatus, Label: state, Disabled: true, Dot: dot},
		{Separator: true},
		{ID: idToggle, Label: onOffLabel(!*on)},
		{ID: idA, Label: "选项 A", Checked: *pick == "A"},
		{ID: idB, Label: "选项 B", Checked: *pick == "B"},
		{ID: idDeep, Label: "警告状态（不可点）", Disabled: true, Dot: tray.DotWarn},
		{Separator: true},
		{ID: idWarn, Label: "弹一条警告通知"},
		{ID: idStyle, Label: "切换为原生菜单"},
		{Separator: true},
		{ID: idQuit, Label: "退出"},
	}
}

// ── 自证通道的辅助函数 ────────────────────────────────────────────────────

// styleLabel 样式名（打印用）。
func styleLabel(glass bool) string {
	if glass {
		return "玻璃"
	}
	return "原生"
}

// stateLabel 状态名（打印用）。
func stateLabel(on bool) string {
	if on {
		return "运行中"
	}
	return "已停止"
}

// printMenuTree 把菜单树打成缩进结构，对齐 hymuse-cli tray --menu-print 的格式。
//
// 为什么要有：菜单项「该不该出现」这类问题，肉眼看托盘只能看到当前那一份；
// 打印出来才能把不同状态并排对比，也能直接贴进 issue。
func printMenuTree(items []tray.MenuItem) { printMenuAt(items, "  ") }

func printMenuAt(items []tray.MenuItem, indent string) {
	for _, it := range items {
		if it.Separator {
			fmt.Println(indent + "──────")
			continue
		}
		flag := ""
		if it.Disabled {
			flag += " [禁用]"
		}
		if it.Checked {
			flag += " [勾选]"
		}
		if it.Dot != tray.DotNone {
			flag += fmt.Sprintf(" [点:%d]", it.Dot)
		}
		if it.Accel != "" {
			flag += " [" + it.Accel + "]"
		}
		fmt.Printf("%s%-30s%s\n", indent, it.Label, flag)
		if len(it.Children) > 0 {
			printMenuAt(it.Children, indent+"  ")
		}
	}
}

// sampleMenu 菜单形态全集：一次看全「状态点 / 禁用 / 勾选 / 快捷键 / 子菜单 / 深层嵌套」。
//
// 只在 --menu-preview 不带 --real 时用。真实菜单永远只有当前状态该有的那几项，
// 想验收「各种形态长什么样」就得造一份样本 —— 这也是 hymuse-cli 的做法。
//
// ★ 含子菜单 ⇒ 玻璃样式下会整份降级为原生（契约 §2.4），正好顺带验证降级逻辑。
func sampleMenu() []tray.MenuItem {
	return []tray.MenuItem{
		{ID: 1, Label: "状态行 · 运行中", Disabled: true, Dot: tray.DotRun},
		{Separator: true},
		{ID: 2, Label: "普通可点项"},
		{ID: 3, Label: "禁用项", Disabled: true},
		{ID: 4, Label: "勾选项", Checked: true},
		{ID: 5, Label: "带快捷键", Accel: "Ctrl+Alt+S"},
		{Separator: true},
		{Label: "子菜单示例", Children: []tray.MenuItem{
			{ID: 51, Label: "选项 A", Checked: true},
			{ID: 52, Label: "选项 B"},
			{Separator: true},
			{Label: "更深一层", Children: []tray.MenuItem{
				{ID: 511, Label: "深层项（验证多层递归）"},
			}},
		}},
		{Separator: true},
		{ID: 6, Label: "警告状态", Disabled: true, Dot: tray.DotWarn},
		{ID: 7, Label: "已停止状态", Disabled: true, Dot: tray.DotIdle},
	}
}
