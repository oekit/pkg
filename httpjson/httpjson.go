// Package httpjson stdlib-only 的 HTTP+JSON 调用纪律单源：ctx 感知构造请求 →
// 执行 → 限容读体（读错误不吞）→ 状态码检查（错误体 rune 安全截断，不腰斩
// UTF-8）→ JSON 解码（out 非 nil 时；out==nil 跳过解码，只判状态码），外加
// 可选的指数退避重试与服务端 Retry-After 建议捕获。
//
// 与 oekit/httpx 的分工（同名不同物）：那侧是 Hertz 底座的服务间调用基础
// 设施（服务发现/熔断/指标/追踪，编译期即拉 hertz+prometheus+gobreaker+otel
// 依赖链）；本包纯函数、调用方注入 *http.Client——被嵌入的 SDK 与外部 API
// 调用方（LLM 网关、第三方开放平台）复用，不把微服务全家桶拖进依赖树。
// 收编自旧单仓 agentkit/httpx（v0.10.41 起单源在此；旧单仓已拆为 oagentkit/*，
// 现由 oagentkit/llm 消费本包）。
// 生命周期: Stable——同一 minor 线内只允许 additive 变更（新增导出符号 / 新增方法且给零值默认实现 / 新增错误值）；跨 minor 的破坏性变更须先降级并公告（判定规则与流程见 docs/api-compat.md，逐包理由见 api-lifecycle.yaml）。
package httpjson

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"

	pkgerrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/stringx"
	"github.com/oekit/pkg/timex"
)

// maxBody 响应体采集上限（异常服务端刷屏防内存放大）。
const maxBody = 64 << 20 // 64MB

// Request 一次 HTTP+JSON 调用的描述。
type Request struct {
	// Method HTTP 方法（空 = GET）。
	Method string
	// URL 完整地址（含 query）。
	URL string
	// Body 请求体（nil = 无请求体；JSON 调用方自行 Marshal）。
	Body []byte
	// Header 鉴权/Content-Type 等请求头注入钩子（可 nil）。
	Header func(h http.Header)

	// etagStore/etagKey/etagVary 由 WithETag/WithETagVary 选项注入（条件
	// 请求面，#269/#290），刻意不做成公开字段：条件请求是**行为注入**而非
	// 请求描述的一部分，且同一 Request 字面量可以配不同 key 复用。
	etagStore ETagStore
	etagKey   string
	etagVary  []string
}

