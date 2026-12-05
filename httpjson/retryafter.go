package httpjson

// Retry-After 捕获与消费：配额型端点在 429 响应里携带 Retry-After（秒数或
// HTTP-date），服务端建议比本地指数退避更准——限流窗口还剩多久只有端点知道。
//
// 管线三段：
//   1. capture：RetryAfterTransport 包装 RoundTripper，429 响应读取 Retry-After
//      写入请求 ctx 中的 sink（透明；非 429 原样透传）；
//   2. 安装：WithRetryAfterSink 在重试环上游注入 sink（消费方与传输层以此相遇）；
//   3. 消费：RetryAfterFrom 读取建议，重试环按 SelectRetryDelay 的钳制规则
//      取舍——建议 >0 且（≤5min 或 < 本地曲线值）才取代本地退避。
//
// 隐私与内存：sink 只存一个时长；未安装 sink 的请求零开销。
// 收编自 oagentkit/llm 的 retryafter.go（v0.10.41 起单源在此）。

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MaxServerRetryAfter 服务端退避建议的可信上限：超过 5 分钟的建议不直接采信
// （长时间限流应交由上层 failover/切换处置，而非原地等）。
const MaxServerRetryAfter = 5 * time.Minute

type retryAfterHolder struct {
	mu sync.Mutex
	d  time.Duration
}

func (h *retryAfterHolder) set(d time.Duration) {
	h.mu.Lock()
	h.d = d
	h.mu.Unlock()
}

func (h *retryAfterHolder) get() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.d
}

type retryAfterKey struct{}

// WithRetryAfterSink 在 ctx 注入 sink（重试环上游调用一次；传输层据此回写）。
func WithRetryAfterSink(ctx context.Context) context.Context {
	return context.WithValue(ctx, retryAfterKey{}, &retryAfterHolder{})
}

// RetryAfterFrom 读取最近一次 429 的服务端建议（0 = 无可表示的建议——未捕获/
// 解析失败/数值荒谬；超可信上限的建议原样返回，采信与否由 SelectRetryDelay 判定，
// #363）。重试环在计算退避时调用。
// sink 不随尝试清除：仅对本次失败确为限流的场景采信（陈旧建议不得套用到
// 非限流错误上），门控归调用方的重试策略。跨尝试复用同一 sink 的自建重试
// 环应在每次物理调用前 ClearRetryAfter（#496）。
func RetryAfterFrom(ctx context.Context) time.Duration {
	if h, ok := ctx.Value(retryAfterKey{}).(*retryAfterHolder); ok {
		return h.get()
	}
	return 0
}

// ClearRetryAfter 作废 sink 中已捕获的建议并返回作废前的值（诊断用；未安装
// sink 返回 0）。
//
// 给第三方自建重试环的按尝试清除原语（#496）：sink 此前只写不清——跨尝试
// 复用同一 sink 时，某一轮 429 不带 Retry-After 头，RetryAfterFrom 仍返回
// 上一轮的旧窗口，陈旧建议被当成「本轮也是限流」的证据采信。正确姿势是
// **每次物理调用前 Clear**（或读完建议后立即 Clear）：本轮确为限流且带
// 响应头时传输层会重新写入；不带则读到 0，退避回落本地曲线。
// oagentkit/llm 的重试环（每轮注入全新 sink）不受影响；本 API 是同一纪律
// 在「复用 sink」形态下的替身。
func ClearRetryAfter(ctx context.Context) time.Duration {
	if h, ok := ctx.Value(retryAfterKey{}).(*retryAfterHolder); ok {
		h.mu.Lock()
		defer h.mu.Unlock()
		d := h.d
		h.d = 0
		return d
	}
	return 0
}

// SelectRetryDelay 退避取舍（「合理性钳制」）：服务端建议 >0 且
// （≤MaxServerRetryAfter 或 < 本地曲线值）→ 采信建议；否则本地曲线。
func SelectRetryDelay(local, hint time.Duration) time.Duration {
	if hint <= 0 {
		return local
	}
	if hint <= MaxServerRetryAfter || hint < local {
		return hint
	}
	return local
}

