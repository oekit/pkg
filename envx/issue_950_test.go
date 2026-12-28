package envx

import (
	"reflect"
	"testing"
)

// #950 回归：environ 内同名键按先到先得（与 procx.ChildEnv 纪律及 libc
// getenv 口径一致）。旧实现 last-wins，同一 environ 下 envx 解析结论与
// 子进程实际取值相反。
func TestResolveWhitelistFrom_DuplicateEnvironFirstWins(t *testing.T) {
	environ := []string{"PROBE_DUP_KEY=first-value", "PROBE_DUP_KEY=second-value"}
	got, err := ResolveWhitelistFrom(environ, []string{"PROBE_DUP_KEY"})
	if err != nil {
		t.Fatalf("ResolveWhitelistFrom: %v", err)
	}
	want := []string{"PROBE_DUP_KEY=first-value"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v（environ 重复键应取首个值）", got, want)
	}

	// 间隔重复同理：只认第一条。
	got, err = ResolveWhitelistFrom([]string{"A=1", "B=2", "A=3"}, []string{"A", "B=lit"})
	if err != nil {
		t.Fatalf("ResolveWhitelistFrom: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"A=1", "B=lit"}) {
		t.Fatalf("got %v, want [A=1 B=lit]", got)
	}

	// 对照：单条 environ 解析不变。
	got, err = ResolveWhitelistFrom([]string{"K=v"}, []string{"K"})
	if err != nil || !reflect.DeepEqual(got, []string{"K=v"}) {
		t.Fatalf("单条对照: got=%v err=%v", got, err)
	}
}
