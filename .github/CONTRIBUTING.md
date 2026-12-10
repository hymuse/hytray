# 参与贡献

感谢关注 hytray。这是一个 Windows / Linux 系统托盘 Go 库，行为语义由
[`docs/TRAY-CONTRACT.md`](docs/TRAY-CONTRACT.md) 定义 —— **那份文档是唯一真源**，
代码与契约冲突时改代码，不改契约。

## 环境

- Go 1.27.3+
- Windows（`pkg/tray` 完整实现）或 Linux（D-Bus SNI 实现，需桌面会话才能真机验证）

## 本地验证

提交前这三条必须全绿，CI 也跑同样的检查：

```bash
gofmt -l .        # 必须无输出
go vet ./...
go test ./...
```

### 改了平台相关代码，还要跑交叉编译

平台实现靠 build tag 分文件。**桩文件与平台文件必须互斥**，两类错只在交叉编译时暴露：

```bash
# 漏收窄桩的 tag ⇒ 重复定义（redeclared）
# 漏建平台桩 ⇒ 链接期 undefined
for os in windows linux darwin freebsd; do
  GOOS=$os go build ./... || echo "FAIL: $os"
done
```

新增平台支持见 `pkg/tray/tray_unsupported.go` 文件头的三步说明。

### Linux 改动

`tray_linux_test.go` / `menu_linux_test.go` 带 `//go:build linux`，在 Windows 上不执行。
Linux 相关改动请在 Linux 上跑一次 `go test ./...`，或依赖 CI 的 `test-linux` job。

D-Bus 协议层的 marshalling、对象内省、单实例名合法性**只有真机能验** —— `go build`
通过不代表能用。真机验证清单：

```bash
go run ./cmd/tray-demo --menu-print          # 菜单结构（跨平台）
go run ./cmd/tray-demo &                     # 起托盘
busctl --user introspect org.kde.StatusNotifierItem-<pid>-1 /StatusNotifierItem
dbus-send --session --print-reply --dest=<name> /MenuBar com.canonical.dbusmenu.GetLayout \
  int32:0 int32:-1 array:string:
```

## 提交信息

```
类型(范围): 简短描述
```

类型：`feat` / `fix` / `refactor` / `docs` / `style` / `test` / `chore` / `perf`。
破坏性变更用 `feat!` 或在正文写 `BREAKING CHANGE:`。

示例：

```
feat(tray): 新增 Linux D-Bus StatusNotifierItem 实现
fix(servectl): schtasks /end 后按 PID 补杀残留
docs(contract): 澄清「内核不认业务」的适用范围
```

## Pull Request

- 一个 PR 只做一件事。重构与功能混在一起会让人没法审。
- 行为变化必须同步更新 `docs/TRAY-CONTRACT.md` 与 `CHANGELOG.md` 的 `[Unreleased]` 段。
- 新增导出符号要在 `docs/API-COVERAGE.md` 里登记。
- 平台相关改动请在 PR 描述里写明**在哪些平台实测过**，只编译过要如实说。

## 不接受的改动

- 在 `pkg/tray` 里引入业务概念（端口号、服务名、任务名、URL）—— 契约 §2.3 明确禁止。
  需要这些能力请走 `pkg/servectl`，配置由调用方注入。
- 给自绘玻璃菜单加子菜单 / 快捷键列 —— 引擎不支持，会整份降级原生（契约 §2.4）。
- 为了一颗图标引入重型 GUI 依赖 —— 本仓的口径是「标准库 + `golang.org/x/sys`（Windows）
  + `godbus/dbus/v5`（Linux）」。

## 许可

提交的代码按 [MIT](LICENSE) 授权。
