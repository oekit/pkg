// executor_test.go —— Executor 可换缝的派发判据：归一化（timeout 缺省 +
// ChildEnv 实值）必须发生在交给执行面之前，nil = 本地路径不变。
package procx

import (
	"context"
	"strings"
	"testing"
	"time"
)

// stubExecutor 记录收到的请求，按脚本应答。
type stubExecutor struct {
	got   RunRequest
	calls int
	res   RunResult
	err   error
}

func (s *stubExecutor) Exec(_ context.Context, req RunRequest) (RunResult, error) {
	s.calls++
	s.got = req
	return s.res, s.err
}

// TestRunDetailedExecutorDispatch 缝的三件事：nil 走本地、派发前归一化、结果透传。
func TestRunDetailedExecutorDispatch(t *testing.T) {
	t.Run("nil Executor 走本地路径", func(t *testing.T) {
		res, err := RunDetailed(context.Background(), RunRequest{Argv: []string{"true"}})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("本地路径回归：%+v / %v", res, err)
		}
	})

	t.Run("派发前归一化：timeout 缺省 + Env 实值", func(t *testing.T) {
		t.Setenv("PROCX_EXECUTOR_PROBE", "probe-value")
		stub := &stubExecutor{res: RunResult{Stdout: "remote-out", ExitCode: 0}}
		res, err := RunDetailed(context.Background(), RunRequest{
			Argv:     []string{"echo", "hi"},
			Env:      []string{"PROCX_EXECUTOR_PROBE"}, // 按名透传
			Executor: stub,
		})
		if err != nil || res.Stdout != "remote-out" {
			t.Fatalf("结果应透传：%+v / %v", res, err)
		}
		if stub.calls != 1 {
			t.Fatalf("Executor 应被调用一次：%d", stub.calls)
		}
		if stub.got.Timeout != defaultTimeout {
			t.Fatalf("Timeout 缺省应在派发前补上：%v", stub.got.Timeout)
		}
		if stub.got.Grace != killGrace {
			t.Fatalf("Grace 缺省应在派发前补上：%v", stub.got.Grace)
		}
		found := false
		for _, kv := range stub.got.Env {
			if kv == "PROCX_EXECUTOR_PROBE=probe-value" {
				found = true
			}
		}
		if !found {
			t.Fatalf("Env 应按 ChildEnv 解析为实值 K=V：%v", stub.got.Env)
		}
	})

	t.Run("显式 Timeout 原样带过去", func(t *testing.T) {
		stub := &stubExecutor{}
		_, _ = RunDetailed(context.Background(), RunRequest{
			Argv: []string{"true"}, Timeout: 42 * time.Second, Executor: stub,
		})
		if stub.got.Timeout != 42*time.Second {
			t.Fatalf("显式 Timeout 不该被改写：%v", stub.got.Timeout)
		}
	})
}

// TestExecutorContractShape 契约形状自检（编译期即断言：接口满足方须同型）。
func TestExecutorContractShape(t *testing.T) {
	var _ Executor = (*stubExecutor)(nil)
	// 契约要点之一：OnLine 逐行补发由实现方兑现——本地路径的 lineWriter 同纪律。
	lines := 0
	stub := &stubExecutor{res: RunResult{Stdout: strings.Repeat("x\n", 3)}}
	_, _ = RunDetailed(context.Background(), RunRequest{
		Argv:     []string{"true"},
		OnLine:   func(string) { lines++ },
		Executor: stub,
	})
	if stub.got.OnLine == nil {
		t.Fatal("OnLine 回调必须带给执行面（逐行补发是契约面）")
	}
}
