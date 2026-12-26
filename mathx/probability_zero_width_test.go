package mathx

import (
	"strings"
	"testing"
)

// TestProbabilityElemsZeroWidthBucketPanics（#879）：中间小权重在浮点累加里
// 被吃掉导致零宽桶（band[i] == band[i-1]）时 fail-fast——不再正常返回一份
// 永远选不到该桶的失真分布。
func TestProbabilityElemsZeroWidthBucketPanics(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("ProbabilityElems([1,1e-17,1], 1) 未 panic——零宽桶被静默放行")
		}
		msg, _ := r.(string)
		if !strings.Contains(msg, "zero-width bucket") {
			t.Fatalf("panic 应指明零宽桶，got %v", r)
		}
	}()
	_ = ProbabilityElems([]float64{1, 1e-17, 1}, 1)
}

// TestProbabilityElemsAllBucketsReachable 成对判据：正常输入每个桶宽度 ≥ 1
// 且可被选中，与上面的 fail-fast 互补。
func TestProbabilityElemsAllBucketsReachableGuard(t *testing.T) {
	band := ProbabilityElems([]float64{1, 0.5, 2, 0.25}, 100)
	for i := 1; i < len(band); i++ {
		if band[i] <= band[i-1] {
			t.Fatalf("正常输入出现零宽桶: band=%v", band)
		}
	}
	if band[0] < 1 {
		t.Fatalf("band[0] = %d, want >= 1", band[0])
	}
}
