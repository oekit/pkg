package httpjson

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// #946 回归：no-store 拆在第二条 Cache-Control 字段行里也必须生效（RFC 9110
// §5.3 同名字段行可合并、RFC 9111 §4.2.1 冲突取最严格指令）。旧实现
// resp.Header.Get 只读首行，第二行 no-store 被无视、fail-closed 门禁 fail-open。
func TestWithETag_NoStoreAcrossFieldLines(t *testing.T) {
	tests := []struct {
		name string
		cc   []string
		want bool // 是否应入存储
	}{
		{"control: max-age=60", []string{"max-age=60"}, true},
		{"control: no-store 单行", []string{"no-store"}, false},
		{"control: no-store 带引号值", []string{"no-store=\"x\""}, false},
		{"max-age=60 + 第二行 no-store", []string{"max-age=60", "no-store"}, false},
		{"max-age=60 + 第二行 no-store 带引号值", []string{"max-age=60", "no-store=\"x\""}, false},
		{"public + 第二行 no-store", []string{"public", "no-store"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var inm []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				inm = append(inm, r.Header.Get("If-None-Match"))
				mu.Unlock()
				for _, v := range tt.cc {
					w.Header().Add("Cache-Control", v)
				}
				w.Header().Set("ETag", "\"v1\"")
				_, _ = w.Write([]byte("{\"n\":1}"))
			}))
			defer srv.Close()

			store := NewMemETagStore()
			key := CanonicalETagKey("GET", srv.URL)
			for i := range 2 {
				var out struct{ N int }
				if err := DoJSON(context.Background(), srv.Client(), Request{URL: srv.URL}, &out, WithETag(store, key)); err != nil {
					t.Fatalf("第 %d 次 DoJSON: %v", i+1, err)
				}
				if out.N != 1 {
					t.Fatalf("第 %d 次 out.N = %d, want 1", i+1, out.N)
				}
			}
			_, _, stored := store.Get(key)
			if stored != tt.want {
				t.Fatalf("入存储 = %v, want %v（Cache-Control 行 %q）", stored, tt.want, tt.cc)
			}
			mu.Lock()
			got := append([]string(nil), inm...)
			mu.Unlock()
			if len(got) != 2 {
				t.Fatalf("请求计数 = %d, want 2", len(got))
			}
			if got[0] != "" {
				t.Fatalf("首请求不得带 If-None-Match: %q", got[0])
			}
			if tt.want && got[1] != "\"v1\"" {
				t.Fatalf("可缓存条目续请求应带 If-None-Match=\"v1\", got %q", got[1])
			}
			if !tt.want && got[1] != "" {
				t.Fatalf("no-store 条目续请求不得带 If-None-Match, got %q", got[1])
			}
		})
	}
}

// #951 回归：WithETagVary 的 vary 分区键必须按多条同名字段行的合并语义取值
// （RFC 9110 §5.3）。旧实现 h.Get 只读首条字段行：两行 Accept（xml + json）
// 与单行 xml 落进同一分区，304 重放送达旧变体。
func TestWithETagVary_MultiFieldLineAccept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if inm := r.Header.Get("If-None-Match"); inm == "\"v-xml\"" || inm == "\"v-json\"" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		joined := strings.Join(r.Header.Values("Accept"), ", ")
		if strings.Contains(joined, "json") {
			w.Header().Set("ETag", "\"v-json\"")
			_, _ = w.Write([]byte("{\"variant\":\"json\"}"))
			return
		}
		w.Header().Set("ETag", "\"v-xml\"")
		_, _ = w.Write([]byte("{\"variant\":\"xml\"}"))
	}))
	defer srv.Close()

	store := NewMemETagStore()
	do := func(h func(http.Header)) string {
		t.Helper()
		var out map[string]any
		req := Request{URL: srv.URL + "/probe", Header: h}
		if err := DoJSON(context.Background(), srv.Client(), req, &out, WithETagVary(store, "GET /probe", "Accept")); err != nil {
			t.Fatalf("DoJSON: %v", err)
		}
		variant, _ := out["variant"].(string)
		return variant
	}

	// 1. 单行 xml 基线：写入 xml 分区
	if got := do(func(h http.Header) { h.Set("Accept", "application/xml") }); got != "xml" {
		t.Fatalf("基线变体 = %q, want xml", got)
	}
	// 2. 两条字段行 xml + json（RFC 9110 §5.3 语义等价于合并单行）：必须得 json
	if got := do(func(h http.Header) {
		h.Add("Accept", "application/xml")
		h.Add("Accept", "application/json")
	}); got != "json" {
		t.Fatalf("两条字段行 Accept 变体 = %q, want json（分区键只读了首条字段行？）", got)
	}
	// 3. 合并单行对照：与形态 2 语义等价 → 同分区，命中 json 变体
	if got := do(func(h http.Header) { h.Set("Accept", "application/xml, application/json") }); got != "json" {
		t.Fatalf("合并单行对照变体 = %q, want json", got)
	}
	// 4. 单行 json 对照
	if got := do(func(h http.Header) { h.Set("Accept", "application/json") }); got != "json" {
		t.Fatalf("单行 json 变体 = %q, want json", got)
	}
}

