package httpjson

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// #964 回归钉：304 重验证响应带 Cache-Control: no-store 时不得沿用缓存条目。
// 服务端首访 200 可缓存，此后在 304 上改口 no-store——条目必须被清除并
// 降级为无条件重发一次，后续请求不得再注入 If-None-Match。
func TestWithETag_304NoStoreDropsEntry(t *testing.T) {
	var mu sync.Mutex
	var inms []string
	switched := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inm := r.Header.Get("If-None-Match")
		mu.Lock()
		inms = append(inms, inm)
		wasSwitched := switched
		mu.Unlock()
		if !wasSwitched && inm == "" {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Cache-Control", "max-age=60")
			_, _ = w.Write([]byte(`{"n":1}`))
			return
		}
		mu.Lock()
		switched = true
		mu.Unlock()
		if inm != "" {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`{"n":2}`))
	}))
	defer srv.Close()

	store := NewMemETagStore()
	key := CanonicalETagKey("GET", srv.URL)
	ctx := context.Background()

	var out1 struct{ N int }
	if err := DoJSON(ctx, srv.Client(), Request{URL: srv.URL}, &out1, WithETag(store, key)); err != nil {
		t.Fatalf("第 1 次 DoJSON: %v", err)
	}
	if out1.N != 1 {
		t.Fatalf("第 1 次 out.N = %d, want 1", out1.N)
	}

	var out2 struct{ N int }
	if err := DoJSON(ctx, srv.Client(), Request{URL: srv.URL}, &out2, WithETag(store, key)); err != nil {
		t.Fatalf("第 2 次 DoJSON: %v", err)
	}
	if out2.N != 2 {
		t.Fatalf("第 2 次 out.N = %d, want 2（304 no-store 后应无条件重发取新体，而非重放旧缓存）", out2.N)
	}

	var out3 struct{ N int }
	if err := DoJSON(ctx, srv.Client(), Request{URL: srv.URL}, &out3, WithETag(store, key)); err != nil {
		t.Fatalf("第 3 次 DoJSON: %v", err)
	}
	if out3.N != 2 {
		t.Fatalf("第 3 次 out.N = %d, want 2", out3.N)
	}

	mu.Lock()
	got := append([]string(nil), inms...)
	mu.Unlock()
	// 请求序列：call1 无 INM；call2 首发 INM 触发 304，降级重发无 INM；
	// call3 无 INM。304 之后不得再出现 If-None-Match。
	if len(got) != 4 {
		t.Fatalf("请求次数 = %d, want 4（%q）", len(got), got)
	}
	if got[0] != "" || got[1] != `"v1"` {
		t.Fatalf("前两个请求 If-None-Match = %q, want [\"\" \"\\\"v1\\\"\"]", got[:2])
	}
	for i, v := range got[2:] {
		if v != "" {
			t.Fatalf("304 之后第 %d 个请求带 If-None-Match=%q（条目应已清除）", i+1, v)
		}
	}
	if etag, _, ok := store.Get(key); ok && etag != "" {
		t.Fatalf("store 仍持有可注入条目 etag=%q", etag)
	}
}

// #964 同分支（RFC 9111 §4.3.4）：304 响应带新 ETag 时同步更新存储 validator，
// 下一次请求注入新 ETag。
func TestWithETag_304UpdatesValidator(t *testing.T) {
	var mu sync.Mutex
	var inms []string
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inm := r.Header.Get("If-None-Match")
		mu.Lock()
		inms = append(inms, inm)
		n++
		cur := n
		mu.Unlock()
		switch {
		case cur == 1:
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(`{"n":1}`))
		case inm == `"v1"`:
			w.Header().Set("ETag", `"v2"`)
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Header().Set("ETag", `"v2"`)
			_, _ = w.Write([]byte(`{"n":2}`))
		}
	}))
	defer srv.Close()

	store := NewMemETagStore()
	key := CanonicalETagKey("GET", srv.URL)
	ctx := context.Background()
	var out struct{ N int }
	for i := range 2 {
		if err := DoJSON(ctx, srv.Client(), Request{URL: srv.URL}, &out, WithETag(store, key)); err != nil {
			t.Fatalf("第 %d 次 DoJSON: %v", i+1, err)
		}
	}
	if out.N != 1 {
		t.Fatalf("out.N = %d, want 1（304 重放缓存体）", out.N)
	}
	if err := DoJSON(ctx, srv.Client(), Request{URL: srv.URL}, &out, WithETag(store, key)); err != nil {
		t.Fatalf("第 3 次 DoJSON: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), inms...)
	mu.Unlock()
	if len(got) != 3 || got[2] != `"v2"` {
		t.Fatalf("请求 If-None-Match 序列 = %q, want 第 3 次为 \"v2\"", got)
	}
}
