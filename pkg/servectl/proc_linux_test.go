//go:build linux

package servectl

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// ★ 本文件有 //go:build linux —— Windows 上 `go test ./...` 会静默跳过它（假绿）。
// 验证方式：CGO_ENABLED=0 GOOS=linux go test -c ./pkg/servectl，把测试二进制
// scp 到 Linux 真机跑。解析逻辑必须用真实命令输出做样本，别凭想象编格式。

// TestScanSS 样本来自真实 `ss -ltnp` 输出：IPv4 / IPv6 双栈、别的端口、无 pid 的
// 他人 socket（ss 不显示 users 段）都要正确处理。
func TestScanSS(t *testing.T) {
	sample := `State  Recv-Q Send-Q Local Address:Port  Peer Address:Port Process
LISTEN 0      4096         0.0.0.0:18301      0.0.0.0:*    users:(("hymuse-server",pid=1234,fd=7))
LISTEN 0      4096            [::]:18301         [::]:*    users:(("hymuse-server",pid=1234,fd=8))
LISTEN 0      4096         0.0.0.0:5174       0.0.0.0:*    users:(("node",pid=999,fd=21))
LISTEN 0      4096       127.0.0.1:18080      0.0.0.0:*
LISTEN 0      4096       127.0.0.1:18079      0.0.0.0:*    users:(("other",pid=777,fd=3))
`
	if pid, ok := scanSS(sample, "18301"); !ok || pid != 1234 {
		t.Fatalf("scanSS(18301) = %d/%v，要 1234/true", pid, ok)
	}
	if _, ok := scanSS(sample, "18080"); ok {
		t.Fatal("18080 的 socket 没有 pid 段（他人进程），不该认出 PID")
	}
	if pid, ok := scanSS(sample, "18079"); !ok || pid != 777 {
		t.Fatalf("scanSS(18079) = %d/%v，要 777/true", pid, ok)
	}
	if _, ok := scanSS(sample, "19999"); ok {
		t.Fatal("不存在的端口不该有命中")
	}
}

// TestLocalPort 三种地址写法（IPv4 / IPv6 / 通配）都要取到端口。
func TestLocalPort(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:18301": "18301",
		"[::]:18301":    "18301",
		"*:18301":       "18301",
		"127.0.0.1:80":  "80",
		"noport":        "", // 无冒号 ⇒ 空串（调用方拿空串比端口，永远不命中，安全）
	}
	for in, want := range cases {
		if got := localPort(in); got != want {
			t.Errorf("localPort(%q) = %q，要 %q", in, got, want)
		}
	}
}

// TestUnitName 省后缀与带后缀都要归一到一个 unit 名。
func TestUnitName(t *testing.T) {
	cases := map[string]string{
		"hymuse-server":         "hymuse-server.service",
		"hymuse-server.service": "hymuse-server.service",
		"hymuse-dev.service":    "hymuse-dev.service",
		"":                      ".service",
	}
	for in, want := range cases {
		if got := unitName(in); got != want {
			t.Errorf("unitName(%q) = %q，要 %q", in, got, want)
		}
	}
}

// TestProcInfoSelf 读自己的 /proc 条目必须成功（comm 非空）。
// 这条同时守着 procfs 路径写错 —— 路径一错，killMatching 就永远静默什么都不杀。
func TestProcInfoSelf(t *testing.T) {
	comm, _, _, ok := procInfo(os.Getpid())
	if !ok || comm == "" {
		t.Fatalf("procInfo(self) = %q/%v，要非空 comm 与 true", comm, ok)
	}
}

// TestTerminateStopsProcess SIGTERM 路径要真的能把进程收掉（sleep 会响应 SIGTERM）。
func TestTerminateStopsProcess(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("起不了 sleep：%v", err)
	}
	pid := cmd.Process.Pid
	terminate(pid)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("terminate 后 3s 进程仍在（pid %d）", pid)
	}
}

// TestHelperNameOnlyAirOrNode helper 查杀的镜像名白名单：只有 air / node 才动，
// 托盘自己（hymuse-cli）与任意进程都不该被 helper 逻辑命中。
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