// #953 回归：传输层失败的错误文本不得携带请求 URL 的完整 query
// （token-in-query 凭据随错误进日志）。错误面只保留到 path，query 非空时
// 追加占位 ?***；errors.As 仍能取到 *url.Error。
func TestTransportErrorRedactsQuery(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	const query = "access_token=S3CRET1&private_token=S3CRET2&Signature=S3CRET3"
	client := &http.Client{Timeout: 3 * time.Second}

	faces := []struct {
		name string
		fn   func() error
	}{
		{"DoJSON", func() error {
			return DoJSON(context.Background(), client, Request{URL: deadURL + "/v1/x?" + query}, nil)
		}},
		{"DoRaw", func() error {
			_, err := DoRaw(context.Background(), client, Request{URL: deadURL + "/v1/x?" + query}, 0)
			return err
		}},
	}
	for _, f := range faces {
		t.Run(f.name, func(t *testing.T) {
			err := f.fn()
			if err == nil {
				t.Fatal("连接已关闭的服务必失败")
			}
			msg := err.Error()
			for _, secret := range []string{"S3CRET1", "S3CRET2", "S3CRET3"} {
				if strings.Contains(msg, secret) {
					t.Fatalf("错误文本泄漏 query 凭据 %s: %s", secret, msg)
				}
			}
			if !strings.Contains(msg, "/v1/x") {
				t.Errorf("错误文本应仍含 host+path 便于排障: %s", msg)
			}
			if !strings.Contains(msg, "?***") {
				t.Errorf("query 非空时应带 ?*** 占位: %s", msg)
			}
			var ue *url.Error
			if !errors.As(err, &ue) {
				t.Fatalf("errors.As(*url.Error) 应可穿透: %v", err)
			}
			if strings.Contains(ue.URL, "S3CRET") {
				t.Errorf("url.Error.URL 仍含凭据: %s", ue.URL)
			}
		})
	}

	// 对照：无 query 的失败 URL 不追加占位
	t.Run("无query不追加占位", func(t *testing.T) {
		err := DoJSON(context.Background(), client, Request{URL: deadURL + "/v1/x"}, nil)
		if err == nil {
			t.Fatal("连接已关闭的服务必失败")
		}
		if msg := err.Error(); strings.Contains(msg, "?***") {
			t.Errorf("无 query 时不应追加 ?***: %s", msg)
		}
	})

	// 构造请求失败出口（畸形 URL）同样不回显 query
	t.Run("构造请求失败", func(t *testing.T) {
		bad := Request{URL: "http://example.invalid/v1/x?" + query + "\x7f"}
		for _, fn := range []func() error{
			func() error { return DoJSON(context.Background(), client, bad, nil) },
			func() error {
				_, err := DoRaw(context.Background(), client, bad, 0)
				return err
			},
		} {
			err := fn()
			if err == nil {
				t.Fatal("畸形 URL 应构造失败")
			}
			msg := err.Error()
			for _, secret := range []string{"S3CRET1", "S3CRET2", "S3CRET3"} {
				if strings.Contains(msg, secret) {
					t.Fatalf("构造失败错误文本泄漏 query 凭据 %s: %s", secret, msg)
				}
			}
			if !strings.Contains(msg, "/v1/x") {
				t.Errorf("构造失败错误文本应保留 path: %s", msg)
			}
		}
	})
}
