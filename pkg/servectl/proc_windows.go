//go:build windows

package servectl

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// 本文件是 servectl 的 Windows 原语层：计划任务 + taskkill + netstat + tasklist。
// 平台无关的流程编排在 servectl.go，原语契约见那里的包注释。
//
// ⚠️ `schtasks /end` 不可信（实测：只结 wscript / cmd 包装层，真正的 exe 活下来继续
// 占端口）⇒ end 之后必须按 PID / 镜像名补杀，再等端口真的放开。

// netstatRow 形如 "  TCP    127.0.0.1:<port>    0.0.0.0:0    LISTENING    1234"。
// 中文 Windows 的状态字仍是英文 LISTENING（scripts/dev.sh 多年实测）。
var netstatRow = regexp.MustCompile(`^\s*TCP\s+\S+:(\d+)\s+\S+\s+LISTENING\s+(\d+)\s*$`)

// portOwnerPID 找出监听服务端口的 PID。
func portOwnerPID() (uint32, error) {
	out, err := exec.Command("netstat", "-ano", "-p", "tcp").Output()
	if err != nil {
		return 0, fmt.Errorf("netstat 失败：%w", err)
	}
	port := Port()
	for _, line := range strings.Split(string(out), "\n") {
		m := netstatRow.FindStringSubmatch(line)
		if m == nil || m[1] != port {
			continue
		}
		pid, err := strconv.ParseUint(m[2], 10, 32)
		if err != nil || pid == 0 {
			continue
		}
		return uint32(pid), nil
	}
	return 0, errors.New("netstat 里没有监听 " + port + " 的行")
}

// imageByPID 查进程镜像名（tasklist CSV：'"<image>.exe","1234",…'）。
func imageByPID(pid uint32) (string, error) {
	out, err := exec.Command("tasklist",
		"/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(out))
	if i := strings.Index(s, "\",\""); i > 0 && strings.HasPrefix(s, "\"") {
		return strings.Trim(s[:i], "\""), nil
	}
	return "", fmt.Errorf("tasklist 认不出 PID %d：%q", pid, s)
}

// taskInstalled 计划任务是否已注册。
func taskInstalled(name string) bool {
	return exec.Command("schtasks", "/query", "/tn", name).Run() == nil
}

// runTask 拉起计划任务。
func runTask(name string) error {
	if out, err := exec.Command("schtasks", "/run", "/tn", name).CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /run %s 失败：%v（%s）", name, err, trimOut(out))
	}
	return nil
}

// endTasks 结束计划任务（尽力，任务没在跑是常态）。
func endTasks(names ...string) {
	for _, n := range names {
		if n == "" {
			continue
		}
		_ = exec.Command("schtasks", "/end", "/tn", n).Run()
	}
}

// killByImage 按镜像名强杀。
func killByImage(image string) {
	if image == "" {
		return
	}
	_ = exec.Command("taskkill", "/F", "/IM", image).Run()
}

// killPID 按 PID 强杀。
func killPID(pid uint32) {
	_ = exec.Command("taskkill", "/F", "/PID", strconv.FormatUint(uint64(pid), 10)).Run()
}

// killHelpers 按「命令行含配置关键字」杀掉本项目的 air.exe 与 node.exe（vite watch）。
// ⛔ 不按镜像名全杀：air.exe / node.exe 是多项目共用镜像，全杀会连坐别的仓。
// 关键字来自 Config.HelperMatch；为空则不启查杀 —— 通用库不能替调用方猜关键字。
func killHelpers() {
	match := strings.ReplaceAll(current().HelperMatch, "'", "''")
	if match == "" {
		return
	}
	ps := `Get-CimInstance Win32_Process -Filter "Name='air.exe' or Name='node.exe'" ` +
		`| Where-Object { $_.CommandLine -match '` + match + `' } ` +
		`| ForEach-Object { Stop-Process -Id $_.ProcessId -Force }`
	_ = exec.Command("powershell", "-NoProfile", "-Command", ps).Run()
}
