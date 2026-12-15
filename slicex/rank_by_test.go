// rank_by_test.go —— 比较器版数值优先级排序用例（pkg#794）。
package slicex

import (
	"cmp"
	"slices"
	"testing"
)

type procMetric struct {
	pid    int
	cpuPct float64
}

// 指标 Top-K 现场（manage-agent#80）：指标值降序、同值按 pid 数值升序。
func cmpProcMetric(a, b procMetric) int {
	if c := cmp.Compare(b.cpuPct, a.cpuPct); c != 0 {
		return c
	}
	return cmp.Compare(a.pid, b.pid)
}

func TestOrderByFloatPriorityNumericTie(t *testing.T) {
	input := []procMetric{
		{pid: 10, cpuPct: 1.5},
		{pid: 9, cpuPct: 1.5},
		{pid: 7, cpuPct: 12.34},
		{pid: 2, cpuPct: 0.01},
	}
	// 1.5 的平局按 pid 数值序（9 在 10 前——字符串字典序会得出相反结果）。
	want := []int{7, 9, 10, 2}

	got := OrderBy(input, cmpProcMetric)
	gotPIDs := make([]int, 0, len(got))
	for _, m := range got {
		gotPIDs = append(gotPIDs, m.pid)
	}
	if !slices.Equal(gotPIDs, want) {
		t.Fatalf("排序口径不符：want %v got %v", want, gotPIDs)
	}

	// 输入重排后输出逐字相同（确定性钉子）。
	rotated := slices.Clone(input)
	for range len(input) {
		rotated = append(rotated[1:], rotated[0])
		pids := make([]int, 0, len(rotated))
		for _, m := range OrderBy(rotated, cmpProcMetric) {
			pids = append(pids, m.pid)
		}
		if !slices.Equal(pids, want) {
			t.Fatalf("输入重排后输出漂移：want %v got %v", want, pids)
		}
	}

	// 不改输入。
	if !slices.Equal(input, []procMetric{{10, 1.5}, {9, 1.5}, {7, 12.34}, {2, 0.01}}) {
		t.Fatalf("OrderBy 不得改写输入切片：%v", input)
	}

	// TopKBy 与 OrderBy 同口径取前 n。
	top := TopKBy(input, cmpProcMetric, 2)
	if len(top) != 2 || top[0].pid != 7 || top[1].pid != 9 {
		t.Fatalf("TopKBy 结果不符：%v", top)
	}
}

func TestOrderByStableAndBoundaries(t *testing.T) {
	input := []procMetric{{pid: 3, cpuPct: 1}, {pid: 1, cpuPct: 1}, {pid: 2, cpuPct: 1}}
	same := func(a, b procMetric) int { return 0 }

	// cmp 全相等 ⇒ 稳定排序保留输入次序。
	got := OrderBy(input, same)
	if len(got) != 3 || got[0].pid != 3 || got[1].pid != 1 || got[2].pid != 2 {
		t.Fatalf("相等键必须保留输入次序：%v", got)
	}
	// cmp 为 nil 等同全部相等，仍返回副本。
	got = OrderBy(input, nil)
	if len(got) != 3 || got[0].pid != 3 {
		t.Fatalf("nil cmp 必须保留输入次序：%v", got)
	}
	got[0].pid = 99
	if input[0].pid != 3 {
		t.Fatalf("返回值必须是副本，不得共享底层数组")
	}

	// 空输入 / nil 输入返回 nil。
	if OrderBy(nil, same) != nil {
		t.Fatalf("nil 输入必须返回 nil")
	}
	if OrderBy([]procMetric{}, same) != nil {
		t.Fatalf("空输入必须返回 nil")
	}

	// TopKBy 边界：n<=0 返回 nil（含负值）；n 超过元素数取全集。
	if TopKBy(input, same, 0) != nil {
		t.Fatalf("n=0 必须返回 nil")
	}
	if TopKBy(input, same, -1) != nil {
		t.Fatalf("n<0 必须返回 nil")
	}
	if got := TopKBy(input, same, 99); len(got) != 3 {
		t.Fatalf("n 超过元素数时应取全集（实得 %d）", len(got))
	}
	if TopKBy(nil, same, 2) != nil {
		t.Fatalf("空输入 TopKBy 必须返回 nil")
	}
}