// DoJSON 执行请求并把 2xx 响应体解码进 out。非 2xx 返回带状态码与响应体摘要
// （rune 安全截断到 200 字符）的错误；解码失败返回包装后的解析错误。
// 错误不带包前缀返回，调用方以自己的包前缀包装一次。
//
// out 为 nil 时**跳过响应体解码**：2xx 即返回 nil。这是 fire-and-forget 调用方
// 的语义——只关心请求送达与状态码，不关心响应体。此前无条件 json.Unmarshal(raw,
// nil) 恒定拿到 `json: Unmarshal(nil)` 的 InvalidUnmarshalError ⇒ **服务端已
// 返回 2xx 的成功请求被误报为失败**，真失败反而淹没在假失败里（#158）。
// 非 2xx 的判定与 out 无关：照样返回 StatusError（错误体摘要照旧带上）。
//
// out 非 nil 时行为不变：解码失败仍返回「响应解析失败」错误。
//
// opts 是单次请求的可选行为注入（RequestOption；变参零选项时调用面与旧
// 签名逐字节一致）。目前支持 WithETag / WithETagVary（条件请求：If-None-
// Match/304 重放为 200 形响应，#269；vary 头分区键与 no-store 门禁见
// #290/#288）——304 在函数内部消化，调用方拿到的 out/err 与 200 路径完全
// 同形，无需感知条件请求的存在。
func DoJSON(ctx context.Context, client *http.Client, req Request, out any, opts ...RequestOption) error {
	applyOptions(&req, opts)
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	// 条件请求只对 GET/HEAD 注入（写方法的 304 语义不同，见 etag.go 包文档
	// 第 3 条）；其余方法带选项执行时按无条件请求处理。
	conditional := req.etagStore != nil && req.etagKey != "" &&
		(method == http.MethodGet || method == http.MethodHead)

	// vary 头派生键（#290）：在**本次请求实际生效的请求头**上取 vary 头值
	// 并入键——凭据轮换/版本协商按头值自然分区。Header 钩子为此多调一次
	// （独立临时 http.Header，应无副作用）。
	if conditional && len(req.etagVary) > 0 {
		h := make(http.Header)
		if req.Header != nil {
			req.Header(h)
		}
		// #951：vary 头按多条字段行的合并语义取值（RFC 9110 §5.3：同名字段
		// 行以逗号拼接等价于单行列表）——此前 h.Get 只读首条字段行，多行
		// Accept 等列表型头时分区键丢值，不同协商状态共用一个分区。
		vals := make([]string, len(req.etagVary))
		for i, name := range req.etagVary {
			vals[i] = strings.Join(h.Values(name), ", ")
		}
		req.etagKey = CanonicalETagKey(method, req.etagKey, vals...)
	}

	var ifNoneMatch string
	if conditional {
		if etag, _, ok := req.etagStore.Get(req.etagKey); ok && etag != "" {
			ifNoneMatch = etag
		}
	}

	for attempt := 0; ; attempt++ {
		code, raw, etag, noStore, truncated, err := doSend(ctx, client, req, method, ifNoneMatch)
		if err != nil {
			return err
		}
		if code == http.StatusNotModified && ifNoneMatch != "" {
			// #964：304 响应头同样过 Cache-Control: no-store 门禁——服务端在
			// 重验证时改口禁止缓存（RFC 9111 §4.3.4：304 头字段更新存储响应，
			// 更新后条目携带 no-store；§5.2.2.5：不得继续用于满足其它请求）。
			// 丢弃条目并降级为无条件重发一次（至多一轮），不把旧缓存体重放。
			if noStore {
				invalidateETagEntry(req.etagStore, req.etagKey)
				if attempt == 0 {
					ifNoneMatch = "" // 降级：重发不带条件头（至多一轮，不再循环）
					continue
				}
				return &StatusError{Code: code, Body: string(raw)}
			}
			// 304×驱逐竞态纪律（v0.100.2 教训，#31）：**回查存储**而非复用
			// 发请求前的旧值——条目已被并发驱逐（LRU/清理）时降级为无条件
			// 重发，绝不硬失败；条目还在则重放缓存体为 200 形响应。
			// 驱逐判定看 ok 而非体是否为空（#319）：空体条目是合法缓存
			// （204/HEAD 的 2xx 没有体、照常入库）——按 `cached != ""` 判驱逐
			// 会让空体条目永远走降级无条件重发、重发成功又把空体存回去，
			// 条件请求对这类端点永不生效、限流预算每轮翻倍。
			if _, cached, ok := req.etagStore.Get(req.etagKey); ok {
				// RFC 9111 §4.3.4：304 带新 ETag 时同步更新存储 validator
				// （缓存体不变），下一次请求注入新 ETag。
				if etag != "" && etag != ifNoneMatch {
					req.etagStore.Put(req.etagKey, etag, cached)
				}
				return decodeOK([]byte(cached), out)
			}
			if attempt == 0 {
				ifNoneMatch = "" // 降级：重发不带条件头（至多一轮，不再循环）
				continue
			}
			// 防御分支：无条件请求仍被回 304（服务端/代理行为异常）——
			// 按 StatusError 如实上抛，不再重试。
			return &StatusError{Code: code, Body: string(raw)}
		}
		// 2xx 且带 ETag 头：回写存储（ETag 缺席则不写——下次请求无从注入）。
		// Cache-Control: no-store 不写（#288，RFC 9111 §5.2.2.5：任何 cache
		// MUST NOT store）——服务端要求每次新鲜取/禁止持有的端点，缓存条目
		// 的存活期不得超过服务端意图。
		if conditional && etag != "" && !noStore && !truncated && code >= 200 && code < 300 {
			req.etagStore.Put(req.etagKey, etag, string(raw))
		}
		if code < 200 || code >= 300 {
			return &StatusError{Code: code, Body: string(raw)}
		}
		// 有界读体判定（#849）：响应体超过 maxBody 与 DecodeJSON（#832）同口径，
		// 显式返回 ErrBodyTooLarge，不把半截 JSON 交给 decodeOK 报成语法错误。
		if truncated {
			return fmt.Errorf("%w: HTTP %d 响应体超过 %d 字节上限", ErrBodyTooLarge, code, maxBody)
		}
		return decodeOK(raw, out)
	}
}

