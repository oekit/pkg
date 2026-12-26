package pii

import (
	"reflect"
	"testing"
)

// TestDisposeMapKeysCollisionWithExistingKey（#852）：冲突消解生成的 #n 后缀
// 必须避开原有普通键（含普通键本身的最终形态），不丢条目且结果确定。
func TestDisposeMapKeysCollisionWithExistingKey(t *testing.T) {
	in := map[string]any{
		"13800005678":   "a",
		"13811115678":   "b",
		"138****5678#1": "ordinary",
		"138****5678#2": "ordinary2",
	}
	for i := 0; i < 100; i++ {
		out, _ := ApplyValue(SurfaceToolResults, in)
		m, ok := out.(map[string]any)
		if !ok {
			t.Fatalf("结果类型 = %T, want map[string]any", out)
		}
		if len(m) != len(in) {
			t.Fatalf("第 %d 次：条目数 = %d, want %d（不得丢条目）: %v", i, len(m), len(in), m)
		}
		if m["138****5678#1"] != "ordinary" || m["138****5678#2"] != "ordinary2" {
			t.Fatalf("第 %d 次：原有普通键被抢占: %v", i, m)
		}
		seen := map[any]bool{}
		for _, v := range m {
			if seen[v] {
				t.Fatalf("第 %d 次：值重复（条目丢失）: %v", i, m)
			}
			seen[v] = true
		}
		for _, want := range []string{"a", "b", "ordinary", "ordinary2"} {
			if !seen[want] {
				t.Fatalf("第 %d 次：值 %q 丢失: %v", i, want, m)
			}
		}
	}
	// 重复调用逐字一致。
	first, _ := ApplyValue(SurfaceToolResults, in)
	for i := 0; i < 20; i++ {
		again, _ := ApplyValue(SurfaceToolResults, in)
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("结果不确定: %v vs %v", first, again)
		}
	}
}
