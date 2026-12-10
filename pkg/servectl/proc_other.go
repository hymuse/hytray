//go:build !windows && !linux

package servectl

import (
	"fmt"
	"runtime"
)

// 本文件是 servectl 的其余平台桩（darwin 等）：只保证可编译，不做假实现。
// 探测与启停一律返回「不支持」，Mode() 因此判 other —— 比谎报 stopped 诚实：
// 「端口上有东西但我不认识它」才是事实。
//
// 补 darwin 的路径：lsof -nP -iTCP:<port> -sTCP:LISTEN 取 PID、ps -o comm= 取镜像名、
// launchctl 做启停（user domain `gui/<uid>`）。做之前先想清楚 launchd 的 KeepAlive
// 语义 —— launchctl stop 对 KeepAlive=true 的 job 会被立刻拉起，跟 schtasks /end 的坑同源。

var errUnsupported = fmt.Errorf(
	"servectl 启停在 %s 上尚未实现（当前支持 Windows 计划任务 / Linux systemd --user）",
	runtime.GOOS)

var portOwnerPID = func() (uint32, error) { return 0, errUnsupported }
var imageByPID = func(uint32) (string, error) { return "", errUnsupported }
var taskInstalled = func(string) bool { return false }
var runTask = func(string) error { return errUnsupported }
var endTasks = func(...string) {}
var killByImage = func(string) {}
var killPID = func(uint32) {}
var killHelpers = func() {}
