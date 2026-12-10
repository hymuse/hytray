//go:build linux

package servectl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// 本文件是 servectl 的 Linux 原语层：systemd --user + ss + procfs + 信号。
// 平台无关的流程编排在 servectl.go，原语契约见那里的包注释。
//
// 与 Windows 的对应关系：
//
//	计划任务（schtasks）      → systemd user unit（systemctl --user）
//	netstat + tasklist        → ss -ltnp + /proc/<pid>/{exe,comm}
//	taskkill                  → SIGTERM → 200ms → SIGKILL
//	PowerShell CIM 查命令行   → 读 /proc/<pid>/cmdline
//
// ⚠️ `systemctl --user` 依赖 XDG_RUNTIME_DIR（= /run/user/<uid>）。从图形会话 / 用户级
// unit 起的托盘天然有；从 SSH 或 root 起的进程没有 ⇒ 报「Failed to connect to bus」，
// 错误原文会经 trimOut 透给调用方，别在这里吞掉。
//
// ⚠️ 权限边界：`ss -ltnp` 只对**本用户**的 socket 显示 `pid=`；别人的进程看不到 ⇒
// portOwnerPID 返回错误 ⇒ Mode() 判 other。这与「端口被外人占」的语义一致，不算 bug。

// ssPID 从 ss 的 users:(("name",pid=1234,fd=7)) 里取 PID。
var ssPID = regexp.MustCompile(`pid=(\d+)`)

// portOwnerPID 找出监听服务端口的 PID。
// 优先 ss（iproute2，Ubuntu/Debian 标配）；没有 ss 才退 netstat（net-tools 需另装）。
var portOwnerPID = func() (uint32, error) {
	port := Port()
	if out, err := exec.Command("ss", "-ltnp").Output(); err == nil {
		if pid, ok := scanSS(string(out), port); ok {
			return pid, nil
		}
		return 0, fmt.Errorf("ss 里没有监听 %s 的进程（可能是别的用户的进程）", port)
	}
	out, err := exec.Command("netstat", "-ltnp").Output()
	if err != nil {
		return 0, fmt.Errorf("ss 与 netstat 都不可用：%w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		// 行形如：tcp 0 0 0.0.0.0:18301 0.0.0.0:* LISTEN 1234/hymuse-server
		if len(f) < 7 || f[5] != "LISTEN" {
			continue
		}
		if localPort(f[3]) != port {
			continue
		}
		if pid, err := strconv.ParseUint(f[6], 10, 32); err == nil && pid > 0 {
			return uint32(pid), nil
		}
	}
	return 0, errors.New("netstat 里没有监听 " + port + " 的行")
}

// scanSS 解析 `ss -ltnp` 输出：
//
//	LISTEN 0 4096 0.0.0.0:18301 0.0.0.0:* users:(("hymuse-server",pid=1234,fd=7))
func scanSS(out, port string) (uint32, bool) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "LISTEN" || localPort(f[3]) != port {
			continue
		}
		m := ssPID.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		pid, err := strconv.ParseUint(m[1], 10, 32)
		if err != nil || pid == 0 {
			continue
		}
		return uint32(pid), true
	}
	return 0, false
}

// localPort 取 `0.0.0.0:18301` / `[::]:18301` / `*:18301` 的端口部分。
func localPort(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i+1:]
	}
	return ""
}

// imageByPID 查进程镜像名。
// 优先 /proc/<pid>/exe 软链的 basename：comm 被内核截断到 15 字节，长名字会失真。
var imageByPID = func(pid uint32) (string, error) {
	base := "/proc/" + strconv.FormatUint(uint64(pid), 10)
	if target, err := os.Readlink(base + "/exe"); err == nil {
		name := filepath.Base(strings.TrimSuffix(target, " (deleted)"))
		if name != "" && name != "." && name != "/" {
			return name, nil
		}
	}
	raw, err := os.ReadFile(base + "/comm")
	if err != nil {
		return "", fmt.Errorf("读不到 PID %d 的进程名：%w", pid, err)
	}
	name := strings.TrimSpace(string(raw))
	if name == "" {
		return "", fmt.Errorf("PID %d 的 comm 为空", pid)
	}
	return name, nil
}

