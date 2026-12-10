// Package servectl 运行态探测与启停：平台无关的流程编排在 servectl.go，
// 系统原语按 build tag 分在 proc_windows.go / proc_linux.go / proc_other.go。
//
// 行为语义与「内核不认业务」的边界说明见 docs/TRAY-CONTRACT.md §2.3；
// 接入用法见 docs/USAGE.md 与 README「配套的运行管理」节。
package servectl
