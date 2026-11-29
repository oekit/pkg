package timex

import (
	"math"
	"testing"
	"time"
)

// TestAddJitterBoundaries 饱和与退化边界（随机流不做确定性断言——只钉
// 「结果落在 [delay, delay+span) ∪ {MaxInt64}」的不变量）。
func TestAddJitterBoundaries(t *testing.T) {
	t.Parallel()

	// span<=0：原样返回，不加抖动。
	if got := AddJitter(5*time.Second, 0); got != 5*time.Second {
		t.Fatalf("span=0 应原样返回: got %v", got)
	}
	if got := AddJitter(5*time.Second, -3); got != 5*time.Second {
		t.Fatalf("span<0 应原样返回: got %v", got)
	}

	// 结果区间不变量：1000 次采样全部落在 [delay, delay+span)。
	delay, span := time.Second, int64(time.Second)
	for i := 0; i < 1000; i++ {
		got := AddJitter(delay, span)
		if got < delay || got >= delay+time.Duration(span) {
			t.Fatalf("第 %d 次采样越界: %v 不在 [%v, %v)", i, got, delay, delay+time.Duration(span))
		}
	}

	// 饱和：delay+span 溢出时封顶 MaxInt64，不回绕成负数。
	if got := AddJitter(math.MaxInt64, 100); got != time.Duration(math.MaxInt64) {
		t.Fatalf("溢出应封顶 MaxInt64: got %v", got)
	}
	if got := AddJitter(time.Duration(math.MaxInt64)-50, 100); got != time.Duration(math.MaxInt64) {
		t.Fatalf("近溢出应封顶 MaxInt64: got %v", got)
	}
}
