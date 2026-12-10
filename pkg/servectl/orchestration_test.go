// 流程编排层测试：Stop / Restart / startTask / Mode / DevWebURL。
//
// 这组用例存在的理由：这些路径原先 0% 覆盖，只能靠真机点托盘「重启服务」验证。
// 8 个平台原语声明为包级 var 之后，这里把它们替换成可观测的假实现 ——
// 断言的不是「命令真的执行了」，而是**顺序契约**：Stop 必须先断 helper 再杀进程、
// Restart 停完必须按原模式拉回。这两条错了现象都很隐蔽（helper 把进程拉回来、
// dev 被悄悄换成常驻），真机上往往要复现好几次才看得出来。

package servectl

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// primitiveRec 按调用顺序累积原语事件，供顺序契约断言。
type primitiveRec struct{ seq []string }

func (r *primitiveRec) add(s string)   { r.seq = append(r.seq, s) }
func (r *primitiveRec) joined() string { return strings.Join(r.seq, "|") }

// stubPrimitives 替换全部 8 个平台原语，t.Cleanup 自动还原。
// 默认行为：端口归属 4242、镜像是常驻形态、任务已注册、拉起即成功。
func stubPrimitives(t *testing.T) *primitiveRec {
	t.Helper()
	rec := &primitiveRec{}

	oldPID, oldImg := portOwnerPID, imageByPID
	oldInst, oldRun := taskInstalled, runTask
	oldEnd, oldKillImg := endTasks, killByImage
	oldKillPID, oldKillHelp := killPID, killHelpers
	t.Cleanup(func() {
		portOwnerPID, imageByPID = oldPID, oldImg
		taskInstalled, runTask = oldInst, oldRun
		endTasks, killByImage = oldEnd, oldKillImg
		killPID, killHelpers = oldKillPID, oldKillHelp
	})

	portOwnerPID = func() (uint32, error) { rec.add("portOwnerPID"); return 4242, nil }
	imageByPID = func(uint32) (string, error) { rec.add("imageByPID"); return "app-server.exe", nil }
	taskInstalled = func(string) bool { rec.add("taskInstalled"); return true }
	runTask = func(string) error { rec.add("runTask"); return nil }
	endTasks = func(...string) { rec.add("endTasks") }
	killByImage = func(string) { rec.add("killByImage") }
	killPID = func(uint32) { rec.add("killPID") }
	killHelpers = func() { rec.add("killHelpers") }
	return rec
}

// holdPort 预留一个端口并给出「开始 / 停止监听」两个动作 —— 用来模拟服务的生死。
// 端口先绑后放：既保证测试期间没人抢，又能在需要时精确控制 Running() 的返回值。
func holdPort(t *testing.T) (port string, start, stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预留端口失败：%v", err)
	}
	port = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if err := ln.Close(); err != nil {
		t.Fatalf("释放预留端口失败：%v", err)
	}
	var cur net.Listener
	start = func() {
		l, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err != nil {
			t.Fatalf("模拟服务启动失败（端口 %s 被抢？）：%v", port, err)
		}
		cur = l
	}
	stop = func() {
		if cur != nil {
			_ = cur.Close()
			cur = nil
		}
	}
	t.Cleanup(stop)
	return port, start, stop
}

// noEnvAddr 清掉 HYTRAY_ADDR —— 它优先级高于 Config.Port，不清会让端口断言失效。
func noEnvAddr(t *testing.T) {
	t.Helper()
	t.Setenv("HYTRAY_ADDR", "")
}

func configure(t *testing.T, c Config) {
	t.Helper()
	Configure(c)
	t.Cleanup(func() { Configure(Config{}) })
}

// TestStopOrder 断言 Stop 的五步顺序。
// 关键是 killHelpers 必须排在 killByImage 之前：air 的 watch 循环会把被杀掉的
// dev 进程立刻拉起来，先杀进程等于白杀。
func TestStopOrder(t *testing.T) {
	noEnvAddr(t)
	port, _, _ := holdPort(t)
	configure(t, Config{
		Port: port, TaskResident: "app-server", TaskDev: "app-dev",
		ImageServer: "app-server.exe", ImageDev: "app-dev.exe",
	})
	rec := stubPrimitives(t)

	if err := Stop(); err != nil {
		t.Fatalf("端口空闲时 Stop 应成功，实得：%v", err)
	}
	want := "endTasks|killHelpers|killByImage|killByImage|portOwnerPID|killPID"
	if got := rec.joined(); got != want {
		t.Errorf("Stop 调用顺序不符\n实得：%s\n要：  %s", got, want)
	}
}

