## 这个 PR 做了什么

<!-- 一句话说清。关联 issue 用 "Closes #123"。 -->

## 类型

- [ ] `feat` 新功能
- [ ] `fix` 修 bug
- [ ] `refactor` 重构（无行为变化）
- [ ] `docs` 文档
- [ ] `test` 测试
- [ ] `perf` 性能
- [ ] `chore` 杂项

## 自检

- [ ] `gofmt -l .` 无输出
- [ ] `go vet ./...` 通过
- [ ] `go test ./...` 通过
- [ ] 平台相关改动跑过交叉编译：`for os in windows linux darwin freebsd; do GOOS=$os go build ./...; done`

## 平台验证（如实填写，只编译过就说只编译过）

| 平台 | 验证程度 |
|---|---|
| Windows | <!-- 未测 / 编译通过 / 真机验证 --> |
| Linux | <!-- 未测 / 编译通过 / 真机验证（KDE / GNOME+扩展 / waybar） --> |
| macOS | <!-- 未测 / 编译通过 --> |

## 契约与文档

- [ ] 行为变化已同步 `docs/TRAY-CONTRACT.md`
- [ ] `CHANGELOG.md` 的 `[Unreleased]` 已更新
- [ ] 新增导出符号已在 `docs/API-COVERAGE.md` 登记
- [ ] 本 PR 未在 `pkg/tray` 引入业务概念（契约 §2.3）

## 截图 / 输出（改观感或菜单结构时必填）

<!-- 菜单改动贴 `go run ./cmd/tray-demo --menu-print` 的前后对比 -->