// RetryAfterTransport 透明捕获 429 的 Retry-After 头。响应体不做任何改写——
// 上层错误构造不受影响。Base 为 nil 时用 http.DefaultTransport。
type RetryAfterTransport struct {
	Base http.RoundTripper
}

func (t RetryAfterTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err == nil && resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		if h, ok := req.Context().Value(retryAfterKey{}).(*retryAfterHolder); ok {
			if d := parseRetryAfter(resp.Header.Get("Retry-After")); d > 0 {
				h.set(d)
			}
		}
	}
	return resp, err
}

// maxSafeParseSecs 是 delay-seconds 折算成 time.Duration 的可表示上界：
// int64 纳秒上界 9223372036854775807 ÷ 1e9 向下取整（约 292 年），更大的
// 秒数裸乘必然回绕（负值或毫秒级小正值），必须在乘法前拒绝（#213/#215/#343）。
const maxSafeParseSecs int64 = 9223372036

// ParseRetryAfter 解析 Retry-After 头值（RFC 7231 §7.1.1.1/§7.1.1.2），是
// 全矩阵唯一规范实现——concurrency/retry/httpx.ParseRetryAfter 薄委托至此。
// 值先做 OWS 修剪（与 RetryableWithHeaders 的 #26 口径一致：自造 header 等
// 来源可能带前导/尾随空白）。
//
// 语义裁决（收编两份历史实现后钉死的单一口径）：
//
//   - delay-seconds：非负整数，**含 "0"**。合法，返回 (0, true)——RFC 7231
//     的 0 秒即「立即重试」，与「未携带」必须可区分；
//   - HTTP-date：接受 IMF-fixdate（必须）以及废弃的 RFC 850 / asctime
//     （兼容），延迟 = date - now；过去或恰为 now 的时刻归 0 但 ok=true
//     （立即重试，不取负）；
//   - 非法值 / 缺失（空串、纯空白）：返回 (0, false)，调用方走计算退避；
//   - 负数秒数与超长秒数（折算 time.Duration 会溢出，> maxSafeParseSecs）
//     是坏值，返回 (0, false)——不钳 0，避免把「让等几个世纪」误当成立即
//     重试，也避免裸乘回绕后以 ok=true 出货荒谬时长（#343）。
//
// 返回 bool 而非 error 承载 presence：true 表示头携带了可解析建议（0 也是
// 建议）；false 表示没有建议，与 retry.Config.DelayHint 的 ok=false 路径同
// 口径。钳制（MaxServerRetryAfter 上限、本地退避取舍）由 SelectRetryDelay
// 等调用方执行——本原语只负责「头值→时长」的忠实解析，超可信上界但可表示
// 的值原样返回（#363：捕获与取舍分离，「超钳制」与「无建议」保持可区分）。
//
// now 供 date 形态求差，常规调用传 time.Now()。判可重试 → 解析 → 构造建议
// 的完整链路：
//
//	if httpx.RetryableWithHeaders(resp.StatusCode, resp.Header) {
//	    if d, ok := httpjson.ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
//	        cfg.DelayHint = func(error) (time.Duration, bool) { return d, true }
//	    }
//	}
func ParseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	// 形态一：delay-seconds。Atoi 接受符号前缀（"+120" 合法），拒绝小数与
	// 后缀单位。乘法前判负与上界（#213/#215）：溢出必须死在裸乘之前，不能
	// 指望下游钳制。
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 || int64(secs) > maxSafeParseSecs {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	// 形态二：HTTP-date。http.ParseTime 依 IMF-fixdate → RFC 850 → asctime
	// 次序尝试（RFC 7231 §7.1.1.1 要求接收方兼容三种历史形态）。
	if at, err := http.ParseTime(v); err == nil {
		d := at.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

// parseRetryAfter 是 ParseRetryAfter 的历史入口（仅返回时长、丢失 presence），
// 保留签名供既有捕获链路与测试兼容；无法解析/缺失/坏值映射为 0，与旧行为
// 一致（"0" 的时长同为 0，只是 presence 由新入口承载）。
func parseRetryAfter(v string) time.Duration {
	d, _ := ParseRetryAfter(v, time.Now())
	return d
}