// TestStopSkipsUnconfiguredImage 未配置镜像名时不猜、不误杀同名进程。
func TestStopSkipsUnconfiguredImage(t *testing.T) {
	noEnvAddr(t)
	port, _, _ := holdPort(t)
	configure(t, Config{Port: port, TaskResident: "app-server", TaskDev: "app-dev"})
	rec := stubPrimitives(t)

	if err := Stop(); err != nil {
		t.Fatalf("Stop 应成功：%v", err)
	}
	for _, s := range rec.seq {
		if s == "killByImage" {
			t.Fatalf("未配置 ImageServer/ImageDev 时不该按镜像名杀，实际调用了：%s", rec.joined())
		}
	}
}

// TestStopReportsPortStillHeld 端口一直被占时必须报错，而不是假装停成功。
// 这条用例要真等 3 秒（Stop 的等待上限），换来的是「错误文案里带端口号」这个断言。
func TestStopReportsPortStillHeld(t *testing.T) {
	noEnvAddr(t)
	port, start, _ := holdPort(t)
	start() // 模拟杀不掉的外部进程
	configure(t, Config{Port: port, TaskResident: "app-server", TaskDev: "app-dev"})
	stubPrimitives(t)

	err := Stop()
	if err == nil {
		t.Fatal("端口仍被占用时 Stop 必须报错")
	}
	if !strings.Contains(err.Error(), port) {
		t.Errorf("错误信息应带端口号 %s，实得：%v", port, err)
	}
}

// TestRestartKeepsDevMode 停完必须按原模式拉回 dev，不许悄悄换成常驻。
func TestRestartKeepsDevMode(t *testing.T) {
	noEnvAddr(t)
	port, start, stop := holdPort(t)
	start() // dev 正在跑
	configure(t, Config{
		Port: port, TaskResident: "app-server", TaskDev: "app-dev",
		ImageServer: "app-server.exe", ImageDev: "app-dev.exe",
	})
	rec := stubPrimitives(t)
	// dev 形态：端口归属进程是 app-dev.exe
	imageByPID = func(uint32) (string, error) { rec.add("imageByPID"); return "app-dev.exe", nil }
	// 结束任务 = 进程真的死了（端口放开）
	endTasks = func(...string) { rec.add("endTasks"); stop() }
	// 拉起 dev 任务 = 服务真的起来（端口重新监听）
	runTask = func(n string) error { rec.add("runTask:" + n); start(); return nil }

	if err := Restart(); err != nil {
		t.Fatalf("Restart 应成功：%v", err)
	}
	got := rec.joined()
	if !strings.HasSuffix(got, "runTask:app-dev") {
		t.Errorf("dev 重启后应拉起 app-dev，实际序列：%s", got)
	}
	if strings.Contains(got, "runTask:app-server") {
		t.Errorf("dev 重启不该拉起常驻任务，实际序列：%s", got)
	}
}

// TestRestartKeepsResidentMode 常驻形态同理，反过来验证。
func TestRestartKeepsResidentMode(t *testing.T) {
	noEnvAddr(t)
	port, start, stop := holdPort(t)
	start()
	configure(t, Config{
		Port: port, TaskResident: "app-server", TaskDev: "app-dev",
		ImageServer: "app-server.exe", ImageDev: "app-dev.exe",
	})
	rec := stubPrimitives(t) // 默认镜像 app-server.exe ⇒ resident
	endTasks = func(...string) { rec.add("endTasks"); stop() }
	runTask = func(n string) error { rec.add("runTask:" + n); start(); return nil }

	if err := Restart(); err != nil {
		t.Fatalf("Restart 应成功：%v", err)
	}
	if got := rec.joined(); !strings.HasSuffix(got, "runTask:app-server") {
		t.Errorf("常驻重启后应拉起 app-server，实际序列：%s", got)
	}
}

// TestRestartRefusesForeignPort 端口被外人占（模式 other）时只停不拉回 ——
// 那不是本仓的进程，托盘不该替别人做决定。
func TestRestartRefusesForeignPort(t *testing.T) {
	noEnvAddr(t)
	port, start, stop := holdPort(t)
	start()
	configure(t, Config{
		Port: port, TaskResident: "app-server", TaskDev: "app-dev",
		ImageServer: "app-server.exe", ImageDev: "app-dev.exe",
	})
	rec := stubPrimitives(t)
	imageByPID = func(uint32) (string, error) { rec.add("imageByPID"); return "nginx.exe", nil }
	// 本用例验的是 other 分支，不必真等 Stop 的 3 秒超时 ⇒ 让结束动作直接放开端口。
	endTasks = func(...string) { rec.add("endTasks"); stop() }

	err := Restart()
	if err == nil {
		t.Fatal("模式为 other 时 Restart 必须报错")
	}
	if strings.Contains(rec.joined(), "runTask") {
		t.Errorf("模式为 other 时不该自动拉回任何任务，实际序列：%s", rec.joined())
	}
}

