//go:build unix

package procx

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestGroupKillForcefulReturnsErrGroupGone（#851）：进程组已自然退出后，
// kill(killForceful) 必须与 kill(killGraceful) 同口径返回 errGroupGone，
// 不得经 sweepGroup 把 ESRCH 吞成 nil。
func TestGroupKillForcefulReturnsErrGroupGone(t *testing.T) {
	cmd, g := newGroupCmd(context.Background(), "", []string{"/bin/sh", "-c", "exit 0"}, nil, time.Second)
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	_ = cmd.Wait()

	if err := g.kill(killGraceful); !errors.Is(err, errGroupGone) {
		t.Fatalf("kill(killGraceful) = %v, want errGroupGone", err)
	}
	if err := g.kill(killForceful); !errors.Is(err, errGroupGone) {
		t.Fatalf("kill(killForceful) = %v, want errGroupGone（#851：不得吞 ESRCH 成 nil）", err)
	}
}