// applyOptions 依次套用选项（nil 选项跳过——不因某个选项为 nil 中断整批）。
func applyOptions(req *Request, opts []RequestOption) {
	for _, opt := range opts {
		if opt != nil {
			opt(req)
		}
	}
}

// doSend 构造并发送一次请求，返回 (状态码, 响应体, ETag 响应头, 响应是否
// 带 Cache-Control: no-store, 响应体是否超过 maxBody 被截断, 错误)。
// ifNoneMatch 非空时注入 If-None-Match。响应体已读完并排空（连接可复用）。
// 读体取 maxBody+1 字节判定超限（与 DoRaw/ReadBounded 同款有界读法，#849）。
func doSend(ctx context.Context, client *http.Client, req Request, method, ifNoneMatch string) (int, []byte, string, bool, bool, error) {
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, req.URL, body)
	if err != nil {
		return 0, nil, "", false, false, pkgerrors.Wrapf(redactTransportErrorURL(err), "构造请求失败")
	}
	if req.Header != nil {
		req.Header(httpReq.Header)
	}
	if ifNoneMatch != "" {
		httpReq.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, nil, "", false, false, pkgerrors.Wrapf(redactTransportErrorURL(err), "请求失败")
	}
	defer func() { _ = resp.Body.Close() }()
	// #946：Cache-Control 可能拆成多条同名字段行（RFC 9110 §5.3 可合并
	// 语义，网关/转译层常见产物）——Header.Get 只读首条，第二条行里的
	// no-store 会被无视、fail-closed 门禁重新 fail-open。这里把多行按合并
	// 语义拼接后交给指令解析。
	noStore := cacheControlNoStore(strings.Join(resp.Header.Values("Cache-Control"), ", "))
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	// 排空剩余响应体，连接才能被复用（见 drainBody）。
	drainBody(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, "", noStore, false, pkgerrors.Wrapf(err, "读取响应失败")
	}
	truncated := len(raw) > maxBody
	if truncated {
		raw = raw[:maxBody]
	}
	return resp.StatusCode, raw, resp.Header.Get("ETag"), noStore, truncated, nil
}

// redactTransportErrorURL 把传输层失败错误链里的 *url.Error 的 URL 裁到
// scheme://host/path（query 非空时追加占位 "?***"，#953）。
//
// 标准库 *url.Error.Error() 打印 Op "URL": Err——URL 含完整 query；net/http
// 只把 userinfo 里的密码掩码，query 原样。token-in-query 形态的凭据
// （access_token / private_token / 签名参数）随每次传输层失败（连接被拒、
// 超时、TLS 握手失败）落进日志。统一在错误出口前归一：不依赖词表、fail-
// closed（签名类参数一并覆盖）；就地改写 ue.URL，Err 与错误链原样保留，
// errors.As(err, *url.Error) 仍可穿透。非 *url.Error 原样返回。
func redactTransportErrorURL(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) || ue == nil {
		return err
	}
	ue.URL = redactErrorURL(ue.URL)
	return err
}

// redactErrorURL 把原始 URL 串裁成 scheme://host/path[?***]。畸形 URL
// （url.Parse 自身失败）兜底按第一个 '?' 硬切，同样不回显 query。
func redactErrorURL(raw string) string {
	u, parseErr := url.Parse(raw)
	if parseErr != nil {
		if i := strings.IndexByte(raw, '?'); i >= 0 {
			return raw[:i] + "?***"
		}
		return raw
	}
	hasQuery := u.RawQuery != "" || u.ForceQuery
	u.RawQuery, u.ForceQuery, u.Fragment = "", false, ""
	out := u.String()
	if hasQuery {
		out += "?***"
	}
	return out
}

// invalidateETagEntry 清除 key 对应的缓存条目（#964）。store 实现
// ETagInvalidator 时走 Delete；否则以 Put(key, "", "") 承载失效语义——
// 空 ETag 不会再触发 If-None-Match 注入，等效于条目失效。
func invalidateETagEntry(store ETagStore, key string) {
	if inv, ok := store.(ETagInvalidator); ok {
		inv.Delete(key)
		return
	}
	store.Put(key, "", "")
}

