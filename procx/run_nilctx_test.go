//go:build !windows

package procx

import (
	"strings"
	"testing"
)

// TestRunNilContext 回归：nil ctx 不得让 Run panic——与 RunDetailed 同口径
// （#529/#554：入口归一为 context.Background()）。
//
// newCmd 内部已做 contextx.OrBackground，但 Run 自身后续仍用原始 ctx 调
// ctx.Err() 与 context.WithoutCancel(ctx)：命令跑完后在收尾的 ctx.Err()
// 处 nil 接口解引用 panic（Start 失败路径的 ctx.Err() 同病）。
func TestRunNilContext(t *testing.T) {
	//nolint:staticcheck // SA1012：传 nil ctx 正是本测试点
	res, err := Run(nil, "sh", []string{"-c", "printf nil-ctx-ok"})
	if err != nil {
		t.Fatalf("nil ctx 本地执行失败: %v", err)
	}
	if res == nil {
		t.Fatal("nil ctx 本地执行结果为空")
	}
	if !strings.Contains(string(res.Stdout), "nil-ctx-ok") {
		t.Fatalf("stdout = %q, want nil-ctx-ok", res.Stdout)
	}

	// Start 失败路径同样不得 nil 解引用（应如实返回启动错误）。
	//nolint:staticcheck // SA1012：传 nil ctx 正是本测试点
	if _, err := Run(nil, "procx-no-such-binary-xyz", nil); err == nil {
		t.Fatal("不存在的可执行文件应返回启动错误")
	}
}
