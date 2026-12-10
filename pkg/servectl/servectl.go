// Package servectl 控制托盘所代表的常驻进程（任务 / 普通 exe / 端口占用），
// 提供运行态探测与启停。这里的 "service" 是业务语境的「常驻服务」，
// 不是 Windows Service 或 systemd 系统级 unit。
//
// 典型形态是两个任务（常驻 + dev）共用一个端口：任务名与镜像名由调用方注入，
// 库内不预设。「现在跑的是哪种」由该端口归属进程的镜像名判定，而不是任务状态
// （任务 Ready ≠ 进程还活着）。
//
// 本文件只放**平台无关**的探测与流程编排；系统原语按 build tag 分文件：
//
//	proc_windows.go  schtasks / taskkill / netstat / tasklist
//	proc_linux.go    systemd --user / ss / procfs（信号）
//	proc_other.go    其余平台全部返回「不支持」，只保证可编译
//
// 平台原语契约（每个 proc_<goos>.go 必须全部声明为**包级 var**）：
//
//	portOwnerPID  func() (uint32, error)  监听服务端口的进程 PID
//	imageByPID    func(pid uint32) (string, error)  进程镜像名（basename，不带路径）
//	taskInstalled func(name string) bool   任务 / user unit 是否已注册
//	runTask       func(name string) error  拉起任务 / user unit
//	endTasks      func(names ...string)    尽力结束（错误忽略，任务没在跑是常态）
//	killByImage   func(image string)       按镜像名杀（尽力）
//	killPID       func(pid uint32)         按 PID 杀（尽力）
//	killHelpers   func()                   按 Config.HelperMatch 杀 air / vite 残留（尽力）
//
// ★ 为什么是 var 不是 func：本文件的流程编排（Stop / Restart / startTask / Mode）
// 全部依赖这 8 个原语，而原语本身是子进程调用（schtasks / ss / taskkill），
// 单测里没法真跑。声明成包级 var 就有了替换点 —— 测试替换后能断言「Stop 先断
// helper 再杀进程」「Restart 停完按原模式拉回」这类顺序契约，而不必靠真机点托盘。
// 生产路径零变化：各平台文件在编译期赋值，调用方看到的仍是普通函数调用。
//
// ⚠️ 杀进程纪律：air / node 是**多项目共用**的镜像名，按 IM 全杀会连坐别的
// 项目的 dev。这里一律：端口归属按 PID 点杀；watch 残留按「命令行含 HelperMatch
// 关键字」匹配 —— 别的项目的 air 与 vite 不受影响。HelperMatch 为空时不启这条查杀。
package servectl

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config 服务控制的可配置项。零值 = 未配置，库内不预设任何项目专属默认值。
// 调用方托盘启动时按 HYTRAY_* 环境变量注入一次（见 Configure）。
//
// TaskResident / TaskDev 的**平台含义**：Windows 是计划任务名，Linux 是
// systemd user unit 名（如 `hymuse-server.service`，可省 `.service` 后缀），
// darwin 是 launchd user agent 的 label（如 `hymuse-server`，不带后缀）。
type Config struct {
	Port         string // 探活端口（真源 HYTRAY_ADDR，见 Addr）；空则探活 false、启停报错
	TaskResident string // 常驻任务 / user unit 名；空则 StartResident 报错
	TaskDev      string // dev 任务 / user unit 名；空则 StartDev 报错
	ImageServer  string // 常驻进程镜像名；空则 Mode 不识别常驻形态
	ImageDev     string // dev 进程镜像名；空则 Mode 不识别 dev 形态（air 仍认）
	HelperMatch  string // 杀 air/vite 残留的命令行关键字；空则不启 helper 查杀
}

var (
	cfgMu sync.RWMutex
	cfg   Config
)

// Configure 注入配置（整体替换）。托盘启动时按环境变量注入一次。
func Configure(c Config) {
	cfgMu.Lock()
	cfg = c
	cfgMu.Unlock()
}

// current 返回配置快照。零值保持零值——由各调用点按「未配置」语义处理。
func current() Config {
	cfgMu.RLock()
	c := cfg
	cfgMu.RUnlock()
	return c
}

