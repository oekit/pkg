// rank_test.go —— 确定性排序判据用例（自 goagent-kernel scheduling 随迁，pkg#784）。
package slicex

import (
	"slices"
	"testing"
)

func TestOrderDeterministicAndStable(t *testing.T) {
	type req struct{ id string }
	// 三个优先级 + 同优先级多键：断言「优先级降序、key 升序、输入次序不影响结果」。
	input := []req{
		{"gamma"}, {"beta"}, {"alpha"},
		{"mid-2"}, {"mid-1"},
		{"top-1"},
	}
	prio := func(r req) int {
		switch r.id {
		case "top-1":
			return 3
		case "mid-1", "mid-2":
			return 2
		default:
			return 1
		}
	}
	want := []string{"top-1", "mid-1", "mid-2", "alpha", "beta", "gamma"}

	got := Order(input, func(r req) string { return r.id }, prio)
	gotIDs := make([]string, 0, len(got))
	for _, r := range got {
		gotIDs = append(gotIDs, r.id)
	}
	if !slices.Equal(gotIDs, want) {
		t.Fatalf("排序口径不符：want %v got %v", want, gotIDs)
	}

	// 输入排列顺序不得影响结果：逐次旋转输入，输出必须逐字相同。
	rotated := slices.Clone(input)
	for range len(input) {
		rotated = append(rotated[1:], rotated[0])
		ids := make([]string, 0, len(rotated))
		for _, r := range Order(rotated, func(r req) string { return r.id }, prio) {
			ids = append(ids, r.id)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("输入重排后输出漂移：want %v got %v", want, ids)
		}
	}
}

func TestOrderZeroPriorityDefaultsLast(t *testing.T) {
	type req struct{ id string }
	// 未声明优先级（零值）排在所有声明过的后面：漏声明的拿最弱一档，不是最强。
	input := []req{{"plain"}, {"high"}}
	got := Order(input, func(r req) string { return r.id }, func(r req) int {
		if r.id == "high" {
			return 9
		}
		return 0
	})
	if len(got) != 2 || got[0].id != "high" || got[1].id != "plain" {
		t.Fatalf("零值优先级必须排在最后（实得 %v %v）", got[0].id, got[1].id)
	}
}

func TestTopKBoundaries(t *testing.T) {
	type req struct{ id string }
	input := []req{{"a"}, {"b"}, {"c"}}
	key := func(r req) string { return r.id }
	if got := TopK(input, key, nil, 0); got != nil {
		t.Fatalf("n=0 必须返回空（实得 %v）", got)
	}
	if got := TopK(input, key, nil, -1); got != nil {
		t.Fatalf("n<0 必须返回空（实得 %v）", got)
	}
	if got := TopK(input, key, nil, 99); len(got) != 3 {
		t.Fatalf("n 超过元素数时取全集（实得 %d 个）", len(got))
	}
	// 输入为空：不 panic，返回 nil。
	if got := TopK(nil, key, nil, 2); got != nil {
		t.Fatalf("空输入必须返回 nil（实得 %v）", got)
	}
	// prioFunc 为 nil：同组内按 key 升序。
	got := TopK(input, key, nil, 3)
	ids := make([]string, 0, len(got))
	for _, r := range got {
		ids = append(ids, r.id)
	}
	if !slices.Equal(ids, []string{"a", "b", "c"}) {
		t.Fatalf("nil prioFunc 时必须按 key 升序（实得 %v）", ids)
	}
}
