package httpjson

// Retry-After 捕获/解析/取舍单测（收编自 oagentkit/llm 的 retryafter_test.go）。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	cases := map[string]time.Duration{
		"120":  120 * time.Second,
		"0":    0,
		"-5":   0,
		"":     0,
		"abc":  0,
		" 30 ": 30 * time.Second,
		// 可信上界（MaxServerRetryAfter=5min）正好采信：
		"300": 300 * time.Second,
		// 超可信上界的值**原样捕获**（#363）：采信与否由 SelectRetryDelay
		// 判定（超钳制 ⇒ 本地曲线），parse 层不折叠——「超钳制」与「无建议」
		// 必须可区分：
		"301": 301 * time.Second,
		"700": 700 * time.Second,
		// #343 回归：无上界时 time.Duration(secs)*time.Second 的 int64 回绕——
		// 18446744074 * 1e9 mod 2^64 = 290.448384ms，反被当成正常小退避采纳；
		// 9223372037 * 1e9 回绕成负值。两者都必须在乘法前拦为 0。
		"18446744074":          0,
		"9223372037":           0,
		"18446744073709551614": 0, // 64 位下 Atoi 范围错误 → 0
	}
	for in, want := range cases {
		if got := parseRetryAfter(in); got != want {
			t.Fatalf("parseRetryAfter(%q) = %v, want %v", in, got, want)
		}
	}
	// HTTP-date 形态：未来时间 → 正数；过去时间 → 0
	future := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(future); got <= 0 {
		t.Fatalf("未来 date 应为正: %v", got)
	}
	if got := parseRetryAfter(time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)); got != 0 {
		t.Fatalf("过去 date 应为 0: %v", got)
	}
}

func TestSelectRetryDelay(t *testing.T) {
	cases := []struct {
		name        string
		local, hint time.Duration
		want        time.Duration
	}{
		{"无建议→本地", 8 * time.Second, 0, 8 * time.Second},
		{"建议短于本地→采信", 8 * time.Second, 3 * time.Second, 3 * time.Second},
		{"建议长于本地但≤5min→采信", 8 * time.Second, 90 * time.Second, 90 * time.Second},
		{"建议超 5min→本地", 8 * time.Second, 10 * time.Minute, 8 * time.Second},
		{"建议超 5min 且长于本地→本地", 8 * time.Minute, 10 * time.Minute, 8 * time.Minute},
	}
	for _, c := range cases {
		if got := SelectRetryDelay(c.local, c.hint); got != c.want {
			t.Fatalf("%s: SelectRetryDelay(%v,%v) = %v, want %v", c.name, c.local, c.hint, got, c.want)
		}
	}
}

// 传输层端到端：429 + Retry-After 头 → ctx sink 捕获；非 429 不捕获；
// 无 sink 的请求捕获跳过不炸。
func TestRetryAfterTransportCaptures(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	tr := RetryAfterTransport{}
	ctx := WithRetryAfterSink(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got := RetryAfterFrom(ctx); got != 7*time.Second {
		t.Fatalf("sink 应捕获 7s: %v", got)
	}

	req2, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	resp2, err := tr.RoundTrip(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if calls.Load() != 2 {
		t.Fatalf("服务端应被调用两次: %d", calls.Load())
	}
}

// TestRetryAfterOverflowNotAdopted #343 端到端回归：服务端返回超大秒数
// （语义是「等 5.8 亿年」），修复前经 int64 回绕变成 290.448384ms 且恰好
// 通过 SelectRetryDelay 的可信闸被采纳——被 429 的端点反被更快重试。
// 修复后该值必须在解析层拦为 0，最终退避回落到本地曲线。
func TestRetryAfterOverflowNotAdopted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "18446744074")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	tr := RetryAfterTransport{}
	ctx := WithRetryAfterSink(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	if got := RetryAfterFrom(ctx); got != 0 {
		t.Fatalf("超大建议必须被拦为 0（不得捕获回绕值）: %v", got)
	}
	local := 2 * time.Second
	if got := SelectRetryDelay(local, RetryAfterFrom(ctx)); got != local {
		t.Fatalf("无采信建议时最终退避应为本地曲线 %v: %v", local, got)
	}
}

// TestRetryAfterOverCapObservableNotAdopted #363 回归：超可信上限（但不溢出）的
// 秒数建议必须**可观测**地进 sink——MaxServerRetryAfter「超过 5 分钟的建议不
// 直接采信」与 SelectRetryDelay「≤5min 或 < 本地曲线才采信，否则本地曲线」
// 两处声明都以「超钳制的建议值存在、在取舍层被降级」为前提；parse 层把超钳制
// 折叠成 0 后秒数形态的超钳制建议永远到不了取舍层，且下游无法区分「无建议」
// 与「建议超钳制」（oagentkit/agent/agentrun 的 Retry-After 门控实测被此盲掉，
// 其 TestWithRetryStillSkipsRerunOnHugeRateLimitHint 跟版转红）。
// 双判据缺一不可：可观测 + 不被采信（#343 的安全目标不回退）。
func TestRetryAfterOverCapObservableNotAdopted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "700") // 700s > 5min 可信上限，但远不溢出
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	tr := RetryAfterTransport{}
	ctx := WithRetryAfterSink(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	if got := RetryAfterFrom(ctx); got != 700*time.Second {
		t.Fatalf("超钳制建议应可观测捕获（#363）: %v", got)
	}
	if got := SelectRetryDelay(0, RetryAfterFrom(ctx)); got != 0 {
		t.Fatalf("超钳制建议不得被采信（#343 安全目标）: %v", got)
	}
	local := 2 * time.Second
	if got := SelectRetryDelay(local, RetryAfterFrom(ctx)); got != local {
		t.Fatalf("超钳制建议应回落本地曲线: %v", got)
	}
}