// cacheControlNoStore 判定 Cache-Control 头是否含 no-store 指令（#288）。
// 头是多指令逗号分隔列表（"no-store, max-age=0"），按 RFC 9111 §5.2 的
// cache-directive = token [ "=" ( token / quoted-string ) ] 取**指令名**比对
// （指令名大小写不敏感）。带值形态（no-store="x" / no-store=1）虽属畸形
// （§5.2.2.5 的 no-store 不带值），但对「禁止存储」这条安全相关指令，畸形
// 落到可缓存一侧是 fail-open——一律按 no-store 处理（#923）。
func cacheControlNoStore(cc string) bool {
	for _, dir := range strings.Split(cc, ",") {
		name, _, _ := strings.Cut(dir, "=")
		if strings.EqualFold(strings.TrimSpace(name), "no-store") {
			return true
		}
	}
	return false
}

// decodeOK 2xx 响应体解码进 out：out==nil 跳过（fire-and-forget，#158）、
// 空 body 跳过（204 语义上没有 body，#189）。304 重放路径与 200 路径共用
// 同一条解码线——重放语义「与 200 完全同形」由此保证（#269）。
func decodeOK(raw []byte, out any) error {
	if out == nil {
		return nil
	}
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return pkgerrors.Wrapf(err, "响应解析失败")
	}
	return nil
}

// DoRaw 执行请求并返回**原始**状态码与响应体：不判 2xx、不解 JSON。
//
// 适用面（DoJSON 不适用的那些）：
//   - 调用方要**按状态码映射自己的语义**（如 404/409 → 各自的哨兵错误）；
//   - 调用方要把**原文**报文带进错误文案（DoJSON 的错误体是 rune 安全截断到
//     200 字符的**摘要**，不是原文）。
//
// limit 是读体上限（字节）：<=0 时用包级 maxBody。调用方应按自己的报文体量
// 给一个够用又防内存放大的值（如 8KB）。**超过 limit 的部分会被截断**，
// 且截断**在 RawResponse.Truncated 里如实标记**——调用方据此判断拿到的是
// 完整报文还是半截（截断对调用方不可见是最容易埋雷的形态：拿半截 JSON 去
// 解析会得到难以定位的解析错误，拿半截报文进错误文案会丢服务端说明）。
//
// 传输层错误（连不上/超时）返回 err，status/body 无意义；HTTP 层错误（任何状态码）
// 一律返回 nil err，由调用方按状态码自行判定。
//
// 响应头一并透出（RawResponse.Header，#697）：凡是「非 2xx 不报错、但要按
// 响应头决策」的调用方（429/503 退避、限流元数据、请求 ID 排障）都只需这一个
// 出口，不必为了读一个头就退回手写 net/http 请求层。
func DoRaw(ctx context.Context, client *http.Client, req Request, limit int64) (RawResponse, error) {
	if limit <= 0 {
		limit = maxBody
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, req.URL, body)
	if err != nil {
		return RawResponse{}, pkgerrors.Wrapf(redactTransportErrorURL(err), "构造请求失败")
	}
	if req.Header != nil {
		req.Header(httpReq.Header)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return RawResponse{}, pkgerrors.Wrapf(redactTransportErrorURL(err), "请求失败")
	}
	defer func() { _ = resp.Body.Close() }()

	// 响应头在 body 关闭后仍有效，但 Clone() 防调用方持有后与池化响应对象
	// 产生歧义（#697）⇒ 读体之前先取一份快照。
	hdr := resp.Header.Clone()

	// 读 limit+1 字节：多读的那一个字节用来判断报文是否被截断。
	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit = limit + 1
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, readLimit))
	if err != nil {
		drainBody(resp.Body)
		return RawResponse{StatusCode: resp.StatusCode, Header: hdr}, pkgerrors.Wrapf(err, "读取响应失败")
	}
	truncated := int64(len(raw)) > limit
	if truncated {
		raw = raw[:int(limit)] // len(raw) > limit ⇒ limit 必然落在 int 范围内
	}
	// 排空剩余响应体，连接才能被复用（见 drainBody）。
	drainBody(resp.Body)
	return RawResponse{StatusCode: resp.StatusCode, Header: hdr, Body: raw, Truncated: truncated}, nil
}