// Addr 探活地址：固定回环（dial 0.0.0.0 各平台行为不一致），端口取 HYTRAY_ADDR。
func Addr() string {
	port := current().Port
	if listen := os.Getenv("HYTRAY_ADDR"); listen != "" {
		if _, p, err := net.SplitHostPort(listen); err == nil && p != "" {
			port = p
		}
	}
	return net.JoinHostPort("127.0.0.1", port)
}

// Port 当前监听端口（从 Addr 解析，永远是真实端口）。
func Port() string {
	if _, p, err := net.SplitHostPort(Addr()); err == nil && p != "" {
		return p
	}
	return current().Port
}

// TaskResident 常驻任务名。
func TaskResident() string { return current().TaskResident }

// TaskDev dev 任务名。
func TaskDev() string { return current().TaskDev }

// BaseURL 管理台根地址（托盘「打开面板」的兜底终点）。
func BaseURL() string { return "http://" + Addr() }

// Running 端口是否可连（300ms 超时）。判据用 TCP 而不是 HTTP：
// 服务刚起 handler 可能还没挂完，端口通了就算「起来了」。
func Running() bool {
	c, err := net.DialTimeout("tcp", Addr(), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// RootDir 仓库根（dev 标记文件 / 日志目录的基准）。
// 判定顺序：HYTRAY_ROOT 环境变量 → 可执行文件所在目录（托盘 exe 在 <根>/.local/bin/）
// → 当前工作目录（任务的 WorkingDirectory 就是仓库根）。
// ★ XDG 六类：bin 是六类之一，exe 必须落 .local/bin/；旧布局（exe 直接在 .local/）保留兼容。
func RootDir() string {
	if r := strings.TrimSpace(os.Getenv("HYTRAY_ROOT")); r != "" {
		return r
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if strings.EqualFold(filepath.Base(dir), "bin") &&
			strings.EqualFold(filepath.Base(filepath.Dir(dir)), ".local") {
			return filepath.Dir(filepath.Dir(dir))
		}
		if strings.EqualFold(filepath.Base(dir), ".local") {
			return filepath.Dir(dir)
		}
	}
	wd, _ := os.Getwd()
	return wd
}

// devWebFile dev 态标记文件名：`scripts/dev.sh` / `dev-resident.cmd` 起 HMR 后写入
// <根>/.local/runtime/dev-web，退出时删。默认 dev 模式（单端口，vite build --watch
// 写 dist）不写 —— 那种模式下服务端口上本来就是最新产物，直接开它即可。
//
// ★ 归 .local/runtime/ 不归 .local/ 根：XDG 分类里「运行时标记」属 runtime。
//
//	2026-12-08 迁移时两个写点（dev.sh / dev-resident.cmd）都改了，这里漏了 ——
//	后果是托盘 DevWebURL() 永远 false，状态行不显示 HMR 端口、点开也回落到服务端口。
const devWebFile = "dev-web"

// DevWebURL 返回 dev 态 HMR 前端地址（如 http://127.0.0.1:5174）；不是 dev 态就返回 false。
//
// ★必须探活：dev.sh 被强杀时标记文件会残留，直接采信就会把面板指到一个死端口。
func DevWebURL() (string, bool) {
	raw, err := os.ReadFile(filepath.Join(RootDir(), ".local", "runtime", devWebFile))
	if err != nil {
		return "", false
	}
	u := strings.TrimSpace(string(raw))
	if u == "" {
		return "", false
	}
	host := strings.TrimPrefix(strings.TrimPrefix(u, "http://"), "https://")
	if i := strings.Index(host, "/"); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		return "", false
	}
	c, err := net.DialTimeout("tcp", host, 300*time.Millisecond)
	if err != nil {
		return "", false
	}
	_ = c.Close()
	return u, true
}

// Mode 运行模式："resident"（常驻）/ "dev"（dev 热更新）/ "stopped" / "other"（端口被外人占）。
// 判据 = 服务端口归属进程的镜像名 —— 端口才是互斥点，任务名反而不准（任务 Ready ≠ 进程死了）。
func Mode() string {
	if !Running() {
		return "stopped"
	}
	pid, err := portOwnerPID()
	if err != nil {
		return "other"
	}
	image, err := imageByPID(pid)
	if err != nil {
		return "other"
	}
	return modeOfImage(image)
}

func modeOfImage(image string) string {
	c := current()
	img := normImage(image)
	switch {
	case c.ImageServer != "" && img == normImage(c.ImageServer):
		return "resident"
	case (c.ImageDev != "" && img == normImage(c.ImageDev)) || img == "air":
		return "dev"
	default:
		return "other"
	}
}

// normImage 归一化进程名：小写 + 去 `.exe` 后缀。
//
// Windows 的镜像名带 .exe、Linux 的进程名不带，而配置项由调用方按各平台注入
// （hymuse 在 Windows 注入 `hymuse-server.exe`）。比较时统一抹平，否则同一份配置
// 在 Linux 上永远认不出自己 —— Mode() 会恒 other、托盘状态行永远是「未知形态」。
func normImage(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".exe")
}

