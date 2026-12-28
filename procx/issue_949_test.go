package procx

import (
	"testing"
)

// #949 回归：env 构造入口对键为空/带首尾空白的畸形条目必须构造期 fail-fast
// panic（与 envx.checkKeyShape 同口径），不得静默降级。
//   - InheritAllExcept 的 "=NAME" 此前被忽略 → 剔除请求蒸发、泄漏侧 fail-open；
//   - ChildEnv 的 "=K=V" 此前落入 keep 分支 → 字面注入失效 + 缺省值回归。
func TestEnvConstructionRejectsMalformedKeyEntries(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
	}{
		{"InheritAllExcept: =SECRET_NAME", func() { InheritAllExcept([]string{"=PROBE_SECRET_TOKEN"}) }},
		{"InheritAllExcept: 首位为空白", func() { InheritAllExcept([]string{" PROBE_SECRET_TOKEN"}) }},
		{"InheritAllExcept: 键带尾部空白", func() { InheritAllExcept([]string{"PROBE_SECRET_TOKEN =1"}) }},
		{"InheritAllExcept: 空串条目", func() { InheritAllExcept([]string{""}) }},
		{"ChildEnv: =CI=custom", func() { ChildEnv([]string{"=CI=custom"}) }},
		{"ChildEnv: 键带尾部空白", func() { ChildEnv([]string{"CI =1"}) }},
		{"ChildEnv: 裸名带首空白", func() { ChildEnv([]string{" CI"}) }},
		{"ChildEnv: 空串条目", func() { ChildEnv([]string{""}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("畸形空键条目应构造期 panic（fail-fast，仓规总则①）")
				}
			}()
			tc.fn()
		})
	}
}

// 对照：合法条目（裸名 / KEY=VALUE / 字面压过缺省）行为不变。
func TestEnvConstructionValidEntriesUnaffected(t *testing.T) {
	t.Setenv("PROCX_949_TOKEN", "keep-me")

	// InheritAllExcept 的 KEY=VALUE 形态仍按名剔除
	env := InheritAllExcept([]string{"PROCX_949_TOKEN=drop-me"})
	if n, _ := countKey(env, "PROCX_949_TOKEN"); n != 0 {
		t.Fatalf("PROCX_949_TOKEN 应被剔除（实得 %d 次）", n)
	}

	// ChildEnv 的合法字面注入仍压过缺省 CI=1
	got := ChildEnv([]string{"CI=custom"})
	if n, vals := countKey(got, "CI"); n != 1 || vals[0] != "custom" {
		t.Fatalf("CI 字面注入应得唯一 custom: n=%d vals=%v", n, vals)
	}
}
