package contextx

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestIsCanceled 纯取消判定：Canceled 判真，DeadlineExceeded **不**静音
// （与 IsCancellation 的语义分野即本函数的存在理由——后台循环里超时是
// 真故障，不能被联合谓词吞掉；pkg#650）。
func TestIsCanceled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"Canceled", context.Canceled, true},
		{"DeadlineExceeded 不判真", context.DeadlineExceeded, false},
		{"包装 Canceled", fmt.Errorf("do: %w", context.Canceled), true},
		{"包装 DeadlineExceeded 双层不判真", fmt.Errorf("a: %w", fmt.Errorf("b: %w", context.DeadlineExceeded)), false},
		{"普通错误", errors.New("boom"), false},
	}
	for _, tc := range cases {
		if got := IsCanceled(tc.err); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}

	// 真取消路径：canceled ctx 的 Err() 判真。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !IsCanceled(ctx.Err()) {
		t.Fatal("canceled ctx.Err() 应判真")
	}
	// 真超时路径：timeout ctx 的 Err() 不判真（与 IsCancellation 分野）。
	tctx, tcancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer tcancel()
	<-tctx.Done()
	if IsCanceled(tctx.Err()) {
		t.Fatal("timeout ctx.Err() 不应判真（超时不是取消）")
	}
}

// TestIsTimeout 纯超时判定：DeadlineExceeded 判真，Canceled **不**判真
// （分层回落面要区分「超时→回落」与「取消→不回落」；pkg#650）。
func TestIsTimeout(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"DeadlineExceeded", context.DeadlineExceeded, true},
		{"Canceled 不判真", context.Canceled, false},
		{"包装 DeadlineExceeded", fmt.Errorf("do: %w", context.DeadlineExceeded), true},
		{"包装 Canceled 双层不判真", fmt.Errorf("a: %w", fmt.Errorf("b: %w", context.Canceled)), false},
		{"普通错误", errors.New("boom"), false},
	}
	for _, tc := range cases {
		if got := IsTimeout(tc.err); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}

	// 真超时路径：timeout ctx 的 Err() 判真。
	tctx, tcancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer tcancel()
	<-tctx.Done()
	if !IsTimeout(tctx.Err()) {
		t.Fatal("timeout ctx.Err() 应判真")
	}
	// 真取消路径：canceled ctx 的 Err() 不判真（与 IsCancellation 分野）。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if IsTimeout(ctx.Err()) {
		t.Fatal("canceled ctx.Err() 不应判真（取消不是超时）")
	}
}

// TestPredicateFamily 联合/窄变体三分域互斥对账：同一错误在三个谓词下的
// 真值组合必须与语义一一对应（联合 = 纯取消 ∪ 纯超时，窄变体互不吞）。
func TestPredicateFamily(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		err             error
		uni, can, timed bool
	}{
		{"nil", nil, false, false, false},
		{"Canceled", context.Canceled, true, true, false},
		{"DeadlineExceeded", context.DeadlineExceeded, true, false, true},
		{"普通错误", errors.New("boom"), false, false, false},
		{"包装 Canceled", fmt.Errorf("do: %w", context.Canceled), true, true, false},
		{"包装 DeadlineExceeded", fmt.Errorf("do: %w", context.DeadlineExceeded), true, false, true},
	}
	for _, tc := range cases {
		if got := IsCancellation(tc.err); got != tc.uni {
			t.Fatalf("%s: IsCancellation got %v want %v", tc.name, got, tc.uni)
		}
		if got := IsCanceled(tc.err); got != tc.can {
			t.Fatalf("%s: IsCanceled got %v want %v", tc.name, got, tc.can)
		}
		if got := IsTimeout(tc.err); got != tc.timed {
			t.Fatalf("%s: IsTimeout got %v want %v", tc.name, got, tc.timed)
		}
		if tc.can && tc.timed {
			t.Fatalf("%s: 窄变体互斥被破坏（Canceled 与 DeadlineExceeded 不可同真）", tc.name)
		}
	}
}