// Stop 停掉当前占用服务端口的实例（常驻或 dev）：
// 结束两个任务 → 杀匹配的 air / vite watch 残留 → 按配置的镜像名杀 →
// 按端口 PID 补杀 → 等端口放开（最多 3 秒）。
func Stop() error {
	// ① 结束任务：任务没在跑会报错，不算失败。两个都结束 —— 端口互斥，反正只有一个活着。
	endTasks(TaskResident(), TaskDev())
	// ② 先杀 helper（air 的 watch 循环会把被杀的 dev 进程再拉起来，必须先断源头）
	//    与 vite build --watch（不占端口、不是 air ⇒ 端口反杀漏它）。
	killHelpers()
	// ③ 按配置的镜像名杀：空值跳过（未配置就不猜，避免误杀同名进程）。
	c := current()
	if c.ImageServer != "" {
		killByImage(c.ImageServer)
	}
	if c.ImageDev != "" {
		killByImage(c.ImageDev)
	}
	// ④ 端口归属 PID 补杀（任务结束不可信的兜底）。
	if pid, err := portOwnerPID(); err == nil {
		killPID(pid)
	}
	// ⑤ 等端口真的放开，否则紧随的 Start 撞 bind 失败。
	for i := 0; i < 30; i++ {
		if !Running() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("服务仍在监听 %s —— 可能有别的实例（手动 go run？）", Addr())
}

// DevTaskInstalled 本机是否装了 dev 任务（TaskDev()）。
//
// 用途：托盘菜单据此决定要不要暴露「dev ↔ 常驻」这条**开发者入口** —— 交付 / 派生项目
// 的机器上没有这个任务，暴露出去只会让用户点出一个必然失败的菜单项。
// ⚠️ 调用方必须缓存结果：菜单构建路径不许碰 IO（子进程一个往返就能让右键卡住）。
func DevTaskInstalled() bool { return taskInstalled(TaskDev()) }

// StartResident 拉起常驻任务，等端口就绪（最多 10 秒）。
func StartResident() error { return startTask(TaskResident(), 10*time.Second) }

// StartDev 拉起 dev 任务，等端口就绪。
// dev 冷启动 = air 全量编译 + 起 vite watch，实测 10~40 秒 ⇒ 超时给足 90 秒。
func StartDev() error { return startTask(TaskDev(), 90*time.Second) }

func startTask(name string, wait time.Duration) error {
	if name == "" {
		return errors.New("未配置任务名（HYTRAY_TASK_RESIDENT / HYTRAY_TASK_DEV）")
	}
	if err := runTask(name); err != nil {
		return fmt.Errorf("拉起 %s 失败：%w", name, err)
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if Running() {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("已发起启动（%s），但 %v 内端口没起来", name, wait)
}

// Restart 重启**当前模式**：先记下模式再停，停完按原模式拉回（dev 停了还回 dev，别悄悄换轨）。
// 模式是 other（端口被外人占）时不自动拉回 —— 那不是本仓的进程，不该由托盘处置。
func Restart() error {
	mode := Mode()
	if mode == "stopped" {
		// 端口没人听也可能只是进程正在重启，照旧走 dev/resident 双选的兜底 = 常驻。
		mode = "resident"
	}
	if err := Stop(); err != nil {
		return err
	}
	switch mode {
	case "dev":
		return StartDev()
	case "resident":
		return StartResident()
	default:
		return fmt.Errorf("重启前端口被别的进程占着（模式 %s），已停止、未自动拉回", mode)
	}
}

func trimOut(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
