//go:build darwin

package servectl

import (
	"os"
	"testing"
)

// ★ 本文件有 //go:build darwin —— Windows 上 `go test ./...` 会静默跳过它（假绿）。
// 验证方式：GOOS=darwin GOARCH=arm64 go vet ./pkg/servectl 只能证明可编译；
// 真实行为需 `GOOS=darwin go test -c` 把测试二进制拷到 Mac 上跑。
// 解析逻辑的样本必须来自真实命令输出，别凭想象编格式。

// TestScanLsofPID lsof -t 是「一行一个 PID、无表头」，要能容忍空行与脏行。
func TestScanLsofPID(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want uint32
		ok   bool
	}{
		{"单个 PID", "1234\n", 1234, true},
		{"多个 PID 取第一个", "1234\n5678\n", 1234, true},
		{"带空行", "\n\n1234\n", 1234, true},
		{"空输出（端口没人听）", "", 0, false},
		{"全是垃圾行", "not-a-pid\n\n", 0, false},
		{"PID 0 要跳过", "0\n", 0, false},
	}
	for _, c := range cases {
		pid, ok := scanLsofPID(c.out)
		if ok != c.ok || pid != c.want {
			t.Errorf("%s：scanLsofPID(%q) = %d/%v，要 %d/%v", c.name, c.out, pid, ok, c.want, c.ok)
		}
	}
}

// TestScanHelperPIDs helper 查杀的两条纪律：镜像名必须是 air/node，且命令行含关键字。
// 样本照 macOS `ps -axo pid=,comm=,command=` 的真实形态写。
func TestScanHelperPIDs(t *testing.T) {
	sample := `    1 /sbin/launchd /sbin/launchd
  123 /usr/local/bin/air air -c /repo/hymuse/.air.toml
  456 /usr/local/bin/node node /repo/hymuse/web/node_modules/vite/bin/vite.js
  789 /usr/local/bin/air air -c /repo/other-project/.air.toml
  901 /usr/local/bin/hymuse-cli hymuse-cli tray
  902 /Applications/Safari.app/Contents/MacOS/Safari /Applications/Safari.app/Contents/MacOS/Safari
 1000 /usr/local/bin/node node /repo/other-project/web/vite.js
`
	// self=901：托盘自己（命令行含 hymuse）必须被排除
	got := scanHelperPIDs(sample, "hymuse", 901)
	want := map[int]bool{123: true, 456: true}
	if len(got) != len(want) {
		t.Fatalf("scanHelperPIDs(hymuse) = %v，要恰好命中 %v", got, want)
	}
	for _, pid := range got {
		if !want[pid] {
			t.Errorf("误杀 PID %d（不在预期集合 %v 里）", pid, want)
		}
	}
}

// TestScanHelperPIDsNoMatch 关键字不匹配任何命令行时不该返回任何 PID。
func TestScanHelperPIDsNoMatch(t *testing.T) {
	sample := `  123 /usr/local/bin/air air -c /repo/hymuse/.air.toml
  456 /usr/local/bin/node node /repo/hymuse/web/vite.js
`
	if got := scanHelperPIDs(sample, "nonexistent-keyword", 1); len(got) != 0 {
		t.Errorf("关键字无命中却返回 %v", got)
	}
}

// TestScanHelperPIDsSkipsNonHelper 镜像名不是 air/node 的，即使命令行含关键字也不动。
// 这条守着「不连坐别的项目 / 不误杀托盘自己」。
func TestScanHelperPIDsSkipsNonHelper(t *testing.T) {
	sample := `  300 /usr/local/bin/hymuse-server hymuse-server -addr :18301
  301 /opt/homebrew/bin/postgres postgres -D /repo/hymuse/pgdata
`
	if got := scanHelperPIDs(sample, "hymuse", 1); len(got) != 0 {
		t.Errorf("非 air/node 镜像被命中：%v", got)
	}
}

// TestLaunchLabel launchd 不用后缀，但要容错调用方误传 .plist。
func TestLaunchLabel(t *testing.T) {
	cases := map[string]string{
		"hymuse-server":       "hymuse-server",
		"hymuse-server.plist": "hymuse-server",
		"  hymuse-dev  ":      "hymuse-dev",
		"":                    "",
		".plist":              "",
	}
	for in, want := range cases {
		if got := launchLabel(in); got != want {
			t.Errorf("launchLabel(%q) = %q，要 %q", in, got, want)
		}
	}
}

// TestPlistPathMissing 不存在的 label 必须返回空串，让 runTask 报「找不到 plist」
// 而不是拿一个猜的路径去 bootstrap（会得到含糊的 launchctl 错误）。
func TestPlistPathMissing(t *testing.T) {
	label := "hytray-test-nonexistent-" + os.Getenv("USER")
	if p := plistPath(label); p != "" {
		t.Errorf("不存在的 label 应返回空串，实得 %q", p)
	}
}

// TestHelperNameOnlyAirOrNode 白名单与 Linux 侧同语义。
func TestHelperNameOnlyAirOrNode(t *testing.T) {
	for _, s := range []string{"air", "air.exe", "AIR", "node", "node.exe"} {
		if !isHelperName(s) {
			t.Errorf("isHelperName(%q) 应为 true", s)
		}
	}
	for _, s := range []string{"hymuse-cli", "hymuse-cli.exe", "hymuse-server", "", "nodejs"} {
		if isHelperName(s) {
			t.Errorf("isHelperName(%q) 应为 false", s)
		}
	}
}