// unitName 补全 systemd unit 后缀。`hymuse-server` → `hymuse-server.service`。
func unitName(name string) string {
	if strings.Contains(name, ".") {
		return name
	}
	return name + ".service"
}

// taskInstalled user unit 是否已注册（`systemctl --user cat` 对不存在的 unit 返回非零）。
var taskInstalled = func(name string) bool {
	if name == "" {
		return false
	}
	return exec.Command("systemctl", "--user", "cat", unitName(name)).Run() == nil
}

// runTask 拉起 user unit（不等就绪，等待逻辑在 servectl.go 的 startTask）。
var runTask = func(name string) error {
	unit := unitName(name)
	if out, err := exec.Command("systemctl", "--user", "start", unit).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl --user start %s 失败：%v（%s）", unit, err, trimOut(out))
	}
	return nil
}

// endTasks 停止 user unit（尽力，没在跑是常态）。
var endTasks = func(names ...string) {
	for _, n := range names {
		if n == "" {
			continue
		}
		_ = exec.Command("systemctl", "--user", "stop", unitName(n)).Run()
	}
}

// killByImage 按镜像名杀（comm 或 exe 的 basename 匹配，忽略 .exe 后缀与大小写）。
var killByImage = func(image string) {
	want := normImage(image)
	if want == "" {
		return
	}
	killMatching(func(comm, exe, _ string) bool {
		return normImage(comm) == want || normImage(exe) == want
	})
}

// killPID 按 PID 杀。
var killPID = func(pid uint32) { terminate(int(pid)) }

// killHelpers 按「命令行含配置关键字」杀掉本项目的 air 与 node（vite watch）。
// ⛔ 只按命令行全匹配会连托盘自己一起杀 —— hymuse 的 HelperMatch 就是 "hymuse"，
// 而托盘的命令行是 `hymuse-cli tray`。所以镜像名必须同时是 air / node 才动手。
var killHelpers = func() {
	match := current().HelperMatch
	if match == "" {
		return
	}
	killMatching(func(comm, exe, cmdline string) bool {
		if !isHelperName(comm) && !isHelperName(exe) {
			return false
		}
		return strings.Contains(cmdline, match)
	})
}

// isHelperName 热重载工具白名单：只有 air / node 才允许被 helper 查杀命中。
// 与 Windows 侧 `Name='air.exe' or Name='node.exe'` 的过滤等价。
func isHelperName(s string) bool {
	n := normImage(s)
	return n == "air" || n == "node"
}

// killMatching 遍历 procfs，对命中谓词的进程发信号。跳过 pid ≤ 1 与自身。
// 读不到 /proc/<pid>/comm 的（别的用户的进程）直接跳过 —— 不该动也不该猜。
func killMatching(match func(comm, exe, cmdline string) bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	self := os.Getpid()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		comm, exe, cmdline, ok := procInfo(pid)
		if !ok {
			continue
		}
		if match(comm, exe, cmdline) {
			terminate(pid)
		}
	}
}

// procInfo 读单个进程的 comm / exe basename / cmdline。comm 读不到即视为不可见。
func procInfo(pid int) (comm, exe, cmdline string, ok bool) {
	base := "/proc/" + strconv.Itoa(pid)
	raw, err := os.ReadFile(base + "/comm")
	if err != nil {
		return "", "", "", false
	}
	comm = strings.TrimSpace(string(raw))
	if t, err := os.Readlink(base + "/exe"); err == nil {
		exe = filepath.Base(strings.TrimSuffix(t, " (deleted)"))
	}
	if b, err := os.ReadFile(base + "/cmdline"); err == nil {
		// cmdline 是 NUL 分隔，换成空格才能做子串匹配。
		cmdline = strings.ReplaceAll(strings.TrimRight(string(b), "\x00"), "\x00", " ")
	}
	return comm, exe, cmdline, true
}

// terminate 先 SIGTERM 给进程收尾机会（systemd / air 会自己清理子进程），
// 200ms 后还在就 SIGKILL。Windows 侧 taskkill /F 是直接强杀，这里更温和。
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
