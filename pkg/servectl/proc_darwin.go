//go:build darwin

package servectl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// 本文件是 servectl 的 darwin 原语层：launchd（user agent）+ lsof + ps + 信号。
// 平台无关的流程编排在 servectl.go，原语契约见那里的包注释。
//
// 与 Windows / Linux 的对应关系：
//
//	计划任务（schtasks）        → launchd user agent（launchctl）
//	systemd --user unit         → launchd user agent（launchctl）
//	netstat + tasklist          → lsof -t + ps -o comm=
//	taskkill / systemctl stop   → launchctl bootout（★ 不是 stop，见下）
//	taskkill / SIGTERM→SIGKILL  → SIGTERM → 200ms → SIGKILL
//
// ★★ launchd 的核心陷阱：KeepAlive。
//
// 计划任务 plist 若写了 KeepAlive=true，`launchctl stop <label>` 会被 launchd
// **立刻重新拉起** —— 与 Windows `schtasks /end` 只结包装层同源，但更糟：
// Windows 是「没停干净」，launchd 是「杀了立刻复活」，Stop() 会陷入
// 「杀→复活→端口不放开→3 秒后报错」的循环。
//
// 所以 endTasks 用 `bootout`（把 job 从域里卸载）而不是 `stop`：
//   - bootout 之后 KeepAlive 也救不回来，端口才能真正放开
//   - 代价是 job 不再注册，重新启动必须走 `bootstrap`（见 runTask 的双路逻辑）
//
// ⚠️ launchctl 的 user 域是 `gui/<uid>`。从图形会话起的托盘天然可用；从 SSH
// 或 root 起的进程访问不到 GUI 域，`launchctl print` 会报 "Could not find domain"
// —— 与 Linux `systemctl --user` 缺 XDG_RUNTIME_DIR 同源。错误经 trimOut 透给
// 调用方，别在这里吞掉。
//
// ⚠️ 本文件按 macOS 真实命令行为编写，但**未经真机验证**（开发机是 Windows）。
// 交叉编译只能保证类型与契约正确，launchctl 的时序与权限行为必须真机复核。
// 验证清单见 pkg/servectl/README 或对应 issue。

// guiDomain 当前用户的 launchd GUI 域（`gui/501`）。
func guiDomain() string {
	return "gui/" + strconv.Itoa(os.Getuid())
}

// launchLabel 归一化 launchd label：launchd 不用后缀（不像 systemd 要 .service），
// 但调用方可能误传 `hymuse-server.plist`，这里容错去掉。
func launchLabel(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), ".plist")
}

// plistPath 在标准位置找 job 的 plist：`~/Library/LaunchAgents/<label>.plist`。
// 找不到返回空串 —— 调用方据此报「无法 bootstrap」，而不是猜一个路径。
func plistPath(label string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	p := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// portOwnerPID 找出监听服务端口的 PID。
//
// `lsof -t` 只输出 PID（一列），比解析 `-F` 字段或默认表格简单得多。
// 多个 PID（fork 的服务）取第一个 —— 与 Stop() 的「点杀 + 兜底」语义一致，
// 剩下的交给 killByImage。
var portOwnerPID = func() (uint32, error) {
	port := Port()
	out, err := exec.Command("lsof", "-nP", "-iTCP:"+port, "-sTCP:LISTEN", "-t").Output()
	if err != nil {
		// lsof 无匹配时退出码 1 且无输出，这是「端口没人听」的正常情形，
		// 不是命令失败 —— 但 Running() 已经先判过一次，走到这里说明是真异常。
		return 0, fmt.Errorf("lsof 查不到监听 %s 的进程：%w", port, err)
	}
	if pid, ok := scanLsofPID(string(out)); ok {
		return pid, nil
	}
	return 0, errors.New("lsof 输出里没有可用 PID")
}

// scanLsofPID 解析 `lsof -t` 的输出：每行一个 PID（无表头、无列名）。
// 抽成纯函数是为了能用真实样本单测 —— 与 Linux 侧 scanSS 同思路。
func scanLsofPID(out string) (uint32, bool) {
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		pid, err := strconv.ParseUint(s, 10, 32)
		if err != nil || pid == 0 {
			continue
		}
		return uint32(pid), true
	}
	return 0, false
}

// imageByPID 查进程镜像名。
//
// macOS 的 `ps -o comm=` 给的是**完整可执行路径**（不是 Linux 的 15 字节截断名），
// 取 basename 才能与配置里的镜像名比对。
var imageByPID = func(pid uint32) (string, error) {
	out, err := exec.Command("ps", "-p", strconv.FormatUint(uint64(pid), 10), "-o", "comm=").Output()
	if err != nil {
		return "", fmt.Errorf("ps 查不到 PID %d：%w", pid, err)
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return "", fmt.Errorf("PID %d 的 comm 为空", pid)
	}
	return filepath.Base(raw), nil
}

