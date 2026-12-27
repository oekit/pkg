package httpjson

import (
	"context"
	"testing"
)

// #923 回归钉：no-store 带值形态（no-store="x" / no-store=1）此前与 no-store
// 整段全等比较匹配不上，响应体被照常写进 ETag 存储（#288 fail-closed 门禁在
// 畸形指令上 fail-open）。现按 RFC 9111 §5.2 的指令名比对：任意 no-store=值
// 一律 fail-closed；值里出现 no-store 的其它指令（x-custom=no-store）不受影响。
func TestCacheControlNoStore_DirectiveName(t *testing.T) {
	tests := []struct {
		name string
		cc   string
		want bool
	}{
		{"无值形态（既有）", "no-store", true},
		{"大小写不敏感（既有）", "NO-STORE", true},
		{"并列指令（既有）", "max-age=0, no-store, must-revalidate", true},
		{"带引号值", `no-store="x"`, true},
		{"带 token 值", "no-store=1", true},
		{"并列指令中的带值形态", `max-age=0, no-store="x"`, true},
		{"带值形态大小写不敏感", "NO-STORE=1", true},
		{"空值", "no-store=", true},
		{"等号两侧空白", "no-store = 1", true},
		{"值里出现 no-store 的其它指令不受 gate", "x-custom=no-store", false},
		{"no-cache 不受 gate", "no-cache", false},
		{"max-age=0 不受 gate", "max-age=0", false},
		{"空头", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cacheControlNoStore(tt.cc); got != tt.want {
				t.Errorf("cacheControlNoStore(%q) = %v, want %v", tt.cc, got, tt.want)
			}
		})
	}
}

// TestWithETag_NoStoreValueFormsFailClosed 端到端对齐 #923 复现表：带值畸形
// 形态与无值形态同口径——首请求不入存储，续请求不带 If-None-Match。
func TestWithETag_NoStoreValueFormsFailClosed(t *testing.T) {
	for _, cc := range []string{
		"no-store",
		"NO-STORE",
		`no-store="x"`,
		"no-store=1",
		`max-age=0, no-store="x"`,
	} {
		t.Run(cc, func(t *testing.T) {
			srv := newCCServer(t, `"v1"`, `{"n":1}`, cc)
			store := NewMemETagStore()
			key := CanonicalETagKey("GET", srv.srv.URL)
			for i := range 2 {
				var out struct{ N int }
				if err := DoJSON(context.Background(), srv.srv.Client(), Request{URL: srv.srv.URL}, &out, WithETag(store, key)); err != nil {
					t.Fatalf("第 %d 次 DoJSON: %v", i+1, err)
				}
				if out.N != 1 {
					t.Fatalf("第 %d 次 out.N = %d, want 1", i+1, out.N)
				}
			}
			if _, _, ok := store.Get(key); ok {
				t.Fatalf("Cache-Control %q 不得入存储（fail-closed）", cc)
			}
			_, inm := srv.records()
			if len(inm) != 2 {
				t.Fatalf("请求计数 = %d, want 2", len(inm))
			}
			for i, v := range inm {
				if v != "" {
					t.Fatalf("第 %d 次请求带 If-None-Match=%q（no-store 不得缓存）", i+1, v)
				}
			}
		})
	}
}