// ErrBodyTooLarge DecodeJSON 读到的响应体超过 limit 上限（显式报错，
// 不静默截断后拿半截 JSON 去解码，#832）。
var ErrBodyTooLarge = errors.New("httpjson: 响应体超过上限")

// ReadBounded 对**已经收到的** *http.Response 做有界读体（#832）。
//
// DoRaw/DoJSON 只接受 [Request] 由本包发送请求；调用方若自己构造并发送了
// 请求（如统一 lifecycle 客户端返回 *http.Response），拿不到 *http.Response
// 形态的有界读体出口，只能各写一份 json.NewDecoder(resp.Body).Decode(...)
// ——无上限、无排空、半截 JSON 当完整报文。本函数是那个出口的补全：
//
//   - limit 是读体上限（字节）：<=0 时用包级 maxBody；
//   - 超过 limit 的部分被截断，并在 [RawResponse.Truncated] 如实标记；
//   - 剩余响应体按 [drainBody] 排空（上限 drainLimit），让连接可被复用；
//   - **不判状态码、不解 JSON、不关闭 resp.Body**（由调用方负责 Close）。
//
// 传输层读错误返回 err（此时 RawResponse 只带 StatusCode/Header）。
func ReadBounded(resp *http.Response, limit int64) (RawResponse, error) {
	if resp == nil {
		return RawResponse{}, pkgerrors.New("ReadBounded 缺 *http.Response")
	}
	if limit <= 0 {
		limit = maxBody
	}
	var hdr http.Header
	if resp.Header != nil {
		hdr = resp.Header.Clone()
	}
	if resp.Body == nil {
		return RawResponse{StatusCode: resp.StatusCode, Header: hdr}, pkgerrors.New("ReadBounded 收到 Body 为 nil 的响应")
	}
	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit = limit + 1
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, readLimit))
	if err != nil {
		drainBody(resp.Body)
		return RawResponse{StatusCode: resp.StatusCode, Header: hdr}, pkgerrors.Wrapf(err, "读取响应失败")
	}
	truncated := int64(len(raw)) > limit
	if truncated {
		raw = raw[:int(limit)]
	}
	drainBody(resp.Body)
	return RawResponse{StatusCode: resp.StatusCode, Header: hdr, Body: raw, Truncated: truncated}, nil
}

// DecodeJSON 对已经收到的 *http.Response 做有界读体并解码进 out（#832）。
//
// 语义：
//   - 读体走 [ReadBounded]（limit <=0 用 maxBody，排空剩余响应体复用连接）；
//   - 超限（Truncated）返回包装 [ErrBodyTooLarge] 的错误，**不**拿半截
//     JSON 解码；
//   - 解码走 [decodeOK]：out == nil 或空 body 时跳过解码（与 [DoJSON]
//     的 #158/#189 语义一致）；
//   - **不判状态码**（非 2xx 要报错还是解错误体由调用方按自己的语义决定），
//     **不关闭 resp.Body**（由调用方负责 Close）。
func DecodeJSON(resp *http.Response, out any, limit int64) error {
	raw, err := ReadBounded(resp, limit)
	if err != nil {
		return err
	}
	if raw.Truncated {
		eff := limit
		if eff <= 0 {
			eff = maxBody
		}
		return fmt.Errorf("%w: HTTP %d 响应体超过 %d 字节上限", ErrBodyTooLarge, raw.StatusCode, eff)
	}
	return decodeOK(raw.Body, out)
}

// RawResponse 是 DoRaw 的原始响应结果。
type RawResponse struct {
	// StatusCode 是 HTTP 状态码（不判 2xx，由调用方按自己的语义映射）。
	StatusCode int
	// Header 是响应头快照（resp.Header.Clone()）。
	//
	// 传输层错误（连不上/超时）时为 nil——那种情形压根没有收到响应，
	// 没有响应头可言。收到过响应时非 nil。
	//
	// 用途：把「非 2xx 不报错、但要按响应头决策」的出口交给调用方——
	// 如 429/503 的 Retry-After 退避建议、限流元数据
	// （X-RateLimit-Remaining/Reset）、链路请求 ID、第三方 API 的
	// X-Request-Id 排障。
	//
	// ⚠ **可能含敏感信息**（认证回显、内部 trace id 等）⇒ 调用方自行决定
	// 落日志的范围，别整包塞进日志。
	Header http.Header
	// Body 是响应体原始字节（最多 limit 字节）。
	Body []byte
	// Truncated 报告 Body 是否因超过 limit 而被截断。
	//
	// 截断本身是刻意的（limit 防内存放大），但**必须可观测**——否则调用方
	// 会把「半截报文」当成完整报文用。
	Truncated bool
}