// taskInstalled job 是否已注册（`launchctl print <domain>/<label>` 对不存在的 job 返回非零）。
var taskInstalled = func(name string) bool {
	label := launchLabel(name)
	if label == "" {
		return false
	}
	return exec.Command("launchctl", "print", guiDomain()+"/"+label).Run() == nil
}

// runTask 拉起 job，双路：
//
//	① 已注册（Stop 之前 / 从没 bootout 过）→ `kickstart -k` 先杀再启，幂等
//	② 未注册（被 Stop 的 bootout 卸载过）→ 从 ~/Library/LaunchAgents 里 bootstrap 回来
//
// ② 是 ① 的必要补充：bootout 是「卸载」，不 bootstrap 就永远启不来。
// 找不到 plist 时报错而不是静默失败 —— 调用方需要知道「这个 job 没装」。
var runTask = func(name string) error {
	label := launchLabel(name)
	if label == "" {
		return errors.New("未配置任务名（HYTRAY_TASK_RESIDENT / HYTRAY_TASK_DEV）")
	}
	domain := guiDomain()

	if exec.Command("launchctl", "print", domain+"/"+label).Run() == nil {
		if out, err := exec.Command("launchctl", "kickstart", "-k", domain+"/"+label).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl kickstart %s 失败：%v（%s）", label, err, trimOut(out))
		}
		return nil
	}

	plist := plistPath(label)
	if plist == "" {
		return fmt.Errorf("找不到 %s.plist（应在 ~/Library/LaunchAgents/），无法注册 launchd job", label)
	}
	if out, err := exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap %s 失败：%v（%s）", plist, err, trimOut(out))
	}
	return nil
}

// endTasks 卸载 job（尽力，没注册是常态）。
//
// ★ 用 bootout 不用 stop：stop 对 KeepAlive=true 的 job 会被立刻拉起，
// Stop() 的「等端口放开」循环就永远等不到。代价见文件头注释。
var endTasks = func(names ...string) {
	domain := guiDomain()
	for _, n := range names {
		label := launchLabel(n)
		if label == "" {
			continue
		}
		_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
	}
}

// killByImage 按镜像名杀（`pkill -x` 精确匹配进程名，不含路径）。
// 与 Linux 侧对称：先 normImage 归一化，避免调用方按 Windows 习惯传 `.exe`。
var killByImage = func(image string) {
	n := normImage(image)
	if n == "" {
		return
	}
	_ = exec.Command("pkill", "-x", n).Run()
}

// killPID 按 PID 杀。
var killPID = func(pid uint32) { terminate(int(pid)) }

// killHelpers 按「命令行含配置关键字」杀掉本项目的 air 与 node（vite watch）。
// ⛔ 与 Linux 侧同纪律：只按命令行全匹配会连托盘自己（`hymuse-cli tray`）一起杀，
// 所以镜像名必须同时是 air / node 才动手。
//
// 实现用一次 `ps -axo pid=,comm=,command=` 全量拿，在 Go 侧过滤 —— 比逐进程起子进程
// 快一个数量级，且避免 macOS 上 pgrep 的正则/字面量歧义。
var killHelpers = func() {
	match := current().HelperMatch
	if match == "" {
		return
	}
	out, err := exec.Command("ps", "-axo", "pid=,comm=,command=").Output()
	if err != nil {
		return
	}
	for _, pid := range scanHelperPIDs(string(out), match, os.Getpid()) {
		terminate(pid)
	}
}

// scanHelperPIDs 从 `ps -axo pid=,comm=,command=` 的全量输出里挑出该杀的 PID。
// 抽成纯函数是为了能用真实样本单测「只命中 air/node + 命令行含关键字」这条纪律。
//
// ⚠️ comm 若含空格会错位 —— 错位后 isHelperName 判 false 而跳过，
// 失败方向是「漏杀」而非「误杀」，可接受（macOS 的可执行路径极少含空格）。
func scanHelperPIDs(out, match string, self int) []int {
	var pids []int
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// 行形如：`  1234 /usr/local/bin/air air -c .air.toml`
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		comm := filepath.Base(f[1])
		if !isHelperName(comm) {
			continue
		}
		cmdline := strings.Join(f[2:], " ")
		if strings.Contains(cmdline, match) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// isHelperName 热重载工具白名单：只有 air / node 才允许被 helper 查杀命中。
// 与 Linux 侧同名同语义（两文件 build tag 互斥，不会重复定义）。
func isHelperName(s string) bool {
	n := normImage(s)
	return n == "air" || n == "node"
}

// terminate 先 SIGTERM 给进程收尾机会（air 会自己清理子进程），
// 200ms 后还在就 SIGKILL。与 Linux 侧一致。
func terminate(pid int) {
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return
	}
	for i := 0; i < 4; i++ {
		time.Sleep(50 * time.Millisecond)
		if syscall.Kill(pid, 0) != nil {
			return
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}