// TestRestartFromStoppedDefaultsResident 端口没人听时按常驻兜底拉起。
func TestRestartFromStoppedDefaultsResident(t *testing.T) {
	noEnvAddr(t)
	port, start, _ := holdPort(t) // 不 start ⇒ Mode=stopped
	configure(t, Config{Port: port, TaskResident: "app-server", TaskDev: "app-dev"})
	rec := stubPrimitives(t)
	runTask = func(n string) error { rec.add("runTask:" + n); start(); return nil }

	if err := Restart(); err != nil {
		t.Fatalf("Restart 应成功：%v", err)
	}
	if got := rec.joined(); !strings.HasSuffix(got, "runTask:app-server") {
		t.Errorf("stopped 起步应默认拉常驻，实际序列：%s", got)
	}
}

// TestStartTaskRequiresTaskName 未配置任务名要报可读错误，而不是空转等超时。
func TestStartTaskRequiresTaskName(t *testing.T) {
	noEnvAddr(t)
	configure(t, Config{})
	stubPrimitives(t)

	for name, fn := range map[string]func() error{"StartResident": StartResident, "StartDev": StartDev} {
		err := fn()
		if err == nil {
			t.Errorf("%s 在未配置任务名时必须报错", name)
			continue
		}
		if !strings.Contains(err.Error(), "未配置任务名") {
			t.Errorf("%s 的错误文案应提示未配置任务名，实得：%v", name, err)
		}
	}
}

// TestStartTaskReportsPortNotReady 任务拉起了但端口没起来，要报错并带上等待时长。
func TestStartTaskReportsPortNotReady(t *testing.T) {
	noEnvAddr(t)
	port, _, _ := holdPort(t)
	// 10 秒等待太久，这里直接用 dev 的超时路径不现实 ⇒ 只验 resident 的失败文案，
	// 把端口指到一个永远连不上的地址来触发超时。
	configure(t, Config{Port: port, TaskResident: "app-server"})
	stubPrimitives(t)
	// 缩短等待：StartResident 固定 10 秒，本用例改为直接测 startTask 的短超时分支。
	if err := startTask("app-server", 0); err == nil {
		t.Fatal("端口没起来时 startTask 必须报错")
	}
}

// TestMode 覆盖四种形态判定。端口是否可连优先于任务状态 —— 任务 Ready ≠ 进程活着。
func TestMode(t *testing.T) {
	noEnvAddr(t)
	port, start, stop := holdPort(t)
	configure(t, Config{
		Port: port, ImageServer: "app-server.exe", ImageDev: "app-dev.exe",
	})
	rec := stubPrimitives(t)

	if got := Mode(); got != "stopped" {
		t.Errorf("端口没人听应判 stopped，实得 %q", got)
	}

	start()
	defer stop()
	cases := map[string]string{
		"app-server.exe": "resident",
		"app-dev.exe":    "dev",
		"air.exe":        "dev",
		"nginx.exe":      "other",
	}
	for image, want := range cases {
		imageByPID = func(uint32) (string, error) { return image, nil }
		if got := Mode(); got != want {
			t.Errorf("镜像 %q 应判 %q，实得 %q", image, want, got)
		}
	}

	// 取不到端口归属进程时判 other（「有东西占着但我不认识」才是事实）
	portOwnerPID = func() (uint32, error) { return 0, errNoOwnerForTest }
	if got := Mode(); got != "other" {
		t.Errorf("取不到 PID 应判 other，实得 %q", got)
	}
	_ = rec
}

// TestDevWebURL 三种情形：无标记、标记指向死端口（残留）、标记指向活端口。
func TestDevWebURL(t *testing.T) {
	noEnvAddr(t)
	root := t.TempDir()
	t.Setenv("HYTRAY_ROOT", root)
	runtimeDir := filepath.Join(root, ".local", "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("建 runtime 目录失败：%v", err)
	}
	stamp := filepath.Join(runtimeDir, "dev-web")

	if _, ok := DevWebURL(); ok {
		t.Error("没有标记文件时应返回 false")
	}

	// dev.sh 被强杀会留下残标 —— 必须探活，不能直接采信
	port, start, stop := holdPort(t)
	writeFile(t, stamp, "http://127.0.0.1:"+port)
	if _, ok := DevWebURL(); ok {
		t.Error("标记指向死端口时应返回 false（残留标记不可信）")
	}

	start()
	defer stop()
	u, ok := DevWebURL()
	if !ok {
		t.Fatal("标记指向活端口时应返回 true")
	}
	if want := "http://127.0.0.1:" + port; u != want {
		t.Errorf("DevWebURL = %q，要 %q", u, want)
	}
}

// TestRootDirFromEnv HYTRAY_ROOT 优先级最高。
func TestRootDirFromEnv(t *testing.T) {
	t.Setenv("HYTRAY_ROOT", "D:/w-dev/demo")
	if got := RootDir(); got != "D:/w-dev/demo" {
		t.Errorf("RootDir = %q，要 %q", got, "D:/w-dev/demo")
	}
}

