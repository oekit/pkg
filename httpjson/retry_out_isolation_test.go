package httpjson

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestDoJSONWithRetryOutIsolation（#850）：失败轮已解码写入的字段不得泄漏到
// 后续成功结果——每次尝试解码到独立临时值，成功后再一次性写回 out。
func TestDoJSONWithRetryOutIsolation(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			// 第一轮：a 解到 1 后 b 类型错误（A=1 已写入目标）。
			_, _ = w.Write([]byte(`{"a":1,"b":"bad"}`))
			return
		}
		_, _ = w.Write([]byte(`{"b":2}`))
	}))
	defer srv.Close()

	var out struct{ A, B int }
	out.A = 99 // 调用方预置值也应被成功响应整体替换
	reqFn := func() (Request, error) { return Request{URL: srv.URL}, nil }
	err := DoJSONWithRetry(context.Background(), srv.Client(), reqFn,
		RetryConfig{
			MaxAttempts: 2,
			BaseDelay:   1,
			MaxDelay:    1,
			Retryable:   func(error) bool { return true },
		}, &out)
	if err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if out.A != 0 || out.B != 2 {
		t.Fatalf("out = %+v, want {A:0 B:2}（失败轮字段不得泄漏）", out)
	}
}

// TestDoJSONWithRetryOutNil 回归：out==nil 的 fire-and-forget 语义不变。
func TestDoJSONWithRetryOutNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"a":1}`))
	}))
	defer srv.Close()
	reqFn := func() (Request, error) { return Request{URL: srv.URL}, nil }
	if err := DoJSONWithRetry(context.Background(), srv.Client(), reqFn, RetryConfig{MaxAttempts: 1}, nil); err != nil {
		t.Fatalf("out==nil 应成功: %v", err)
	}
}
