# 参与贡献

感谢关注 hytray。这是一个 Windows / Linux 系统托盘 Go 库，行为语义由
[`docs/TRAY-CONTRACT.md`](../docs/TRAY-CONTRACT.md) 定义 —— **那份文档是唯一真源**，
代码与契约冲突时改代码，不改契约。

## 环境

- Go 1.27.3+
- Windows（`pkg/tray` 完整实现）或 Linux（D-Bus SNI，需桌面会话才能真机验证）

## 提交前自检

CI 跑的就是这三条，本地先过一遍：

```bash
gofmt -l .        # 必须无输出
go vet ./...
go test ./...
```

**改了平台相关代码还要跑交叉编译** —— 桩文件与平台文件必须互斥，两类错只在交叉编译时暴露：

```bash
for os in windows linux darwin freebsd openbsd; do
  GOOS=$os CGO_ENABLED=0 go build ./... || echo "FAIL: $os"
done
```

新增平台支持见 [`pkg/tray/tray_unsupported.go`](../pkg/tray/tray_unsupported.go) 文件头的三步说明。

**Linux 改动**：`tray_linux_test.go` / `menu_linux_test.go` 带 `//go:build linux`，在 Windows
上不执行。D-Bus 的 marshalling、对象内省、单实例名合法性**只有真机能验** —— `go build`
通过不代表能用。请依赖 CI 的 `test-linux` job，或在 Linux 上跑一次 `go test ./...`。

## 提交信息

```
类型(范围): 简短描述
```

类型：`feat` / `fix` / `refactor` / `docs` / `style` / `test` / `chore` / `perf`。
破坏性变更用 `feat!` 或在正文写 `BREAKING CHANGE:`。

```
feat(tray): 新增 Linux D-Bus StatusNotifierItem 实现
fix(servectl): schtasks /end 后按 PID 补杀残留
```

## Pull Request

- 一个 PR 只做一件事。重构与功能混在一起没法审。
- 行为变化同步更新 `docs/TRAY-CONTRACT.md` 与 `CHANGELOG.md` 的 `[Unreleased]`。
- 新增导出符号在 `docs/API-COVERAGE.md` 登记。
- 平台相关改动请写明**在哪些平台实测过**，只编译过要如实说。

## 不接受的改动

- `pkg/tray` 里引入业务概念（端口号、服务名、任务名、URL）—— 契约 §2.3 禁止。
  这类能力请走 `pkg/servectl`，配置由调用方注入。
- 给自绘玻璃菜单加子菜单 / 快捷键列 —— 引擎不支持，会整份降级原生（契约 §2.4）。
- 为了一颗图标引入重型 GUI 依赖 —— 口径是「标准库 + `x/sys`（Windows）+
  `godbus/dbus/v5`（Linux）」。

## 许可

提交的代码按 [MIT](../LICENSE) 授权。
