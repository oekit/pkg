package httpjson

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDoRawReturnsStatusAndBody DoRaw 返回**原始**状态码与报文（不判 2xx）。
func TestDoRawReturnsStatusAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":"XY","ttl":30}`))
		case "/conflict":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"他人占用"}`))
		case "/long":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("0123456789"))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	client := srv.Client()

	res, err := DoRaw(ctx, client, Request{Method: http.MethodGet, URL: srv.URL + "/ok"}, 0)
	if err != nil || res.StatusCode != http.StatusOK || string(res.Body) != `{"code":"XY","ttl":30}` {
		t.Fatalf("DoRaw(ok) = (%+v, %v)", res, err)
	}
	if res.Truncated {
		t.Fatal("完整报文不应标记 Truncated")
	}

	// 非 2xx：状态码与**原文**都要拿到（调用方自己映射语义）
	res, err = DoRaw(ctx, client, Request{Method: http.MethodGet, URL: srv.URL + "/conflict"}, 0)
	if err != nil || res.StatusCode != http.StatusConflict || string(res.Body) != `{"error":"他人占用"}` {
		t.Fatalf("DoRaw(conflict) = (%+v, %v)", res, err)
	}
}

// TestDoRawExposesResponseHeader DoRaw 透出响应头（#697）。
//
// 缺陷成因：DoRaw 的返回结构只有状态码/响应体/截断标记，响应头**没有任何出口**
// ⇒ 消费方为了读一个 Retry-After（429/503 退避）或限流元数据，只能放弃 DoRaw
// 退回手写 net/http 请求层，顺带丢掉本包的限容读体、截断可观测与连接复用排空。
func TestDoRawExposesResponseHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "90")
		w.Header().Set("X-Test-Header", "test-value")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, 0)
	if err != nil {
		t.Fatalf("DoRaw: %v", err)
	}
	if got := res.Header.Get("Retry-After"); got != "90" {
		t.Fatalf("Retry-After = %q，期望 \"90\"", got)
	}
	if got := res.Header.Get("X-Test-Header"); got != "test-value" {
		t.Fatalf("X-Test-Header = %q，期望 \"test-value\"", got)
	}
	// 新增字段不得改变既有字段的语义
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("StatusCode = %d，期望 %d", res.StatusCode, http.StatusTooManyRequests)
	}
	if string(res.Body) != `{"error":"rate limited"}` {
		t.Fatalf("Body = %q", res.Body)
	}
	if res.Truncated {
		t.Fatal("完整报文不应标记 Truncated")
	}
}

// TestDoRawHeaderNilOnTransportError 传输层错误没有响应头可言 ⇒ Header 为 nil。
func TestDoRawHeaderNilOnTransportError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // 关掉 ⇒ 连接必失败（传输层错误）

	res, err := DoRaw(context.Background(), http.DefaultClient, Request{URL: url}, 0)
	if err == nil {
		t.Fatalf("连不上时应返回 err，实际 (%+v, nil)", res)
	}
	if res.Header != nil {
		t.Fatalf("传输层错误时 Header 应为 nil，实际 %v", res.Header)
	}
}

// TestDoRawRespectsLimit 读体上限生效（防异常服务端刷屏放大内存）。
func TestDoRawRespectsLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, 4)
	if err != nil {
		t.Fatalf("DoRaw: %v", err)
	}
	if len(res.Body) != 4 {
		t.Fatalf("读体上限未生效: 期望 4 字节，实得 %d", len(res.Body))
	}
}

// TestDoRawReportsTruncation 回归测试：报文被截断时必须**如实标记**。
//
// 缺陷成因：DoRaw 用 io.LimitReader(resp.Body, limit) 读体，超限部分直接
// 丢弃，调用方拿到的 body 与完整报文**无法区分**——拿半截 JSON 去解析会得到
// 难以定位的解析错误，拿半截报文进错误文案会丢服务端的说明文字。
func TestDoRawReportsTruncation(t *testing.T) {
	big := bytes.Repeat([]byte("A"), 20000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(big)
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, 1024)
	if err != nil {
		t.Fatalf("DoRaw: %v", err)
	}
	if len(res.Body) != 1024 {
		t.Fatalf("截断长度不对：%d", len(res.Body))
	}
	if !res.Truncated {
		t.Fatal("报文被截断但 Truncated 未标记：调用方无法区分截断与完整")
	}
}

// TestDoRawNotTruncatedWhenWithinLimit 未超限时不标记 Truncated。
func TestDoRawNotTruncatedWhenWithinLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, 1024)
	if err != nil {
		t.Fatalf("DoRaw: %v", err)
	}
	if res.Truncated {
		t.Fatal("报文未超限却标记了 Truncated")
	}
	if string(res.Body) != "0123456789" {
		t.Fatalf("报文内容不对：%q", res.Body)
	}
}

// TestDoRawBodyExactlyAtLimit 报文长度**正好等于** limit 时不算截断。
func TestDoRawBodyExactlyAtLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, 10)
	if err != nil {
		t.Fatalf("DoRaw: %v", err)
	}
	if res.Truncated {
		t.Fatal("报文长度正好等于 limit，不应标记 Truncated")
	}
}

// TestDoRawConnectionReused 服务端侧统计新建连接数：连续多次请求若响应体被
// 读走（含排空），连接应当被复用（新建连接数不随请求数增长）。
//
// 缺陷成因：此前只读到 limit 就 Close，响应体剩余部分没人读——Go 的 transport
// 只有在 body 被读完时才把连接放回空闲池 ⇒ 连接被丢弃 ⇒ 每次调用都要重建
// TCP（+ TLS 握手）。
//
// 报文必须**大于** limit 才会触发：body 比 limit 小时 LimitReader 已经把它
// 读完了，压根不需要排空。
func TestDoRawConnectionReused(t *testing.T) {
	big := bytes.Repeat([]byte("A"), 10*1024)
	var newConns int
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(big)
	}))
	srv.Config.ConnState = func(c net.Conn, state http.ConnState) {
		if state == http.StateNew {
			newConns++
		}
	}
	srv.Start()
	defer srv.Close()

	client := srv.Client()
	for i := range 5 {
		res, err := DoRaw(context.Background(), client, Request{URL: srv.URL}, 1024)
		if err != nil {
			t.Fatalf("DoRaw #%d: %v", i, err)
		}
		if !res.Truncated {
			t.Fatalf("第 %d 次应被截断", i)
		}
	}
	if newConns > 1 {
		t.Fatalf("连接未被复用：5 次请求新建了 %d 条连接（应为 1 条）", newConns)
	}
}

// TestDoRawKeepsHeaderWhenTruncated 截断路径必须**保留响应头**：半截 429 报文
// + Retry-After 恰是响应头最有用的场景——截断把头一起丢掉，退避建议就跟着
// 没了，调用方只剩一个「半截 JSON」。
//
// 为什么测这个：既有的截断用例只断言 Body 长度与 Truncated 标记；若回归成
// 「截断时 Header 置 nil」，那些用例全绿。
func TestDoRawKeepsHeaderWhenTruncated(t *testing.T) {
	const limit = 16
	big := bytes.Repeat([]byte("A"), 4096)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.Header().Set("X-Request-Id", "req-1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write(big)
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, limit)
	if err != nil {
		t.Fatalf("DoRaw: %v", err)
	}
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("StatusCode = %d，期望 %d", res.StatusCode, http.StatusTooManyRequests)
	}
	if !res.Truncated {
		t.Fatal("大 body + 有限 limit ⇒ Truncated 应为 true")
	}
	if len(res.Body) != limit {
		t.Fatalf("Body 应截到 limit=%d，实得 %d", limit, len(res.Body))
	}
	if res.Header == nil {
		t.Fatal("截断时响应头不得置 nil（退避建议会随截断一起丢）")
	}
	if got := res.Header.Get("Retry-After"); got != "30" {
		t.Fatalf("截断时响应头应保留，Retry-After = %q，期望 \"30\"", got)
	}
	if got := res.Header.Get("X-Request-Id"); got != "req-1" {
		t.Fatalf("截断时响应头应保留，X-Request-Id = %q，期望 \"req-1\"", got)
	}
}

// TestDoRawReadBodyErrorCarriesStatusAndHeader 读体失败分支的三元组：handler
// 写完响应头后中断连接 ⇒ 错误非 nil、状态码与响应头**仍带出**、Body 为 nil。
//
// 为什么测这个：调用方拿到 err 时往往还要用状态码/响应头做决策（重试、退避、
// 排障）；这组组合语义没有钉子，调用方就会写出「err != nil 就什么都不看」或
// 「err != nil 时仍读 Body」的误用。
func TestDoRawReadBodyErrorCarriesStatusAndHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// 响应头已完整写出（客户端已收到），随后只写半截 body 就断开连接 ⇒
		// 客户端读体失败（unexpected EOF），但状态码与响应头已经拿到。
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nX-Marker: marker-1\r\nContent-Length: 100\r\n\r\npartial")
		_ = buf.Flush()
	}))
	defer srv.Close()

	res, err := DoRaw(context.Background(), srv.Client(), Request{URL: srv.URL}, 0)
	if err == nil {
		t.Fatal("handler 写头后中断连接 ⇒ 读体应失败")
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("读体失败时状态码应仍带出，got %d，期望 %d", res.StatusCode, http.StatusOK)
	}
	if res.Header == nil {
		t.Fatal("读体失败时响应头应仍带出")
	}
	if got := res.Header.Get("X-Marker"); got != "marker-1" {
		t.Fatalf("读体失败时响应头应仍带出，X-Marker = %q，期望 \"marker-1\"", got)
	}
	if res.Body != nil {
		t.Fatalf("读体失败时 Body 应为 nil，got %v", res.Body)
	}
}
