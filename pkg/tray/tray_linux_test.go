//go:build linux

package tray

import (
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

// TestBusNameForSanitizes 钉住「Windows 互斥体名 → 合法 D-Bus 名」的转换。
//
// 反面教材（2026-12-10 远程实测抓到）：demo 传 `Local\hytray-demo`，实现直接拿去
// RequestName ⇒ 名字非法 ⇒ 恒失败 ⇒ 表现为「永远说已有一份在跑」，托盘根本起不来。
func TestBusNameForSanitizes(t *testing.T) {
	const prefix = "org.hymuse.hytray.single."
	cases := map[string]string{
		`Local\hytray-demo`: prefix + "Local_hytray-demo.",
		`Global\my app`:     prefix + "Global_my_app.",
		`123start`:          prefix + "n123start.",
		"":                  prefix + "app.",
		"中文名":               prefix + "___.",
	}
	for in, wantPrefix := range cases {
		got := busNameFor(in)
		if !strings.HasPrefix(got, wantPrefix) {
			t.Errorf("busNameFor(%q) = %q，应以 %q 开头", in, got, wantPrefix)
		}
		// 后缀必须是字母开头的哈希段
		tail := strings.TrimPrefix(got, wantPrefix)
		if tail == "" || tail[0] != 'h' {
			t.Errorf("busNameFor(%q) = %q，哈希段格式不对", in, got)
		}
	}
}

// TestBusNameIsValid 用真实总线校验：净化后的名字必须能被 RequestName 接受。
//
// 这条比字符串比对更硬 —— 它直接问 D-Bus 守门人「这名字合法吗」。
func TestBusNameIsValid(t *testing.T) {
	conn, err := dbus.SessionBus()
	if err != nil {
		t.Skipf("没有 session bus，跳过（%v）", err)
	}
	for _, raw := range []string{
		`Local\hytray-demo`,
		`Global\my app`,
		`123start`,
		"中文名",
		"already.dotted.name",
	} {
		name := busNameFor(raw)
		reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
		if err != nil {
			t.Errorf("busNameFor(%q) = %q 被总线拒绝：%v", raw, name, err)
			continue
		}
		if reply != dbus.RequestNameReplyPrimaryOwner && reply != dbus.RequestNameReplyAlreadyOwner {
			t.Errorf("busNameFor(%q) = %q 申请结果 = %v", raw, name, reply)
		}
		_, _ = conn.ReleaseName(name)
	}
}

// TestBusNameNoDuplicate 不同原始名不能撞成同一个 D-Bus 名（否则互相踢掉）。
func TestBusNameNoDuplicate(t *testing.T) {
	seen := map[string]string{}
	for _, raw := range []string{`Local\a`, `Local/a`, `Local_a`, `Local a`} {
		got := busNameFor(raw)
		if prev, ok := seen[got]; ok {
			t.Errorf("%q 与 %q 撞成同一个名字 %q", raw, prev, got)
		}
		seen[got] = raw
		if strings.Count(got, ".") < 2 {
			t.Errorf("%q 的元素数不足（D-Bus 要求至少两段）：%q", raw, got)
		}
	}
}