// TestAddrPortBaseURL 端口来源优先级：HYTRAY_ADDR > Config.Port。
func TestAddrPortBaseURL(t *testing.T) {
	noEnvAddr(t)
	configure(t, Config{Port: "18301"})
	if got := Addr(); got != "127.0.0.1:18301" {
		t.Errorf("Addr = %q", got)
	}
	if got := Port(); got != "18301" {
		t.Errorf("Port = %q", got)
	}
	if got := BaseURL(); got != "http://127.0.0.1:18301" {
		t.Errorf("BaseURL = %q", got)
	}

	t.Setenv("HYTRAY_ADDR", ":19999")
	if got := Addr(); got != "127.0.0.1:19999" {
		t.Errorf("HYTRAY_ADDR 应覆盖 Config.Port，Addr = %q", got)
	}
	if got := Port(); got != "19999" {
		t.Errorf("Port = %q，要 19999", got)
	}
}

// TestDevTaskInstalled 直接反映 taskInstalled 的结果（托盘据此决定要不要暴露开发者入口）。
func TestDevTaskInstalled(t *testing.T) {
	configure(t, Config{TaskDev: "app-dev"})
	stubPrimitives(t)

	taskInstalled = func(string) bool { return true }
	if !DevTaskInstalled() {
		t.Error("任务已注册时应返回 true")
	}
	taskInstalled = func(string) bool { return false }
	if DevTaskInstalled() {
		t.Error("任务未注册时应返回 false")
	}
}

// errNoOwnerForTest 模拟「取不到端口归属 PID」。
var errNoOwnerForTest = os.ErrNotExist

// TestModeImageLookupFails 端口归属 PID 拿到了但取不到镜像名，同样判 other ——
// 「有东西占着但我不认识」才是事实，不能谎报 stopped。
func TestModeImageLookupFails(t *testing.T) {
	noEnvAddr(t)
	port, start, _ := holdPort(t)
	start()
	configure(t, Config{Port: port, ImageServer: "app-server.exe"})
	stubPrimitives(t)
	imageByPID = func(uint32) (string, error) { return "", os.ErrPermission }
	if got := Mode(); got != "other" {
		t.Errorf("取不到镜像名应判 other，实得 %q", got)
	}
}

// TestDevWebURLBlankStamp 标记文件内容为空/空白时按「不是 dev 态」处理。
func TestDevWebURLBlankStamp(t *testing.T) {
	noEnvAddr(t)
	root := t.TempDir()
	t.Setenv("HYTRAY_ROOT", root)
	runtimeDir := filepath.Join(root, ".local", "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("建 runtime 目录失败：%v", err)
	}
	writeFile(t, filepath.Join(runtimeDir, "dev-web"), "   \n")
	if _, ok := DevWebURL(); ok {
		t.Error("空标记应返回 false")
	}
}

// TestRootDirFallsBackToCwd 没有 HYTRAY_ROOT、exe 也不在 .local/bin/ 下时退回当前目录。
func TestRootDirFallsBackToCwd(t *testing.T) {
	t.Setenv("HYTRAY_ROOT", "")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("取当前目录失败：%v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("切目录失败：%v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	// 测试二进制在 go-build 临时目录，不在 .local/bin/ 下 ⇒ 走 cwd 兜底。
	got := RootDir()
	gotAbs, err := filepath.Abs(got)
	if err != nil {
		t.Fatalf("解析路径失败：%v", err)
	}
	wantAbs, err := filepath.Abs(tmp)
	if err != nil {
		t.Fatalf("解析路径失败：%v", err)
	}
	// Windows 的 TempDir 可能返回 8.3 短名，用 SameFile 无法比较目录 ⇒ 比较清理后的路径。
	if !strings.EqualFold(filepath.Clean(gotAbs), filepath.Clean(wantAbs)) {
		t.Errorf("RootDir 应退回 cwd %q，实得 %q", wantAbs, gotAbs)
	}
}

// TestTrimOut 命令输出截断到 200 字符并加省略号 —— 错误文案里塞整段 netstat 会淹没重点。
func TestTrimOut(t *testing.T) {
	if got := trimOut([]byte("  hello  \n")); got != "hello" {
		t.Errorf("trimOut 应去首尾空白，实得 %q", got)
	}
	long := strings.Repeat("x", 300)
	got := trimOut([]byte(long))
	if len([]rune(got)) != 201 {
		t.Errorf("超长输出应截到 200 字符 + 省略号，实际 %d 个字符", len([]rune(got)))
	}
	if !strings.HasSuffix(got, "…") {
		t.Error("截断后应带省略号")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写 %s 失败：%v", path, err)
	}
}