// TestParseRetryAfterPresence 钉死导出入口的语义裁决：0 = 合法且
// presence=true（立即重试），各 HTTP-date 形态过去时刻钳 0 但 ok=true，
// 缺失/非法/负数/超长值 (0, false)。固定 now，date 形态逐项精确比对。
func TestParseRetryAfterPresence(t *testing.T) {
	now := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		value  string
		want   time.Duration
		wantOK bool
	}{
		// 缺失与非法值：ok=false，走计算退避。
		{"missing empty", "", 0, false},
		{"missing whitespace", "   ", 0, false},
		{"garbage", "soon", 0, false},
		{"malformed date", "Wed, 32 Oct 2026 07:28:00 GMT", 0, false},
		{"date missing GMT", "Mon, 02 Jan 2006 15:04:05 UTC", 0, false},

		// delay-seconds：0 是合法建议（立即重试），负值/溢出是坏值。
		{"zero seconds", "0", 0, true},
		{"plus zero", "+0", 0, true},
		{"one second", "1", 1 * time.Second, true},
		{"plain seconds", "120", 120 * time.Second, true},
		{"explicit plus sign", "+45", 45 * time.Second, true},
		{"leading zeros", "007", 7 * time.Second, true},
		{"padded seconds", "  30  ", 30 * time.Second, true},
		{"negative seconds", "-10", 0, false},
		{"fractional seconds", "1.5", 0, false},
		{"unit suffix", "120s", 0, false},
		{"max representable seconds", "9223372036", 9223372036 * time.Second, true},
		{"first overflowing second", "9223372037", 0, false},
		{"wrap to small positive", "18446744074", 0, false},
		{"atol overflow", "99999999999999999999999", 0, false},

		// HTTP-date：三种格式都要接受；未来取差值，过去/现在钳 0 但 ok=true。
		{"IMF future", now.Add(2 * time.Minute).Format(http.TimeFormat), 2 * time.Minute, true},
		{"IMF past", now.Add(-time.Hour).Format(http.TimeFormat), 0, true},
		{"IMF now", now.Format(http.TimeFormat), 0, true},
		{"RFC 850 future", now.Add(30 * time.Second).Format(time.RFC850), 30 * time.Second, true},
		{"RFC 850 past", now.Add(-30 * time.Second).Format(time.RFC850), 0, true},
		{"asctime future", now.Add(90 * time.Second).Format(time.ANSIC), 90 * time.Second, true},
		{"asctime past", now.Add(-90 * time.Second).Format(time.ANSIC), 0, true},
		{"padded date", "  " + now.Add(time.Minute).Format(http.TimeFormat) + "  ", time.Minute, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseRetryAfter(tt.value, now)
			if ok != tt.wantOK {
				t.Fatalf("ParseRetryAfter(%q) ok = %v, want %v", tt.value, ok, tt.wantOK)
			}
			if got != tt.want {
				t.Fatalf("ParseRetryAfter(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

// TestParseRetryAfterLegacyWrapper 旧入口（时长-only）继续兼容：0/负值/缺失
// 都映射为 0，未来 date 为正；present 语义只在 ParseRetryAfter 暴露。
func TestParseRetryAfterLegacyWrapper(t *testing.T) {
	now := time.Now()
	if got := parseRetryAfter("0"); got != 0 {
		t.Fatalf(`parseRetryAfter("0") = %v, want 0`, got)
	}
	if got := parseRetryAfter("-1"); got != 0 {
		t.Fatalf(`parseRetryAfter("-1") = %v, want 0`, got)
	}
	future := now.Add(time.Minute).Format(http.TimeFormat)
	if got := parseRetryAfter(future); got <= 0 {
		t.Fatalf("parseRetryAfter(future) = %v, want > 0", got)
	}
}
