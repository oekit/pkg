//go:build !windows

package procx

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestRunDetailedNilContext 回归：nil ctx 不得让下游 CommandContext/
// WithTimeout panic（入口归一为 Background）；本地执行与 Executor 分派两条
// 路径都要覆盖。
func TestRunDetailedNilContext(t *testing.T) {
	//nolint:staticcheck // SA1012：传 nil ctx 正是本测试点
	res, err := RunDetailed(nil, RunRequest{Argv: []string{"sh", "-c", "printf nil-ctx-ok"}})
	if err != nil {
		t.Fatalf("nil ctx 本地执行失败: %v", err)
	}
	if !strings.Contains(res.Stdout, "nil-ctx-ok") {
		t.Fatalf("stdout = %q, want nil-ctx-ok", res.Stdout)
	}

	exec := &ctxCheckExecutor{}
	//nolint:staticcheck // SA1012：传 nil ctx 正是本测试点
	if _, err := RunDetailed(nil, RunRequest{Argv: []string{"true"}, Executor: exec}); err != nil {
		t.Fatalf("nil ctx Executor 分派失败: %v", err)
	}
	if !exec.seen {
		t.Fatal("Executor 未被调用")
	}
}

type ctxCheckExecutor struct{ seen bool }

func (e *ctxCheckExecutor) Exec(ctx context.Context, _ RunRequest) (RunResult, error) {
	e.seen = ctx != nil
	return RunResult{}, nil
}

// attachFailGroup 模拟 attach 失败的平台托管句柄（kill 不触碰进程，返回
// errGroupGone，与修复前 windows attach 失败行为同形）。
type attachFailGroup struct{}

func (attachFailGroup) attach() error       { return errors.New("attach boom") }
func (attachFailGroup) kill(killMode) error { return errGroupGone }
func (attachFailGroup) close()              {}

// TestStartAndWaitAttachFailureKillsDirectProcess attach 失败路径必须强杀
// 直接进程并以 cmd.Process.Kill 兜底，保证 cmd.Wait 不因活进程挂死。
func TestStartAndWaitAttachFailureKillsDirectProcess(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 30")
	done := make(chan error, 1)
	go func() {
		_, err := startAndWait(cmd, nil, attachFailGroup{}, "sh")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "attach boom") {
			t.Fatalf("应返回 attach 错误，got %v", err)
		}
	case <-time.After(5 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		t.Fatal("attach 失败后 startAndWait 挂起（直接进程未被强杀兜底）")
	}
}
