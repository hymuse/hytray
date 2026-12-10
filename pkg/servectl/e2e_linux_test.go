//go:build linux

package servectl

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// 端到端验证：真写一个 systemd user unit、真启停、真探测。
//
// ★ 默认跳过 —— 它会往 ~/.config/systemd/user 写文件并启停真实 unit，
// 只有显式 HYTRAY_E2E=1 才跑（不擅自改使用者环境）。
//
// ★ self-exec 技巧：unit 的 ExecStart 就是本测试二进制自己，靠环境变量
// HYTRAY_PROBE_PORT 切到 probe 模式（见 TestMain）。这样不需要额外编一个
// 假服务，二进制路径天然就是 /tmp 下那个已 chmod 的文件。
const probeEnv = "HYTRAY_PROBE_PORT"

// probeMode 为 true 时本进程是 unit 里的探针服务，不是测试进程。
func probeMode() string { return os.Getenv(probeEnv) }

// TestMain 双身份：带 HYTRAY_PROBE_PORT 时当探针服务跑（永不返回），
// 否则正常跑测试。★ 这个分支必须在 m.Run 之前 —— 探针模式下不许执行任何测试。
func TestMain(m *testing.M) {
	if port := probeMode(); port != "" {
		runProbe(port)
		return
	}
	os.Exit(m.Run())
}

// runProbe 监听端口直到被信号杀掉（unit 的 stop 会发 SIGTERM）。
func runProbe(port string) {
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "probe 监听失败：%v\n", err)
		os.Exit(1)
	}
	_ = http.Serve(ln, http.NotFoundHandler())
}

// TestEndToEndSystemd 完整链路：注册 unit → 探测 stopped → StartResident →
// 探测 resident → Stop → 探测 stopped。任何一步不符即失败。
func TestEndToEndSystemd(t *testing.T) {
	if os.Getenv("HYTRAY_E2E") != "1" {
		t.Skip("设 HYTRAY_E2E=1 才跑（会写 ~/.config/systemd/user 并启停真实 unit）")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取不到自身路径：%v", err)
	}
	const unit = "hytray-probe"
	const port = "18089"

	unitDir := filepath.Join(os.Getenv("HOME"), ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatalf("建 unit 目录失败：%v", err)
	}
	unitFile := filepath.Join(unitDir, unit+".service")
	body := fmt.Sprintf(`[Unit]
Description=hytray servectl e2e probe (临时，测试结束即删)

[Service]
Type=simple
ExecStart=%s
Environment=%s=%s
Restart=no

[Install]
WantedBy=default.target
`, exe, probeEnv, port)
	if err := os.WriteFile(unitFile, []byte(body), 0o644); err != nil {
		t.Fatalf("写 unit 失败：%v", err)
	}
	teardown := func() {
		_ = exec.Command("systemctl", "--user", "stop", unit+".service").Run()
		_ = os.Remove(unitFile)
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	defer teardown()
	if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
		t.Fatalf("daemon-reload 失败：%v（%s）", err, trimOut(out))
	}

	defer Configure(Config{})
	// ImageServer 用测试二进制自己的 basename —— probe 进程的 exe 就是它。
	Configure(Config{Port: port, TaskResident: unit, ImageServer: filepath.Base(exe)})

	if !taskInstalled(unit) {
		t.Fatal("unit 没注册上，taskInstalled 应为 true")
	}
	if got := Mode(); got != "stopped" {
		t.Fatalf("启前 Mode = %q，要 stopped", got)
	}

	if err := StartResident(); err != nil {
		t.Fatalf("StartResident 失败：%v", err)
	}
	if got := Mode(); got != "resident" {
		t.Fatalf("启后 Mode = %q，要 resident（端口归属镜像名应认成 %s）", got, filepath.Base(exe))
	}
	pid, err := portOwnerPID()
	if err != nil {
		t.Fatalf("起后取不到端口 PID：%v", err)
	}
	if img, err := imageByPID(pid); err != nil || normImage(img) != normImage(filepath.Base(exe)) {
		t.Fatalf("imageByPID(%d) = %q/%v，要 %q", pid, img, err, filepath.Base(exe))
	}

	if err := Stop(); err != nil {
		t.Fatalf("Stop 失败：%v", err)
	}
	if got := Mode(); got != "stopped" {
		t.Fatalf("停后 Mode = %q，要 stopped", got)
	}
	if Running() {
		t.Fatal("停后端口仍可连")
	}
}

// TestEndToEndMissingUnit 没注册的 unit：StartResident 必须报错而不是静默成功。
func TestEndToEndMissingUnit(t *testing.T) {
	if os.Getenv("HYTRAY_E2E") != "1" {
		t.Skip("设 HYTRAY_E2E=1 才跑")
	}
	defer Configure(Config{})
	Configure(Config{Port: "18088", TaskResident: "hytray-does-not-exist"})
	if taskInstalled("hytray-does-not-exist") {
		t.Fatal("不存在的 unit 不该被判已注册")
	}
	if err := StartResident(); err == nil {
		t.Fatal("拉起不存在的 unit 必须报错")
	}
}
