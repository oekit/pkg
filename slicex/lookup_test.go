package slicex

import (
	"reflect"
	"testing"
)

// ===== #737 查找面 =====

func TestContains(t *testing.T) {
	cases := []struct {
		name string
		s    []string
		v    string
		want bool
	}{
		{"命中", []string{"a", "b"}, "b", true},
		{"未命中", []string{"a", "b"}, "c", false},
		{"nil 切片", nil, "a", false},
		{"空切片", []string{}, "a", false},
		{"零值元素命中", []string{""}, "", true},
		{"零值元素未命中", []string{"a"}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Contains(tc.s, tc.v); got != tc.want {
				t.Fatalf("Contains(%v, %q) = %v, want %v", tc.s, tc.v, got, tc.want)
			}
		})
	}
}

func TestIndexOf(t *testing.T) {
	cases := []struct {
		name string
		s    []string
		v    string
		want int
	}{
		{"命中首位", []string{"a", "b"}, "a", 0},
		{"命中中位", []string{"a", "b", "c"}, "b", 1},
		{"未命中", []string{"a", "b"}, "z", -1},
		{"nil 切片", nil, "a", -1},
		{"空切片", []string{}, "a", -1},
		{"多命中取首个", []string{"a", "b", "a"}, "a", 0},
		{"零值元素命中首位", []string{"", "b"}, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IndexOf(tc.s, tc.v); got != tc.want {
				t.Fatalf("IndexOf(%v, %q) = %d, want %d", tc.s, tc.v, got, tc.want)
			}
		})
	}
}

func TestFind(t *testing.T) {
	// 关键判据：命中零值元素时 ok 位必须为 true（与未命中的 false 分得开）——
	// 这正是 First 的裸零值返回形态分不开的那一层。
	cases := []struct {
		name   string
		s      []string
		fn     func(string) bool
		want   string
		wantOK bool
	}{
		{"命中", []string{"a", "b"}, func(v string) bool { return v == "b" }, "b", true},
		{"未命中返回零值", []string{"a"}, func(v string) bool { return v == "z" }, "", false},
		{"nil 切片", nil, func(string) bool { return true }, "", false},
		{"空切片", []string{}, func(string) bool { return true }, "", false},
		{"命中零值元素 ok 位为真", []string{"", "a"}, func(v string) bool { return v == "" }, "", true},
		{"多命中取首个", []string{"a", "b", "a"}, func(v string) bool { return v == "a" }, "a", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Find(tc.s, tc.fn)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("Find(%v) = (%q, %v), want (%q, %v)", tc.s, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// Find 与 First 的语义分工：同一命中条件下，Find 的 ok 位恒等于
// 「是否真的找到」——包括命中零值元素的情形。
func TestFind_ZeroValueHitDistinguishableFromMiss(t *testing.T) {
	got, ok := Find([]string{""}, func(v string) bool { return v == "" })
	if !ok {
		t.Fatal("Find 命中零值元素时 ok 位应为 true（与未命中的 false 分得开）")
	}
	if got != "" {
		t.Fatalf("Find 命中零值元素应返回零值本身, got %q", got)
	}
}

// ===== #741 集合原语 =====

func TestUnion(t *testing.T) {
	cases := []struct {
		name   string
		first  []string
		second []string
		want   []string
	}{
		{"合并去重保序", []string{"a", "b"}, []string{"b", "c"}, []string{"a", "b", "c"}},
		{"first 为 nil", nil, []string{"a"}, []string{"a"}},
		{"second 为 nil", []string{"a"}, nil, []string{"a"}},
		{"两侧均为 nil", nil, nil, []string{}},
		{"全重复", []string{"a", "a"}, []string{"a"}, []string{"a"}},
		{"空切片", []string{}, []string{}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Union(tc.first, tc.second)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Union(%v, %v) = %v, want %v", tc.first, tc.second, got, tc.want)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	cases := []struct {
		name string
		list []string
		vs   []string
		want []string
	}{
		{"移除中间元素", []string{"a", "b", "c"}, []string{"b"}, []string{"a", "c"}},
		{"移除多个元素", []string{"a", "b", "c", "d"}, []string{"b", "d"}, []string{"a", "c"}},
		{"移除不存在的元素", []string{"a", "b"}, []string{"z"}, []string{"a", "b"}},
		{"nil 列表", nil, []string{"a"}, nil},
		{"空列表", []string{}, []string{"a"}, []string{}},
		{"无待移除元素时保序", []string{"c", "a", "b"}, nil, []string{"c", "a", "b"}},
		{"移除全部", []string{"a", "b"}, []string{"a", "b"}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Remove(tc.list, tc.vs...)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Remove(%v, %v) = %v, want %v", tc.list, tc.vs, got, tc.want)
			}
		})
	}
}

// Remove 不修改入参切片。
func TestRemove_DoesNotMutateInput(t *testing.T) {
	list := []string{"a", "b", "c"}
	_ = Remove(list, "b")
	if !reflect.DeepEqual(list, []string{"a", "b", "c"}) {
		t.Fatalf("Remove 修改了入参切片: %v", list)
	}
}

// ===== #748 键序化 =====

func TestSortedKeys(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]int
		want []string
	}{
		{"字典序", map[string]int{"c": 3, "a": 1, "b": 2}, []string{"a", "b", "c"}},
		{"nil map", nil, []string{}},
		{"空 map", map[string]int{}, []string{}},
		{"单键", map[string]int{"z": 1}, []string{"z"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SortedKeys(tc.m)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SortedKeys(%v) = %v, want %v", tc.m, got, tc.want)
			}
		})
	}
}

