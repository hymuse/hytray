package servectl

import "testing"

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

// TestModeOfImageCrossPlatform 配置带 .exe（Windows 注入）、进程名不带（Linux procfs）时
// 仍要认得出自己 —— 否则同一份配置在 Linux 上 Mode() 恒 other、状态行永远「未知形态」。
func TestModeOfImageCrossPlatform(t *testing.T) {
	defer Configure(Config{})
	Configure(Config{ImageServer: "hymuse-server.exe", ImageDev: "hymuse-dev.exe"})
	cases := map[string]string{
		"hymuse-server":     "resident", // Linux /proc/<pid>/exe 的 basename
		"hymuse-dev":        "dev",
		"HYMUSE-SERVER":     "resident", // 大小写无关
		"hymuse-server.exe": "resident", // 配置与进程名都带后缀
		"air":               "dev",      // Linux 上 air 不带 .exe
		"other-server":      "other",
	}
	for image, want := range cases {
		if got := modeOfImage(image); got != want {
			t.Errorf("modeOfImage(%q) = %q，要 %q", image, got, want)
		}
	}
}

// TestModeOfImageUnconfigured 空配置时只认跨项目通用的 air，不把空串当有效镜像名。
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

// TestNormImage 归一化只做两件事：小写 + 去一个 .exe 后缀。别的后缀不动。
func TestNormImage(t *testing.T) {
	cases := map[string]string{
		"App-Server.EXE": "app-server",
		"app-server":     "app-server",
		"air.exe":        "air",
		"  spaced.exe  ": "spaced",
		"":               "",
		"a.exe.bak":      "a.exe.bak", // 只去结尾那一个
	}
	for in, want := range cases {
		if got := normImage(in); got != want {
			t.Errorf("normImage(%q) = %q，要 %q", in, got, want)
		}
	}
}
