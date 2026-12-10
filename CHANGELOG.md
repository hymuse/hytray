# Changelog

格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；版本号遵循 SemVer。

## [Unreleased]

补齐 `servectl` 的 darwin 实现（launchd + `lsof` + `ps`），`Stop` 走 `launchctl bootout` 而非 `stop`——后者对 `KeepAlive=true` 的 job 会被 launchd 立刻拉起，陷入「杀→复活→端口不放开」的循环；`runTask` 相应分两路（已注册走 `kickstart -k`、被 bootout 过则从 `~/Library/LaunchAgents` bootstrap 回来）。解析逻辑抽成纯函数并补单测，双架构交叉编译与 vet 通过，**尚未真机验证**。

清理 14 条静态检查遗留（死代码 / 废弃 API / 冗余判断）；社区健康文件收进 `.github/` 并统一为主流形态——CoC 改为引用 Contributor Covenant 2.1、SECURITY 不再写死版本号、CONTRIBUTING 修复下移后失效的相对链接；README 精简 51%（143 → 70 行），细节全部移交 `docs/`。

## [v0.9.2] - 2026-12-10

修复 UTF-16 码元计数（含 emoji 的菜单标签与 tooltip 被腰斩）、ICO 尺寸改以图像头为准、Windows 侧镜像名归一化与 helper 查杀正则转义；`servectl` 平台原语改为可替换 seam 并补编排层测试；CI 增 `-race` 与 golangci-lint 增量门。

## [v0.9.1] - 2026-12-10

补齐 `servectl` 的 Linux 实现（`systemctl --user` + `ss` + procfs），平台原语按 build tag 拆到 `proc_<goos>.go`，并修复 Linux SNI 菜单交互。

## [v0.9.0] - 2026-12-10

从 Windows 单平台扩到 Windows + Linux：新增 D-Bus SNI 托盘与 ICO→ARGB32 解码，补 macOS 桩、CI Linux job 与四平台交叉编译。

## [v0.8.0] - 2026-12-09

新增 `pkg/servectl` 运行管理后端——端口探活、运行形态判定与启停重启。

## [v0.7.6] - 2026-11-25

修复左键双击重复触发 `OnOpen` 与双标签。

## [v0.7.5] - 2026-11-16

补齐 `NOTIFYICONDATA` 尾部字段并在 `NIM_ADD` 写入 V4，恢复标准 tooltip。

## [v0.7.4] - 2026-11-16

首个公开发布版本：原生与自绘玻璃双菜单样式、V4 回调语义、DPI 图标选档、Explorer 重启恢复、分级气泡通知与菜单结构自检。