// 确定性判据：同一 map 多次取值序恒定（map 迭代顺序随机 ⇒ 这是
// SortedKeys 存在的全部理由）。
func TestSortedKeys_Deterministic(t *testing.T) {
	m := map[string]int{"e": 5, "a": 1, "d": 4, "b": 2, "c": 3}
	first := SortedKeys(m)
	for i := 0; i < 50; i++ {
		got := SortedKeys(m)
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("SortedKeys 第 %d 次取值不一致: %v vs %v", i, got, first)
		}
	}
}

func TestSortedKeysFunc(t *testing.T) {
	cases := []struct {
		name string
		m    map[int]int
		cmp  func(a, b int) int
		want []int
	}{
		{"按数值升序", map[int]int{3: 1, 1: 1, 2: 1}, func(a, b int) int { return a - b }, []int{1, 2, 3}},
		{"按降序", map[int]int{1: 1, 3: 1, 2: 1}, func(a, b int) int { return b - a }, []int{3, 2, 1}},
		{"nil map", nil, func(a, b int) int { return a - b }, []int{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SortedKeysFunc(tc.m, tc.cmp)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SortedKeysFunc(%v) = %v, want %v", tc.m, got, tc.want)
			}
		})
	}
}

// ===== #749 重复检测 =====

func TestFirstDuplicate(t *testing.T) {
	cases := []struct {
		name    string
		s       []string
		wantVal string
		wantIdx int
		wantOK  bool
	}{
		{"首个重复", []string{"a", "b", "a"}, "a", 2, true},
		{"多次重复取最早", []string{"a", "a", "a"}, "a", 1, true},
		{"无重复", []string{"a", "b", "c"}, "", -1, false},
		{"nil 切片", nil, "", -1, false},
		{"空切片", []string{}, "", -1, false},
		{"单元素", []string{"a"}, "", -1, false},
		{"零值元素重复", []string{"", "a", ""}, "", 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			val, idx, ok := FirstDuplicate(tc.s)
			if val != tc.wantVal || idx != tc.wantIdx || ok != tc.wantOK {
				t.Fatalf("FirstDuplicate(%v) = (%q, %d, %v), want (%q, %d, %v)",
					tc.s, val, idx, ok, tc.wantVal, tc.wantIdx, tc.wantOK)
			}
		})
	}
}
