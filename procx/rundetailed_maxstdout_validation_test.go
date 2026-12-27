package procx

// RunRequest.MaxStdout 的非法值口径（#929）：与 Grace / Timeout 同口径
// fail-fast——负数在入口返回 error，不派发 Executor、不启动进程；0 仍取
// 8MB 缺省（maxChildStdout），正值原样透传。修前负值与 0 逐字节同形：
// 静默套 8MB 档，9MB 输出被裁到 8MB 并带「正常截断」留痕，配置非法被
// 掩盖成缺省档截断。

import (
	"context"
	"strings"
	"testing"
)

// TestRunDetailedNegativeMaxStdoutRejected 表驱动：负值 fail-fast、0 = 缺省、
// 正值原样透传；同时钉住入口校验顺序（Grace → Timeout → MaxStdout）。
func TestRunDetailedNegativeMaxStdoutRejected(t *testing.T) {
	tests := []struct {
		name          string
		req           RunRequest
		wantErr       string // 非空 = 期望入口错误（不派发）
		wantMaxStdout int
	}{
		{
			name:    "MaxStdout=-1 fail-fast",
			req:     RunRequest{Argv: []string{"true"}, MaxStdout: -1},
			wantErr: "MaxStdout 不能为负数",
		},
		{
			name:    "MaxStdout=-maxChildStdout fail-fast（大负值同样拒）",
			req:     RunRequest{Argv: []string{"true"}, MaxStdout: -maxChildStdout},
			wantErr: "MaxStdout 不能为负数",
		},
		{
			name:    "Grace 先于 MaxStdout 判（既有顺序不变）",
			req:     RunRequest{Argv: []string{"true"}, Grace: -1, MaxStdout: -1},
			wantErr: "Grace 不能为负数",
		},
		{
			name:    "Timeout 先于 MaxStdout 判（既有顺序不变）",
			req:     RunRequest{Argv: []string{"true"}, Timeout: -1, MaxStdout: -1},
			wantErr: "Timeout 不能为负数",
		},
		{
			name:          "MaxStdout=0 透传（缺省档由执行面归一，对照）",
			req:           RunRequest{Argv: []string{"true"}},
			wantMaxStdout: 0,
		},
		{
			name:          "MaxStdout 正值原样透传（对照）",
			req:           RunRequest{Argv: []string{"true"}, MaxStdout: 4096},
			wantMaxStdout: 4096,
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
					t.Fatalf("非法 MaxStdout 应返回 ExitCode=-1, got %d", res.ExitCode)
				}
				if stub.calls != 0 {
					t.Fatalf("非法 MaxStdout 不得派发 Executor（fail-fast），calls=%d", stub.calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("合法 MaxStdout 不应报错: %v", err)
			}
			if stub.calls != 1 {
				t.Fatalf("应派发 Executor 恰一次, calls=%d", stub.calls)
			}
			if stub.got.MaxStdout != tt.wantMaxStdout {
				t.Fatalf("MaxStdout 透传 = %d, want %d", stub.got.MaxStdout, tt.wantMaxStdout)
			}
		})
	}
}

// TestRunDetailedNegativeMaxStdoutDoesNotRunLocalCommand 本地执行路径：负
// MaxStdout 在启动进程前被拒——命令一行都没跑（修前静默套 8MB 缺省档照常执行）。
func TestRunDetailedNegativeMaxStdoutDoesNotRunLocalCommand(t *testing.T) {
	res, err := RunDetailed(context.Background(), RunRequest{
		Argv:      []string{"sh", "-c", "printf ran-with-negative-maxstdout"},
		MaxStdout: -1,
	})
	if err == nil || !strings.Contains(err.Error(), "MaxStdout 不能为负数") {
		t.Fatalf("want MaxStdout 不能为负数, got %v", err)
	}
	if res.ExitCode != -1 {
		t.Fatalf("ExitCode 应为 -1, got %d", res.ExitCode)
	}
	if strings.Contains(res.Stdout, "ran-with-negative-maxstdout") {
		t.Fatalf("命令不应被执行，stdout=%q", res.Stdout)
	}
}
