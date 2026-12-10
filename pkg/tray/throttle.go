package tray

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Throttle 按最小间隔放行一次（对应契约 C-9）。
//
// 为什么放进库：托盘由计划任务保活，进程被拉起一次就 OnReady 一次；各项目自己写一遍
// 「24 小时内只弹一次」，迟早写出四种行为。时间戳**落盘**而不是记内存 —— 托盘重启后
// 内存归零，只有落盘才是真的「一天一次」。
//
// 时间戳在未来（时钟回拨 / 跨机拷了 .local）或文件是垃圾内容，一律按「没弹过」处理：
// 宁可多弹一次，不要永久静默。
type Throttle struct {
	path string
	min  time.Duration
	now  func() time.Time // 可注入，便于单测
}

// NewThrottle 建一个节流器。stampPath 用来持久化上次放行时间（父目录会自动创建）。
func NewThrottle(stampPath string, min time.Duration) *Throttle {
	return &Throttle{path: stampPath, min: min, now: time.Now}
}

// Allow 报告这次是否可以放行；放行时顺手写入时间戳。
// nil 接收者返回 true —— 调用方不必为「没配节流」写分支。
func (t *Throttle) Allow() bool {
	if t == nil {
		return true
	}
	now := t.now()
	if last, ok := readStamp(t.path); ok && !last.After(now) && now.Sub(last) < t.min {
		return false
	}
	_ = os.MkdirAll(filepath.Dir(t.path), 0o755)
	_ = os.WriteFile(t.path, []byte(strconv.FormatInt(now.Unix(), 10)), 0o644)
	return true
}

func readStamp(p string) (time.Time, bool) {
	b, err := os.ReadFile(p)
	if err != nil {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}
