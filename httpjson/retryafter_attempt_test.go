package httpjson

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// attemptSnapshotRT 记录每次物理调用进入时的 sink 快照与到达时刻，并按序
// 回：第 1 次 429+Retry-After: 1，第 2 次无头 429，第 3 次 200。
type attemptSnapshotRT struct {
	mu     sync.Mutex
	calls  int
	before []time.Duration
	at     []time.Time
}

func (rt *attemptSnapshotRT) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	n := rt.calls
	rt.calls++
	rt.before = append(rt.before, RetryAfterFrom(req.Context()))
	rt.at = append(rt.at, time.Now())
	rt.mu.Unlock()

	hdr := make(http.Header)
	resp := &http.Response{StatusCode: http.StatusOK, Header: hdr, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Request: req}
	switch n {
	case 0:
		hdr.Set("Retry-After", "1")
		resp.StatusCode = http.StatusTooManyRequests
		resp.Body = io.NopCloser(strings.NewReader("rate limited"))
	case 1:
		resp.StatusCode = http.StatusTooManyRequests
		resp.Body = io.NopCloser(strings.NewReader("rate limited"))
	}
	return resp, nil
}

// TestDoJSONWithRetry_ClearsStaleRetryAfterPerAttempt 回归：DoJSONWithRetry
// 跨尝试复用同一 sink 时，每次物理调用前必须 ClearRetryAfter——尝试1 429
// 带 Retry-After，尝试2 无响应头 429 不得读到旧建议（sink 快照为 0），退避
// 也只走本地曲线而非旧窗口。
func TestDoJSONWithRetry_ClearsStaleRetryAfterPerAttempt(t *testing.T) {
	rt := &attemptSnapshotRT{}
	ctx := WithRetryAfterSink(context.Background())
	client := &http.Client{Transport: RetryAfterTransport{Base: rt}}

	var out struct {
		Ok bool `json:"ok"`
	}
	err := DoJSONWithRetry(ctx, client,
		func() (Request, error) { return Request{URL: "http://example.invalid/limited"}, nil },
		RetryConfig{MaxAttempts: 3, BaseDelay: 10 * time.Millisecond, MaxDelay: 20 * time.Millisecond},
		&out)
	if err != nil {
		t.Fatalf("第 3 次应成功，got %v", err)
	}
	if !out.Ok {
		t.Fatal("应解码出 ok=true")
	}
	if rt.calls != 3 {
		t.Fatalf("应发生 3 次物理调用，got %d", rt.calls)
	}
	for i, d := range rt.before {
		if d != 0 {
			t.Fatalf("第 %d 次物理调用前 sink 应已清零，got %v（before=%v）", i+1, d, rt.before)
		}
	}
	if got := RetryAfterFrom(ctx); got != 0 {
		t.Fatalf("第二次 429 无响应头，sink 应为 0，got %v", got)
	}
	// 第 1→2 跳：本次限流且带建议，照常采信（≈1s）。
	if gap := rt.at[1].Sub(rt.at[0]); gap < 900*time.Millisecond {
		t.Errorf("429+Retry-After:1 后应采信建议（gap=%v，want >=900ms）", gap)
	}
	// 第 2→3 跳：第 2 次 429 无响应头，不得复用第 1 次的旧窗口（否则 ≈1s）。
	if gap := rt.at[2].Sub(rt.at[1]); gap >= 900*time.Millisecond {
		t.Errorf("第二次无头 429 复用了旧 Retry-After（gap=%v，want <900ms 的本地曲线）", gap)
	}
}
