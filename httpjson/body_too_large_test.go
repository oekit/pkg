package httpjson

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDoJSONBodyTooLarge（#849）：2xx 响应超过 maxBody 时必须显式返回
// ErrBodyTooLarge，与 DecodeJSON（#832）同口径——不静默截断后把半截 JSON
// 交给 decodeOK 报成误导性的解析错误，也不在 out==nil 时静默成功。
func TestDoJSONBodyTooLarge(t *testing.T) {
	oversize := strings.Repeat("a", maxBody+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(oversize))
	}))
	defer srv.Close()

	ctx := context.Background()
	req := Request{URL: srv.URL}

	var out map[string]any
	err := DoJSON(ctx, srv.Client(), req, &out)
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("超限应返回 ErrBodyTooLarge，实际 %v", err)
	}
	if strings.Contains(err.Error(), "响应解析失败") {
		t.Fatalf("超限不应报成 JSON 解析错误: %v", err)
	}

	// out==nil（fire-and-forget）同样显式上抛超限信号。
	if err := DoJSON(ctx, srv.Client(), req, nil); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("out==nil 超限应返回 ErrBodyTooLarge，实际 %v", err)
	}

	// 恰好 maxBody 字节不判超限（边界）。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat(" ", maxBody)))
	}))
	defer srv2.Close()
	if err := DoJSON(ctx, srv2.Client(), Request{URL: srv2.URL}, nil); err != nil {
		t.Fatalf("恰好 maxBody 不应报超限: %v", err)
	}
}