// drainLimit 是「读完后额外排空」的字节上限。
//
// Go 的 transport 只有在响应体被读完时才把连接放回空闲池；只读到 limit 就
// Close ⇒ 连接被丢弃 ⇒ 下次调用要重建 TCP（+ TLS 握手）。排空量有上限是
// 为了防「对端用超大响应体拖住本次调用」：排不干净就放弃复用、让连接被
// 关闭即可——不为了复用把时间与内存赌上去。
const drainLimit = 64 << 10

// drainBody 排空响应体剩余部分，让连接能被 transport 复用。
func drainBody(r io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r, drainLimit))
}

// StatusError 非 2xx 响应错误：供重试判定等按状态码分类（errors.As 提取）。
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Code, stringx.TruncEllipsis(e.Body, 200))
}

// RetryConfig 一次重试策略（零值 = 仅执行一次，不重试）。
type RetryConfig struct {
	// MaxAttempts 总尝试次数（含首次；<1 视为 1）。
	MaxAttempts int
	// BaseDelay 首次重试延迟（<=0 取 200ms），按尝试轮次指数退避。
	BaseDelay time.Duration
	// MaxDelay 单次重试延迟上限（<=0 取 2s）。
	MaxDelay time.Duration
	// Jitter 随机抖动幅度（防惊群；<0 取 0）。
	Jitter time.Duration
	// Retryable 自定义可重试判定（nil = 默认：网络超时或 HTTP 5xx/429 可重试；
	// 4xx 参数错、响应解析失败不重试）。
	Retryable func(err error) bool
}

