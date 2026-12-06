package slicex

import "testing"

// TestReverse_DoesNotMutateInput 回归护栏：Reverse 返回新切片，不修改原始
// 切片。
func TestReverse_DoesNotMutateInput(t *testing.T) {
	src := []int{1, 2, 3}
	got := Reverse(src)
	got[0] = 99
	if src[0] != 1 {
		t.Fatal("Reverse 应返回新切片，不修改原始切片")
	}
}
