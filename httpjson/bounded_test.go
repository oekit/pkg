package httpjson

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestReadBounded 对已有 *http.Response 做有界读体：不判状态码、
// 超过 limit 截断并如实标 Truncated、剩余 body 排空、不关闭 resp.Body。
func TestReadBounded(t *testing.T) {
	closed := false
	body := io.NopCloser(strings.NewReader("0123456789"))
	resp := &http.Response{
		StatusCode: http.StatusTeapot,
		Header:     http.Header{"X-Id": []string{"abc"}},
		Body: struct {
			io.Reader
			io.Closer
		}{body, closeFunc(func() { closed = true })},
	}
	raw, err := ReadBounded(resp, 4)
	if err != nil {
		t.Fatalf("ReadBounded 报错: %v", err)
	}
	if string(raw.Body) != "0123" {
		t.Fatalf("Body = %q, want %q", raw.Body, "0123")
	}
	if !raw.Truncated {
		t.Fatal("超限应标记 Truncated=true")
	}
	if raw.StatusCode != http.StatusTeapot {
		t.Fatalf("StatusCode = %d, want 418（不判状态码）", raw.StatusCode)
	}
	if raw.Header.Get("X-Id") != "abc" {
		t.Fatalf("Header 未透出: %v", raw.Header)
	}
	if closed {
		t.Fatal("ReadBounded 不得关闭 resp.Body（由调用方负责 Close）")
	}
	// 排空后读不到剩余字节。
	rest, _ := io.ReadAll(resp.Body)
	if len(rest) != 0 {
		t.Fatalf("body 应已排空，剩余 %q", rest)
	}

	// 未超限：Truncated=false；limit<=0 走 maxBody。
	resp2 := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("hello"))}
	raw2, err := ReadBounded(resp2, 0)
	if err != nil {
		t.Fatalf("ReadBounded(limit=0) 报错: %v", err)
	}
	if string(raw2.Body) != "hello" || raw2.Truncated {
		t.Fatalf("limit<=0 应读全集: %q truncated=%v", raw2.Body, raw2.Truncated)
	}
}

func TestReadBounded_NilGuards(t *testing.T) {
	if _, err := ReadBounded(nil, 10); err == nil {
		t.Fatal("nil resp 应报错")
	}
	if _, err := ReadBounded(&http.Response{StatusCode: 200}, 10); err == nil {
		t.Fatal("Body 为 nil 应报错")
	}
}

type closeFunc func()

func (f closeFunc) Close() error { f(); return nil }

// TestDecodeJSON 限容读体 + 超限显式报错 + 解码；空 body / out==nil 跳过解码。
func TestDecodeJSON(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	// 正常解码。
	var got payload
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"name":"ok"}`))}
	if derr := DecodeJSON(resp, &got, 1024); derr != nil {
		t.Fatalf("DecodeJSON 报错: %v", derr)
	}
	if got.Name != "ok" {
		t.Fatalf("解码结果 = %+v, want name=ok", got)
	}

	// 超限：返回 ErrBodyTooLarge，不拿半截 JSON 解码。
	var tooLong payload
	resp = &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("0123456789"))}
	err := DecodeJSON(resp, &tooLong, 4)
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("超限应返回 ErrBodyTooLarge，实际 %v", err)
	}
	if tooLong.Name != "" {
		t.Fatalf("超限不得解码: %+v", tooLong)
	}

	// 空 body / out==nil 跳过解码（与 DoJSON #158/#189 同口径）。
	resp = &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}
	if derr := DecodeJSON(resp, &got, 1024); derr != nil {
		t.Fatalf("空 body 应跳过解码: %v", derr)
	}
	resp = &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("not-json"))}
	if derr := DecodeJSON(resp, nil, 1024); derr != nil {
		t.Fatalf("out==nil 应跳过解码: %v", derr)
	}

	// 非法 JSON 报「响应解析失败」包装错误。
	resp = &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{bad"))}
	err = DecodeJSON(resp, &got, 1024)
	if err == nil || !strings.Contains(err.Error(), "响应解析失败") {
		t.Fatalf("非法 JSON 应报解析错误，实际 %v", err)
	}
}