// DoJSONWithRetry 带重试的 HTTP+JSON 调用。
//
// reqFn 每次尝试重新构造 Request（请求体流不可重读，且调用方可能希望每轮
// 刷新签名头）；reqFn 自身报错视为调用方参数问题，立即返回不重试。
// 重试间指数退避 + Jitter 抖动；ctx 取消/超时立即返回 ctx.Err()。
// 配合 WithRetryAfterSink + RetryAfterTransport 可让 429 的服务端建议
// 参与退避取舍——仅当**本次失败**确为限流（StatusError.Code==429）才采信
// （#302 门控）：sink 不随尝试清除，一次 429 的建议不得套到后续 5xx/网络
// 超时的重试上。
//
// out 的语义与 DoJSON 一致：out==nil 时跳过响应体解码，2xx 即成功返回
// （fire-and-forget）；非 2xx 仍按可重试判定退避并最终返回 StatusError（#158）。
// out 为非 nil 指针时每次尝试解码到独立临时值，成功后再一次性整体写回 out——
// 成功结果只反映产生 nil 的那次响应，失败轮半解码字段不泄漏（#850）。
//
// opts 逐轮透传给 DoJSON（每次尝试都套用）——轮询消费方把 WithETag 与
// 重试组合：条件命中的 304 重放对重试层透明，限流预算敏感的场景两件套
// 各管各的（#269）。
func DoJSONWithRetry(ctx context.Context, client *http.Client, reqFn func() (Request, error), cfg RetryConfig, out any, opts ...RequestOption) error {
	attempts := cfg.MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	base, maxDelay, jitter := cfg.BaseDelay, cfg.MaxDelay, cfg.Jitter
	if base <= 0 {
		base = 200 * time.Millisecond
	}
	if maxDelay <= 0 {
		maxDelay = 2 * time.Second
	}
	if jitter < 0 {
		jitter = 0
	}

	// out 隔离（#850）：json.Unmarshal 在报错前可能已写入部分字段，多轮尝试
	// 复用同一个 out 会让失败轮的半解码字段泄漏进后续成功结果。out 为可写的
	// 非 nil 指针时，每次尝试解码到独立临时值，成功后再一次性整体写回 out——
	// 成功结果只反映产生 nil 的那次响应（out 原有内容被该次响应整体替换）。
	freshOut := out != nil && reflect.TypeOf(out).Kind() == reflect.Pointer && !reflect.ValueOf(out).IsNil()

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		req, err := reqFn()
		if err != nil {
			return err
		}
		// 每次物理调用前清除上一次尝试捕获的 Retry-After（#496 纪律）：
		// sink 跨尝试复用，若本轮 429 不带响应头/传输层未覆盖，RetryAfterFrom
		// 会读到上一轮旧值并被当作本轮限流证据——陈旧窗口会把本地指数退避
		// 顶到秒级。清除后本轮带头的 429 由 RetryAfterTransport 重新写入，不带
		// 则读到 0，退避回落本地曲线。
		ClearRetryAfter(ctx)
		target := out
		var tmp reflect.Value
		if freshOut {
			tmp = reflect.New(reflect.TypeOf(out).Elem())
			target = tmp.Interface()
		}
		err = DoJSON(ctx, client, req, target, opts...)
		if err == nil {
			if freshOut {
				reflect.ValueOf(out).Elem().Set(tmp.Elem())
			}
			return nil
		}
		lastErr = err
		if attempt == attempts || !retryable(err, cfg.Retryable) {
			break
		}
		delay := exponentialDelay(base, attempt, maxDelay)
		// Retry-After 采信门控（#302）：仅当**本次失败**确为限流（429）才采信
		// sink 里的服务端建议——sink 不随尝试清除，陈旧建议若套到后续 5xx/网络
		// 超时的重试上，会把本地指数曲线顶到分钟级（RetryAfterFrom 文档自述
		// 纪律：「陈旧建议不得套用到非限流错误上」；本重试环即该纪律的参考实现，
		// 不得自违）。
		var se *StatusError
		if errors.As(lastErr, &se) && se.Code == http.StatusTooManyRequests {
			if hint := RetryAfterFrom(ctx); hint > 0 {
				delay = SelectRetryDelay(delay, hint)
			}
		}
		if jitter > 0 {
			delay = addJitter(delay, int64(jitter))
		}
		// 可中断等待单源（#530/#550 收割）：此处原为手写
		// select{ctx.Done, time.After}——与 SleepContext 逐字同构，且
		// time.After 在重试高频路径上留 timer 垃圾，NewTimer+Stop 更规整。
		if err := timex.SleepContext(ctx, delay); err != nil {
			return err
		}
	}
	return lastErr
}

// exponentialDelay 算指数退避 base*2^(attempt-1)，**先封顶再放大**，饱和而非回绕。
//
// 移位写法（base << (attempt-1)）在 attempt 较大时 int64 溢出成负数——
// 负数不满足「> maxDelay」，于是绕过 MaxDelay 封顶，time.After(负数) 立刻
// 返回，该轮退避彻底消失（#45）。改用乘法 + 饱和封顶后，MaxDelay 才是
// 真正的上界。
//
// 与 concurrency/retry 的指数退避同口径（同一家族两处退避行为一致）。
func exponentialDelay(base time.Duration, attempt int, maxDelay time.Duration) time.Duration {
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= maxDelay {
			break
		}
		if delay >= time.Duration(1<<62) { // 饱和而非回绕为负（>= 与 retry #283 同判据：1<<62 恰值时 *2 回绕成负）
			delay = time.Duration(1<<63 - 1)
			break
		}
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

// addJitter 给 delay 加一段 [0, n) 的随机抖动，**饱和**而非回绕成负数。
//
// 「delay + 抖动」本身也会溢出：delay 接近 MaxInt64 时相加得到负 duration
// → time.After(负数) 立刻返回 → 退避形同虚设（与 #45 的溢出路径同源）。
//
// 实现单源委托 timex.AddJitter（2026-11-30 深挖审计收编，pkg#628：与
// concurrency/retry 的逐字双生 + httpx 手写内联三份归一）。
func addJitter(delay time.Duration, n int64) time.Duration {
	return timex.AddJitter(delay, n)
}

// retryable 判定一次错误是否值得重试：自定义判定优先；缺省网络超时/5xx/429
// 可重试（网络非超时错误按不可重试保守处理，避免对断言式失败空转）。
func retryable(err error, custom func(error) bool) bool {
	if custom != nil {
		return custom(err)
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code >= 500 || se.Code == http.StatusTooManyRequests
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
