package procx

// RunRequest 两个时长字段的非法值口径（#917）：Grace 与 Timeout 的负值同为
// fail-fast（入口返回 error，不派发 Executor、不启动进程）；0 仍取缺省。
// 修前 timeout <= 0 一律归一为 10 分钟缺省 ⇒ 负 Timeout 静默拿到完整预算把
// 命令跑成功。

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestRunDetailedDurationValidation 表驱动：负值 fail-fast、0 = 缺省、正值原样。
func TestRunDetailedDurationValidation(t *testing.T) {
	tests := []struct {
		name        string
		req         RunRequest
		wantErr     string // 非空 = 期望入口错误（不派发）
		wantTimeout time.Duration
		wantGrace   time.Duration
	}{
		{
			name:    "Timeout=-1s fail-fast",
			req:     RunRequest{Argv: []string{"true"}, Timeout: -time.Second},
			wantErr: "Timeout 不能为负数",
		},
		{
			name:    "Timeout=-1ns fail-fast",
			req:     RunRequest{Argv: []string{"true"}, Timeout: -time.Nanosecond},
			wantErr: "Timeout 不能为负数",
		},
		{
			name:    "Grace=-1s fail-fast（口径对照）",
			req:     RunRequest{Argv: []string{"true"}, Grace: -time.Second},
			wantErr: "Grace 不能为负数",
		},
		{
			name:    "Timeout 与 Grace 同时为负：Grace 先判（既有顺序不变）",
			req:     RunRequest{Argv: []string{"true"}, Timeout: -time.Second, Grace: -time.Second},
			wantErr: "Grace 不能为负数",
		},
		{
			name:        "Timeout=0 套 10 分钟缺省（对照）",
			req:         RunRequest{Argv: []string{"true"}},
			wantTimeout: defaultTimeout,
			wantGrace:   killGrace,
		},
		{
			name:        "Timeout 正值原样透传（对照）",
			req:         RunRequest{Argv: []string{"true"}, Timeout: 42 * time.Second},
			wantTimeout: 42 * time.Second,
			wantGrace:   killGrace,
		},
		{
			name:        "Grace 正值原样透传（对照）",
			req:         RunRequest{Argv: []string{"true"}, Grace: 7 * time.Second},
			wantTimeout: defaultTimeout,
			wantGrace:   7 * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubExecutor{res: RunResult{ExitCode: 0}}
			req := tt.req
			req.Executor = stub
			res, err := RunDetailed(context.Background(), req)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("应返回含 %q 的入口错误, got %v", tt.wantErr, err)
				}
				if res.ExitCode != -1 {
					t.Fatalf("非法时长应返回 ExitCode=-1, got %d", res.ExitCode)
				}
				if stub.calls != 0 {
					t.Fatalf("非法时长不得派发 Executor（fail-fast），calls=%d", stub.calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("合法时长不应报错: %v", err)
			}
			if stub.calls != 1 {
				t.Fatalf("应派发 Executor 恰一次, calls=%d", stub.calls)
			}
			if stub.got.Timeout != tt.wantTimeout {
				t.Fatalf("Timeout 归一/透传 = %v, want %v", stub.got.Timeout, tt.wantTimeout)
			}
			if stub.got.Grace != tt.wantGrace {
				t.Fatalf("Grace 归一/透传 = %v, want %v", stub.got.Grace, tt.wantGrace)
			}
		})
	}
}

// TestRunDetailedNegativeTimeoutDoesNotRunLocalCommand 本地执行路径：负
// Timeout 在启动进程前被拒——命令一行都没跑（修前拿到 10 分钟预算跑成功）。
func TestRunDetailedNegativeTimeoutDoesNotRunLocalCommand(t *testing.T) {
	res, err := RunDetailed(context.Background(), RunRequest{
		Argv:    []string{"sh", "-c", "printf ran-with-negative-timeout"},
		Timeout: -time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "Timeout 不能为负数") {
		t.Fatalf("want Timeout 不能为负数, got %v", err)
	}
	if res.ExitCode != -1 {
		t.Fatalf("ExitCode 应为 -1, got %d", res.ExitCode)
	}
	if strings.Contains(res.Stdout, "ran-with-negative-timeout") {
		t.Fatalf("命令不应被执行，stdout=%q", res.Stdout)
	}
}
