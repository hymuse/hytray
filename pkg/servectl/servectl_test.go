package servectl

import (
	"strings"
	"testing"
)

// TestModeOfImage 模式判定的映射表 —— 端口归属镜像名是唯一的真源，别让字符串手滑。
func TestModeOfImage(t *testing.T) {
	defer Configure(Config{})
	Configure(Config{ImageServer: "app-server.exe", ImageDev: "app-dev.exe"})
	cases := map[string]string{
		"app-server.exe": "resident",
		"app-dev.exe":    "dev",
		"air.exe":        "dev",      // 热重载工具的镜像名跨项目通用
		"APP-SERVER.EXE": "resident", // Windows 镜像名不区分大小写
		"nginx.exe":      "other",
	}
	for image, want := range cases {
		if got := modeOfImage(image); got != want {
			t.Errorf("modeOfImage(%q) = %q，要 %q", image, got, want)
		}
	}
}

// TestModeOfImageUnconfigured 空配置时只认跨项目通用的 air.exe，不把空串当有效镜像名。
func TestModeOfImageUnconfigured(t *testing.T) {
	defer Configure(Config{})
	Configure(Config{})
	if got := modeOfImage("anything.exe"); got != "other" {
		t.Errorf("未配置时任意镜像应为 other，实得 %q", got)
	}
	if got := modeOfImage("air.exe"); got != "dev" {
		t.Errorf("未配置时 air.exe 仍应认 dev，实得 %q", got)
	}
}

// TestConfigureOverrides 调用方注入任务名/镜像名后，判定与杀进程关键字都要跟着变。
func TestConfigureOverrides(t *testing.T) {
	defer Configure(Config{}) // 还原，避免污染同包其它用例
	Configure(Config{
		TaskResident: "demo-server",
		TaskDev:      "demo-dev",
		ImageServer:  "demo-server.exe",
		ImageDev:     "demo-dev.exe",
		HelperMatch:  "demo",
	})
	if got := modeOfImage("demo-server.exe"); got != "resident" {
		t.Errorf("demo-server.exe = %q，要 resident", got)
	}
	if got := modeOfImage("demo-dev.exe"); got != "dev" {
		t.Errorf("demo-dev.exe = %q，要 dev", got)
	}
	if got := modeOfImage("another-server.exe"); got != "other" {
		t.Errorf("换配置后 another-server.exe 应为 other，实得 %q", got)
	}
	if TaskResident() != "demo-server" || TaskDev() != "demo-dev" {
		t.Errorf("任务名未生效：%q / %q", TaskResident(), TaskDev())
	}
}

// TestNetstatRow 样本来自真实 netstat -ano -p tcp 输出（127.0.0.1 与 [::1] 两栈都要认）。
func TestNetstatRow(t *testing.T) {
	defer Configure(Config{})
	Configure(Config{Port: "18080"})
	sample := strings.Join([]string{
		"",
		"活动连接",
		"",
		"  Proto  Local Address          Foreign Address        State           PID",
		"  TCP    127.0.0.1:18080        0.0.0.0:0              LISTENING       12345",
		"  TCP    [::1]:18080            [::]:0                 LISTENING       12345",
		"  TCP    127.0.0.1:5174         0.0.0.0:0              LISTENING       999",
		"  TCP    127.0.0.1:18080        127.0.0.1:52311        ESTABLISHED     12345",
		"  TCP    127.0.0.1:18079        0.0.0.0:0              LISTENING       777",
	}, "\n")

	pids := map[uint32]bool{}
	for _, line := range strings.Split(sample, "\n") {
		m := netstatRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[1] != Port() {
			continue
		}
		var pid uint32
		for _, c := range m[2] {
			pid = pid*10 + uint32(c-'0')
		}
		pids[pid] = true
	}
	if !pids[12345] {
		t.Fatal("没认出 18080 的监听 PID 12345")
	}
	if len(pids) != 1 {
		t.Fatalf("ESTABLISHED / 别的端口不该混进来：%v", pids)
	}
}
