package mathx

import (
	"strings"
	"testing"
)

// TestRoundFloorNegativePrecisionFailFast（#872）：Round/Floor 对负精度显式
// fail-fast，panic 文案指向本次调用的函数与参数 n（不再经 toFixed 泄出
// 「precise must be >= 0」的跨函数文案），且 godoc 已声明该契约。
func TestRoundFloorNegativePrecisionFailFast(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
		want string
	}{
		{"Round", func() { Round(3.456, -1) }, "mathx: Round: n must be >= 0, got -1"},
		{"Floor", func() { Floor(3.999, -2) }, "mathx: Floor: n must be >= 0, got -2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("%s 负精度应 panic fail-fast", c.name)
				}
				msg, ok := r.(string)
				if !ok || !strings.Contains(msg, c.want) {
					t.Fatalf("panic 文案 = %v, want 含 %q（且不得是 precise 的跨函数文案）", r, c.want)
				}
				if strings.Contains(msg, "precise") {
					t.Fatalf("Round/Floor 不得泄出 toFixed 的 precise 文案: %v", msg)
				}
			}()
			c.fn()
		})
	}
	// 非负精度行为不变（含 n=0 与溢出档返回原值）。
	if got := Round(3.456, 2); got != 3.46 {
		t.Fatalf("Round(3.456, 2) = %v, want 3.46", got)
	}
	if got := Floor(3.999, 2); got != 3.99 {
		t.Fatalf("Floor(3.999, 2) = %v, want 3.99", got)
	}
	if got := Round(1.5, 400); got != 1.5 {
		t.Fatalf("溢出档应返回原值: got %v", got)
	}
}
