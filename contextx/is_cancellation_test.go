package contextx

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestIsCancellation 双哨兵判定 + errors.Is 解包透传（消费方依赖两者：
// 包装后的 ctx.Err 必须仍可判）。
func TestIsCancellation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"Canceled", context.Canceled, true},
		{"DeadlineExceeded", context.DeadlineExceeded, true},
		{"包装 Canceled", fmt.Errorf("do: %w", context.Canceled), true},
		{"包装 DeadlineExceeded 双层", fmt.Errorf("a: %w", fmt.Errorf("b: %w", context.DeadlineExceeded)), true},
		{"普通错误", errors.New("boom"), false},
		{"ctx.Err 活跃 ctx", context.Background().Err(), false},
	}
	for _, tc := range cases {
		if got := IsCancellation(tc.err); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}

	// 真取消路径： canceled ctx 的 Err() 必须判真。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !IsCancellation(ctx.Err()) {
		t.Fatal("canceled ctx.Err() 应判真")
	}
	tctx, tcancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer tcancel()
	<-tctx.Done()
	if !IsCancellation(tctx.Err()) {
		t.Fatal("timeout ctx.Err() 应判真")
	}
}
