//go:build windows

package servectl

import (
	"strings"
	"testing"
)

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
