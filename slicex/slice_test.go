package slicex

import (
	"reflect"
	"testing"
)

func TestUnique(t *testing.T) {
	got := Unique([]int{1, 1, 2, 3, 2})
	expected := []int{1, 2, 3}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("expected %v, got %v", expected, got)
	}
}

func TestFilter(t *testing.T) {
	got := Filter([]int{1, 2, 3, 4, 5}, func(v int) bool { return v > 3 })
	expected := []int{4, 5}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("expected %v, got %v", expected, got)
	}
}

func TestMap(t *testing.T) {
	got := Map([]int{1, 2, 3}, func(v int) int { return v * 2 })
	expected := []int{2, 4, 6}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("expected %v, got %v", expected, got)
	}
}

func TestReduce(t *testing.T) {
	got := Reduce([]int{1, 2, 3, 4}, 0, func(acc, v int) int { return acc + v })
	if got != 10 {
		t.Errorf("expected 10, got %d", got)
	}
}

func TestJoin(t *testing.T) {
	if Join([]int64{1, 2, 3}, ",") != "1,2,3" {
		t.Error("expected '1,2,3'")
	}
	if Join([]string{"a", "b"}, "-") != "a-b" {
		t.Error("expected 'a-b'")
	}
}

func TestGroupBy(t *testing.T) {
	data := []int{1, 2, 3, 4, 5, 6}
	grouped := GroupBy(data, func(v int) string {
		if v%2 == 0 {
			return "even"
		}
		return "odd"
	})
	if len(grouped["odd"]) != 3 || len(grouped["even"]) != 3 {
		t.Errorf("expected 3 odd and 3 even, got %v", grouped)
	}
}

func TestToMap(t *testing.T) {
	type Item struct {
		ID   int
		Name string
	}
	items := []Item{{1, "a"}, {2, "b"}, {3, "c"}}
	m := ToMap(items, func(i Item) int { return i.ID })
	if m[2].Name != "b" {
		t.Error("expected b")
	}
}

func TestReverse(t *testing.T) {
	got := Reverse([]int{1, 2, 3})
	expected := []int{3, 2, 1}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("expected %v, got %v", expected, got)
	}
}

func TestFlatten(t *testing.T) {
	got := Flatten([][]int{{1, 2}, {3}, {4, 5}})
	expected := []int{1, 2, 3, 4, 5}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("expected %v, got %v", expected, got)
	}
}

func TestAppendIfAbsent(t *testing.T) {
	got := AppendIfAbsent([]string{"a", "b"}, "c")
	if len(got) != 3 || got[2] != "c" {
		t.Fatalf("追加新值: %v", got)
	}
	same := []string{"a", "b"}
	if got := AppendIfAbsent(same, "a"); len(got) != 2 || &got[0] != &same[0] {
		t.Fatalf("已存在应原样返回: %v", got)
	}
	if got := AppendIfAbsent(nil, "x"); len(got) != 1 || got[0] != "x" {
		t.Fatalf("nil 起步: %v", got)
	}
	nums := AppendIfAbsent([]int{1, 2}, 2)
	if len(nums) != 2 {
		t.Fatalf("泛型同样生效: %v", nums)
	}
}
