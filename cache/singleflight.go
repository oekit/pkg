package cache

import (
	"sync"

	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/oekit/pkg/contextx"
	"github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/internal/singleflight"
)

// sharedLoadTimeout 是 GetOrLoad 合并回源（leader 执行、全体 waiter 共享）
// 与 Refresh 合并刷新（2026-12-02 第七轮审计·数据族 条目 4e——Refresh 闭包
// 同套本纪律）的执行上界（#566）。
//
// 共享回源/刷新跑在 context.WithoutCancel 上：leader 断开/超时不再把取消
// 传染给同批 waiter，也不至于让一次回源因最早到达的请求退出而失败。但
// WithoutCancel 也剥掉了 deadline——没有上界时，一个 hung source 会永久
// 占住 flight 键，所有后续同 key 调用（包括预算更长的健康请求）一起挂死。
//
// 取值理由（仓规「跨区间取值须在包文档声明理由」）：共享加载是读热路径，
// 30s 位于探测类（≤10s）与治理类（≤60s）之间——给慢依赖留出余量，又不让
// 故障源占键一个完整治理周期。超时是 context deadline：**行为良好、随
// ctx.Done() 退出的 Source** 才受这 30s 上界保护（它返回 ⇒ flight 闭包返回
// ⇒ flight 键随闭包释放）。
//
// ⚠️ 无视 ctx 的 Source 不受该上界保护（#702）：deadline 只取消 loadCtx，
// **夺不回 flight 键**——键的摘除在 Flight.Do 的 defer 里，只在闭包函数自然
// 返回后执行。这类 Source 会一直占住 flight 键直至其自然返回；期间同键的
// 新调用方命中仍在册的调用、成为 waiter 阻塞等待（自带 ctx 的调用方在
// Source 自然返回前一直阻塞；带 deadline 的调用方在自己的 ctx 取消时才返回）。
const sharedLoadTimeout = 30 * time.Second

// noMissLoader 是包内能力接口：回源加载且**不计入读计数**（pkg#90、#250）。
//
// 存在的理由：装饰器的前置检查（Peek）已经把这次逻辑读计入内层计数
// （未命中计一次 miss），内层加载路径再计任何一侧都会把一次读计成两次：
//   - pkg#90：加载路径再计一次 miss ⇒ 未命中双计（实测 90% 的真实命中率
//     被报成 81.8%）；
//   - #250：前置检查与内层自检之间该 key 被并发写入时，加载路径的自检
//     分支命中并补计一次 hit ⇒ 同一次读 miss+hit 双计，命中率被系统性
//     抬高。
//
// 口径：未命中与命中计数都由前置检查负责，加载路径一律不重复计。内层
// 不实现该能力时，装饰器退回内层原有口径（能力缺失是内层的事实），
// 计数偏差按内层语义解释。
//
// 不进公共 API：这是「内层实现方与本包装饰器」之间的包内约定，
// 外部后端无从实现（也无需实现——只有本包的 LocalCache 暴露计数面）。
type noMissLoader[T any] interface {
	// getOrLoadNoMiss 按 spec 回源加载，不计入读计数（命中与未命中都不计）。
	getOrLoadNoMiss(ctx context.Context, key string, spec loadSpec[T]) (*T, error)
}

// SingleFlightCache 是带 singleflight 保护的缓存装饰器。
// 同一个 key 的并发请求只会有一个实际调用 Source，其他请求等待共享结果。
// 防止缓存击穿（热点 key 过期时的雷群效应）。
//
// 可以包装任何 CacheAside[T] 实现（Redis、本地缓存等）。
type SingleFlightCache[T any] struct {
	inner     CacheAside[T]
	flight    *singleflight.Flight[*T]
	closeOnce sync.Once // Close 防重入（仓规「Close + sync.Once」守卫落在组件自身方法体）
	closeErr  error     // 首次 Close 的错误（重复 Close 原样返回，不吞首次错误）
}

// NewSingleFlightCache 创建带 singleflight 保护的缓存装饰器。
// inner 可以是 RedisCache、LocalCache 或任何实现 CacheAside[T] 的缓存。
func NewSingleFlightCache[T any](inner CacheAside[T]) *SingleFlightCache[T] {
	return &SingleFlightCache[T]{
		inner:  inner,
		flight: singleflight.New[*T](),
	}
}

// Get 获取缓存（纯查询，不触发 Source）。
func (sf *SingleFlightCache[T]) Get(ctx context.Context, key string) (*T, error) {
	return sf.inner.Get(ctx, key)
}

// Peek 非删除式读取（pkg#72）：读到过期条目时**不删除**它，只是不命中。
//
// 装饰器必须透明：内层支持 cache.PeekGetter 时原样委托；否则退化为 Get
// 语义（内层可能惰性删除过期条目——回收口径由内层决定）。内层不支持时
// 仍返回本方法，是为了让「装饰器不丢能力」这条约束成立：外层再包一层
// 装饰器时，前置检查仍能走非删除式读路径，不会再次废掉 stale-if-error
// 兜底（内层的 Peek 缺失时，兜底本就无从谈起——退化是能力缺失，不是
// 装饰器引入的偏差）。
//
// 命中语义与内层的 Peek 一致：hit=false 表示未命中（不存在/已过期/null
// marker）；hit=true 时返回值可能为 nil（命中但值为 nil）。
func (sf *SingleFlightCache[T]) Peek(ctx context.Context, key string) (*T, bool, error) {
	return sf.peek(ctx, key)
}

// GetEx 获取缓存并区分「未命中」与「命中但值为 nil」（HitGetter 能力转发，
// #566）。装饰器不得让消费方因多包一层而丢失命中语义：内层实现 HitGetter
// 时原样委托；否则退回本包的非删除式读取（PeekGetter 优先，其次 Get）——
// 命中判定仍由内层能力决定。
//
// 内层既无 HitGetter 也无 PeekGetter 时退化为「值非 nil 才算命中」，无法
// 区分 nil 真值（与 Peek 的退化口径一致：能力缺失是内层的事实，不是装饰器
// 引入的偏差）；需要严格 nil 真值语义时不要包装这类后端。
func (sf *SingleFlightCache[T]) GetEx(ctx context.Context, key string) (*T, bool, error) {
	if hg, ok := sf.inner.(HitGetter[T]); ok {
		return hg.GetEx(ctx, key)
	}
	return sf.peek(ctx, key)
}

// Set 设置缓存。
func (sf *SingleFlightCache[T]) Set(ctx context.Context, key string, value *T) error {
	return sf.inner.Set(ctx, key, value)
}

// SetWithTTL 设置缓存（自定义 TTL）。
func (sf *SingleFlightCache[T]) SetWithTTL(ctx context.Context, key string, value *T, ttl time.Duration) error {
	return sf.inner.SetWithTTL(ctx, key, value, ttl)
}

// ErrNXUnsupported SetNX 转发时内层不具备 NXSetter 能力（fail-loud，不静默假成功）。
var ErrNXUnsupported = errors.New("cache: inner does not support NX semantics (cache.NXSetter)")

// SetNX 不存在才写入（NX 语义，转发不打折，契约全文见 NXSetter）。
//
// 装饰器必须透明：「不存在」判定与写入的原子性完全由内层的单次锁区间保证
// ——本方法只做能力转发，绝不退化为 Get+Set 两步（并发下会双双判「不存在」
// 而互相覆盖，NX 语义当场作废）。内层不具备 NXSetter 时返回可 errors.Is
// 判定的 ErrNXUnsupported（能力缺失要看得见，不能假装成功）。
func (sf *SingleFlightCache[T]) SetNX(ctx context.Context, key string, value *T, ttl time.Duration) (bool, error) {
	if nx, ok := sf.inner.(NXSetter[T]); ok {
		return nx.SetNX(ctx, key, value, ttl)
	}
	return false, errors.Wrap(ErrNXUnsupported, "SingleFlightCache.SetNX", "inner", fmt.Sprintf("%T", sf.inner))
}

// ErrInvalidationGuardUnsupported SingleFlightCache 转发 InvalidationGuard 时
// 内层不具备该能力（fail-loud，不静默假装放行/成功，口径同 ErrNXUnsupported）。
var ErrInvalidationGuardUnsupported = errors.New("cache: inner does not support invalidation guard semantics (cache.InvalidationGuard)")

// GenerationSnapshot 转发内层的世代快照（InvalidationGuard 能力转发）。
//
// 装饰器不得丢能力：组合层（如 data/twolevel 的 L1 回填）对包装后的缓存
// 做类型断言探测时，必须与直连内层同语义——内层实现 InvalidationGuard[T]
// 时原样委托；否则返回可 errors.Is 判定的 ErrInvalidationGuardUnsupported
// （能力缺失要看得见，不假装支持后给出「永不放行/永远放行」的假语义）。
func (sf *SingleFlightCache[T]) GenerationSnapshot(ctx context.Context, key string) (Generation, error) {
	if g, ok := sf.inner.(InvalidationGuard[T]); ok {
		return g.GenerationSnapshot(ctx, key)
	}
	return 0, errors.Wrap(ErrInvalidationGuardUnsupported, "SingleFlightCache.GenerationSnapshot", "inner", fmt.Sprintf("%T", sf.inner))
}

// SetIfUnchanged 转发内层的条件写入（InvalidationGuard 能力转发）。
//
// 与 GenerationSnapshot 同口径：内层不具备能力时返回可 errors.Is 判定的
// ErrInvalidationGuardUnsupported，绝不退化为无条件 Set（那会把失效守卫
// 静默变成无守卫写入）。
func (sf *SingleFlightCache[T]) SetIfUnchanged(ctx context.Context, key string, value *T, gen Generation) (bool, error) {
	if g, ok := sf.inner.(InvalidationGuard[T]); ok {
		return g.SetIfUnchanged(ctx, key, value, gen)
	}
	return false, errors.Wrap(ErrInvalidationGuardUnsupported, "SingleFlightCache.SetIfUnchanged", "inner", fmt.Sprintf("%T", sf.inner))
}

// Del 删除缓存。
func (sf *SingleFlightCache[T]) Del(ctx context.Context, key string) error {
	return sf.inner.Del(ctx, key)
}

// DelBatch 批量删除缓存。
func (sf *SingleFlightCache[T]) DelBatch(ctx context.Context, keys ...string) error {
	return sf.inner.DelBatch(ctx, keys...)
}

// Exists 检查缓存是否存在。
func (sf *SingleFlightCache[T]) Exists(ctx context.Context, key string) (bool, error) {
	return sf.inner.Exists(ctx, key)
}

// sfPath 区分三条加载路径的 SourceInjector 转发形态（pkg#353 重构）：
// 三条路径对内层的委托口径各不相同（构造期形态不走注入面），必须如实分派。
type sfPath int

const (
	sfDefault       sfPath = iota // GetOrLoad：构造期 Source + 默认 TTL
	sfWithSource                  // GetOrLoadWithSource：按调用注入 source
	sfWithSourceTTL               // GetOrLoadWithSourceTTL：按调用注入 source + ttl
)

// loadOnce 一次「直接回源」执行体（与原 flight 闭包的内层分发口径逐分支一致）：
// 内层支持「加载不计读数」时走 noMiss 口径（pkg#90——前置检查已计过同一次读），
// 其次按路径形态转发 SourceInjector（pkg#77），内层两样都不支持时退回内层
// GetOrLoad。GetOrLoad 经 flight 包它；按调用注入的路径不经 flight 直呼
// （pkg#353——source/函数不可比较，合并会让等待者拿走先到者的回源结果，
// 自身注入的 source/TTL 被静默丢弃）。
func (sf *SingleFlightCache[T]) loadOnce(ctx context.Context, key string, path sfPath, source SourceFunc[T], sourceTTL SourceFuncWithTTL[T], ttl time.Duration) (*T, error) {
	if nl, ok := sf.inner.(noMissLoader[T]); ok {
		var spec loadSpec[T]
		switch path {
		case sfWithSource:
			spec.source = source
		case sfWithSourceTTL:
			spec.sourceTTL = sourceTTL
			spec.ttl = ttl
		}
		return nl.getOrLoadNoMiss(ctx, key, spec)
	}
	switch path {
	case sfWithSource:
		if si, ok := sf.inner.(SourceInjector[T]); ok {
			return si.GetOrLoadWithSource(ctx, key, source)
		}
	case sfWithSourceTTL:
		if si, ok := sf.inner.(SourceInjector[T]); ok {
			return si.GetOrLoadWithSourceTTL(ctx, key, sourceTTL, ttl)
		}
	}
	return sf.inner.GetOrLoad(ctx, key)
}

// GetOrLoad 获取缓存，带 singleflight 保护。
// 同一个 key 的并发请求只会有一个实际调用 Source。
//
// 流程：
//  1. 查缓存，命中则直接返回
//  2. 未命中时通过 singleflight 去重，只有一个 goroutine 调用 Source
//  3. Source 返回后回填缓存
//  4. 其他 goroutine 共享同一份结果
//
// ⚠️ 前置检查走**非删除式**读路径（Peek，pkg#72）：走 Get 会命中 LocalCache
// 的惰性删除路径，把 stale-if-error 兜底需要的过期真值删掉 ⇒ 包装 LocalCache
// 后 StaleIfError 形同虚设（回源失败直接抛错，不再兜底历史真值）。
//
// 命中即早退（#203）：hit=true 时**无条件**返回（值可能为 nil——显式存入的
// nil 真值条目，见包级契约「(nil, nil) 三种情形」）。此前的条件是
// hit && value != nil，nil 值命中会落入 flight.Do → 加载路径，而加载路径的
// 命中分支会**再计一次 hit** ⇒ 一次读被计成两次命中，命中率被系统性抬高
// （违背 pkg#90「一次读恰好计入命中或未命中之一」）。
//
// 合并语义（pkg#353）：本方法全体调用方语义同一（构造期 Source + 默认 TTL），
// 按 key 合并安全。
//
// 共享回源的生命周期（#566）：flight 闭包在 context.WithoutCancel(ctx) 上
// 执行并套 [sharedLoadTimeout] 上界——leader 断开/超时不再把取消传染给同批
// waiter（同 Checker 的共享刷新纪律，pkg#352）。⚠️ 该上界只对**随 ctx 取消
// 返回的 source** 生效：无视 ctx 的 source 会占住 flight 键直至其自然返回，
// 期间同 key 的新调用方成为 waiter 阻塞等待（#702）。首轮结果仍由全体调用方
// 共享（含 leader 自己：它拿到的是共享回源的结果，不是自己 ctx 的取消）。
//
// 入口取消语义（#915，对齐 Checker.Check「已取消的调用方在入口直接返回」）：
// 调用方 ctx 在进入时已取消/已超时 ⇒ 直接返回 ctx.Err()——不查缓存、不进
// flight、不拉起新的回源。否则已取消的调用方会成为 flight leader，共享闭包
// 又跑在 WithoutCancel 上 ⇒ Source 被真实调用并返回成功值（客户端断开/超时
// 后的请求仍打满一次回源）。运行中才取消的 leader 不受影响（共享回源已
// 启动，仍按 #566 拿共享结果）。
func (sf *SingleFlightCache[T]) GetOrLoad(ctx context.Context, key string) (*T, error) {
	// 0. 入口取消检查（#915）：nil ctx 先归一到 Background（nil 接口取 Err 即 panic）。
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 1. 先查缓存（命中即返——含值为 nil 的真值命中，#203）
	value, hit, err := sf.peek(ctx, key)
	if err != nil {
		return nil, err
	}
	if hit {
		return value, nil
	}

	// 2. singleflight 去重，调用 inner 的 GetOrLoad
	//    （pkg#90：内层支持「加载不计未命中」时走该路径——前置检查已计过同一次
	//    未命中，加载路径再计一次会把一次未命中计成两次，命中率指标失真）
	val, err := sf.flight.Do(ctx, loadFlightKeyPrefix+key, func(ctx context.Context) (*T, error) {
		// #566：共享回源与 leader 生命周期解耦（取值保留、取消/超时剥离），
		// 再套有界超时——等待者不被先到者的断开连坐，故障源也不永久占键。
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedLoadTimeout)
		defer cancel()
		return sf.loadOnce(loadCtx, key, sfDefault, nil, nil, 0)
	})
	if err != nil {
		return nil, err
	}
	return val, nil
}

// peek 是前置检查的读路径：内层支持非删除式读（PeekGetter）时用它——读到
// 过期条目时不删除它（stale-if-error 兜底需要那份值留在表内，pkg#72）；
// 内层不支持时退回 Get（历史行为：由内层自行决定过期条目的回收口径）。
//
// 命中口径：内层支持 PeekGetter 时 hit 由内层给出（值为 nil 的真值命中同样
// hit=true，调用方命中即早退——#203）；退回 Get 的路径上拿到非 nil 值才算
// 命中（null marker 与「命中但值为 nil」都按未命中走，由 inner.GetOrLoad
// 给出最终结果——该路径无法区分 nil 真值，不做早退，代价是该口径下 nil
// 值命中可能被内层按其自身语义计一次命中）。
func (sf *SingleFlightCache[T]) peek(ctx context.Context, key string) (*T, bool, error) {
	return GetExOrGet(ctx, sf.inner, key)
}

// GetOrLoadWithSource 按调用注入的 source 回源（pkg#77）。
//
// 与 GetOrLoad 的差别：回源函数由**调用方在调用点**给出，而不是构造期固定
// ——面向「回源依赖 key / 依赖调用上下文」的形态（token / 凭据 / 租户级缓存）。
//
// ⚠️ 合并语义（pkg#353）：**本路径不进 singleflight**。source 函数不可比较，
// 按 key 合并会让等待者共享先到者的回源结果——自身注入的 source 被静默丢弃
// （同 key 不同调用方注入不同回源时，可能拿到别的调用方凭据取回的值）。
// 并发未命中会各自回源（雷群防护只在构造期 Source 的 GetOrLoad 与 Refresh 上）；
// 需要对同 key 去重时用构造期 Source 的 GetOrLoad。
//
// 内层不支持按调用注入（未实现 cache.SourceInjector）时退回内层的构造期
// Source——能力缺失是内层的事实，不是装饰器引入的偏差。
func (sf *SingleFlightCache[T]) GetOrLoadWithSource(ctx context.Context, key string, source SourceFunc[T]) (*T, error) {
	// 0. 入口取消检查（#915，与 GetOrLoad 同口径）
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 1. 前置检查走非删除式读路径（同 GetOrLoad——pkg#72；命中即返含
	//    nil 值真值命中，#203）
	value, hit, err := sf.peek(ctx, key)
	if err != nil {
		return nil, err
	}
	if hit {
		return value, nil
	}

	// 2. 直接回源，不经 flight（pkg#353：合并会串味）
	return sf.loadOnce(ctx, key, sfWithSource, source, nil, 0)
}

// GetOrLoadWithSourceTTL 按调用注入的 source 回源并按 ttl 回填（pkg#77）。
//
// 与 GetOrLoadWithSource 的差别：回源函数可携带动态 TTL（SourceFuncWithTTL），
// 且 ttl > 0 时覆盖回源给出的 TTL（ttl <= 0 时按回源给出的 TTL，仍无则
// 退回构造期默认 TTL）。
//
// ⚠️ 合并语义（pkg#353）：同 GetOrLoadWithSource——**本路径不进 singleflight**，
// 并发未命中各自回源；注入的 source 与 TTL 不被并发合并吞掉。
//
// 内层不支持按调用注入（未实现 cache.SourceInjector）时退回内层的构造期
// 回源；此时 ttl > 0 仍生效（覆盖构造期回源给出的 TTL）。
func (sf *SingleFlightCache[T]) GetOrLoadWithSourceTTL(ctx context.Context, key string, source SourceFuncWithTTL[T], ttl time.Duration) (*T, error) {
	// 0. 入口取消检查（#915，与 GetOrLoad 同口径）
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 1. 前置检查走非删除式读路径（同 GetOrLoad——pkg#72；命中即返含
	//    nil 值真值命中，#203）
	value, hit, err := sf.peek(ctx, key)
	if err != nil {
		return nil, err
	}
	if hit {
		return value, nil
	}

	// 2. 直接回源，不经 flight（pkg#353：合并会串味/丢 TTL）
	return sf.loadOnce(ctx, key, sfWithSourceTTL, nil, source, ttl)
}

// loadFlightKeyPrefix 普通加载路径的 flight 键命名空间前缀（#692）。
//
// 三条 flight 路径各有独立命名空间（前导 NUL 标出命名空间），三者互不重叠：
//
//	loadFlightKeyPrefix    普通 GetOrLoad（构造期 Source）
//	mergeFlightKeyPrefix   合并路径（按调用注入 Source + 显式合并键）
//	refreshFlightKeyPrefix Refresh（删除重建）
//
// 为什么普通路径也要前缀（此前是**裸键**）：业务键是调用方给的任意字符串，
// 裸键当 flight 键时，只要 cacheKey 恰好以 "\x00merge:" / "\x00refresh:"
// 开头就会撞进另两条路径的键空间 ⇒ 拿到别条路径的值（跨 key 交付错值，
// 且缓存条目归属被污染）。前缀让「路径」成为键的**结构性**一部分，而不是
// 靠「业务键不会长得像内部前缀」这种约定兜着。
const loadFlightKeyPrefix = "\x00load:"

// mergeFlightKeyPrefix 合并路径的 flight 键命名空间前缀（#692）——与
// loadFlightKeyPrefix / refreshFlightKeyPrefix 同款形状（前导 NUL 标出
// 命名空间），三个键空间互不重叠。
//
// 命名空间隔离的理由：若合并路径与普通路径共用键空间，同一个 cacheKey 的
// 两条路径会落进同一个 flight——普通路径（构造期 Source）的结果会被合并
// 路径（注入 Source）抢走，反之亦然：既是 #353 的串味，也把「不声明就不
// 合并」的纪律从构造期路径泄漏到合并路径。
const mergeFlightKeyPrefix = "\x00merge:"

// mergeFlightKey 构造合并路径的复合 flight 键：(cacheKey, mergeKey)。
//
// 编码必须**无歧义**：flight 键相同 ⇒ 两次不同语义的回源被合并成一次 ⇒
// 等待者拿到别人的结果。裸拼（前缀+cacheKey+分隔符+mergeKey）在分隔符
// 出现在业务键里时**不可逆**——(cacheKey="a\x00b", mergeKey="c") 与
// (cacheKey="a", mergeKey="b\x00c") 拼出同一个键 ⇒ 为 "a\x00b" 回源的值
// 被交付给 cacheKey="a" 的调用方（跨 key 交付错值，条目归属一并被污染）。
//
// ⇒ 用**长度前缀**编码：前缀 + len(cacheKey) + ":" + cacheKey + mergeKey。
// 长度是**字节数** ⇒ 解码无歧义（cacheKey 内含 ':' 或任意分隔符都不影响
// 切分——切分点由长度决定，不由字符决定）。
func mergeFlightKey(cacheKey, mergeKey string) string {
	return mergeFlightKeyPrefix + strconv.Itoa(len(cacheKey)) + ":" + cacheKey + mergeKey
}

// GetOrLoadWithSourceTTLKeyed 按调用注入的 source 回源并按 ttl 回填，
// mergeKey 非空时按 (cacheKey, mergeKey) 在包内合并并发回源（#692）。
//
// ⚠️ mergeKey **只隔离 flight 侧**——回填键仍是 cacheKey，不是
// (cacheKey, mergeKey)（#701）。反例（null marker 投毒序列）：cacheKey=
// "api-token"、mergeKey="tenantA" 的调用先到，其 source 返回 (nil, nil)
// ⇒ 内层落 null marker（默认 NullTTL 1 分钟）；随后 mergeKey="tenantB"、
// source 本可返回真值的调用在**前置检查**阶段就命中该 marker ⇒ 自己的
// source 一次都不执行，直接拿到 (nil, nil)；真值形态同理——tenantA 的
// 回源结果在 TTL 窗口内被 tenantB 的全部调用方静默复用。
// ⇒ 规则：**不同值域必须用不同 cacheKey**（mergeKey 只承诺 flight 侧隔离）。
// 需要缓存层也按 mergeKey 隔离时用 GetOrLoadWithSourceTTLKeyedEntry（回填键
// 取 (cacheKey, mergeKey)）。
//
// 存在的理由（#353 的续作）：#353 裁定「按调用注入的 source 不参与
// singleflight」——source 函数不可比较，按 key 合并会让等待者共享先到者
// 的回源结果（同 key 不同调用方注入不同回源时，可能拿到别的调用方凭据取回
// 的值），该裁决**保持不变**。但 #353 同时留了一个出口：「同一调用方显式
// 声明语义等价」的场景仍需要库内的合并入口（否则消费方只能自己在外层再套
// 一层 singleflight.Flight，合并键与缓存键的对应关系散在消费方）。
//
// 本方法就是那个出口，代价与前提都是显式的：
//   - **mergeKey 非空** ⇒ 该 cacheKey 上「声明同 mergeKey」的并发调用在包内
//     合并：只回源一次，全部调用方拿到同一结果；
//   - **mergeKey 为空** ⇒ 行为与 GetOrLoadWithSourceTTL 逐字节一致（不合并，
//     各回源各的）——#353 的安全裁决一字未改：不声明就不合并；
//   - **同 cacheKey + 不同 mergeKey 在 flight 侧互不串味**：合并键是
//     (cacheKey, mergeKey)，不同 mergeKey 各回源一次（**仅 flight 侧**——
//     缓存条目本身仍按 cacheKey 共享：缓存键的语义由调用方定，合并键只管
//     flight 侧；后到者会命中前者写入的条目、自己回源 0 次，这是既有
//     缓存语义，不是合并语义；⚠️ 该边界与投毒反例见首段 ⚠ 条目）；
//   - **合并的前提由调用方声明**：mergeKey 相同即调用方承诺「同 mergeKey 的
//     回源语义等价」，leader 用首个调用方注入的那份 source 执行共享回源。
//
// 共享回源的生命周期（与 GetOrLoad 同口径，#566）：flight 闭包跑在
// context.WithoutCancel(ctx) 上并套 sharedLoadTimeout（30s）上界——leader
// 断开/超时不再把取消传染给同批 waiter。⚠️ 该上界只对**随 ctx 取消返回的
// source** 生效：无视 ctx 的 source 会占住 flight 键直至其自然返回，期间同
// (cacheKey, mergeKey) 的新调用方命中仍在册的调用、成为 waiter 阻塞等待
// （#702）。waiter 自身的 ctx 取消仍然即时返回（与 GetOrLoad 的 waiter 语义
// 一致）。
//
// 命中语义与内层能力与 GetOrLoadWithSourceTTL 完全一致：前置检查走非删除式
// 读路径（Peek，pkg#72；命中即返含 nil 值真值命中，#203），负缓存
// （null marker）与动态 TTL 语义由内层 loadOnce 的注入分支承担（不绕开它）。
//
// 内层不支持按调用注入（未实现 cache.SourceInjector）时退回内层的构造期
// 回源——能力缺失是内层的事实，与现有 GetOrLoadWithSourceTTL 同一退化口径。
func (sf *SingleFlightCache[T]) GetOrLoadWithSourceTTLKeyed(
	ctx context.Context, key, mergeKey string,
	source SourceFuncWithTTL[T], ttl time.Duration,
) (*T, error) {
	// mergeKey 为空 ⇒ 与现有路径逐字节一致（不合并；#353 的裁决不变）。
	if mergeKey == "" {
		return sf.GetOrLoadWithSourceTTL(ctx, key, source, ttl)
	}

	// 0. 入口取消检查（#915，与 GetOrLoad 同口径）
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 1. 前置检查走非删除式读路径（同 GetOrLoad——pkg#72；命中即返含
	//    nil 值真值命中，#203）
	value, hit, err := sf.peek(ctx, key)
	if err != nil {
		return nil, err
	}
	if hit {
		return value, nil
	}

	// 2. 包内合并：flight 键 = 命名空间前缀 + 长度前缀编码的 (cacheKey,
	//    mergeKey)——与普通 GetOrLoad / Refresh 的 flight 键空间物理隔离
	//    （三条路径互不污染）。
	val, err := sf.flight.Do(ctx, mergeFlightKey(key, mergeKey), func(ctx context.Context) (*T, error) {
		// #566：共享回源与 leader 生命周期解耦（取消/超时剥离），
		// 再套有界超时——等待者不被先到者的断开连坐，故障源也不永久占键。
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedLoadTimeout)
		defer cancel()
		// leader 用首个调用方注入的那份 source（mergeKey 相同即调用方承诺
		// 语义等价）；负缓存与动态 TTL 语义由内层注入分支承担。
		return sf.loadOnce(loadCtx, key, sfWithSourceTTL, nil, source, ttl)
	})
	if err != nil {
		return nil, err
	}
	return val, nil
}

// Stats 返回内层缓存的观测计数快照（pkg#76）。
//
// 装饰器不得丢能力：内层实现 cache.StatsProvider 时原样委托；否则返回零值
// 快照——能力缺失是内层的事实（同 MGet/Peek 的退化口径）。
//
// 计数口径（pkg#90 + #250）：装饰器的前置检查计入内层计数，回源加载路径
// 不再重复计任何一侧（未命中与命中都不计）⇒ 一次读恰好计入命中或未命中
// 之一（与内层直连一致）。
func (sf *SingleFlightCache[T]) Stats() Stats {
	if sp, ok := sf.inner.(StatsProvider); ok {
		return sp.Stats()
	}
	return Stats{}
}

// MGet 批量获取：内层具备批量能力时直接委托（装饰器不得退化批量）；
// 内层无批量能力时退化为逐键读取。
//
// 退化路径的命中语义（#566）：逐键走 GetEx（内层具备 HitGetter/PeekGetter
// 时可区分「命中 nil 真值」与「缺席」），map 里保留**键在场、值为 nil**
// 的真值命中——此前用 `if v != nil` 过滤会把 nil 真值命中整键丢掉，违反
// BatchGetter「map 只含命中真值的键」契约（nil 值条目也是命中真值）。
// 内层既无 HitGetter 也无 PeekGetter 时无法区分二者，nil 真值命中仍会
// 退化成缺席（能力缺失是内层的事实；需要严格语义时不要包装这类后端）。
func (sf *SingleFlightCache[T]) MGet(ctx context.Context, keys ...string) (map[string]*T, error) {
	return MGetExOrMGet(ctx, sf.inner, keys...)
}

// MGetEx 批量获取并区分「未命中」与「命中但值为 nil」（BatchHitGetter 能力
// 转发，#566）。内层具备批量命中能力时原样委托；否则退化为逐键 GetEx——
// 对**每个请求键**各给一条 BatchEntry（缺席键 Hit=false），nil 真值命中在
// 内层能区分时如实给 Hit=true。
func (sf *SingleFlightCache[T]) MGetEx(ctx context.Context, keys ...string) (map[string]BatchEntry[T], error) {
	hits, err := MGetExOrMGet(ctx, sf.inner, keys...)
	if err != nil {
		return nil, err
	}
	out := make(map[string]BatchEntry[T], len(keys))
	for _, key := range keys {
		out[key] = BatchEntry[T]{}
	}
	for key, v := range hits {
		out[key] = BatchEntry[T]{Value: v, Hit: true}
	}
	return out, nil
}

// refreshFlightKeyPrefix Refresh 路径的 flight 键命名空间前缀（pkg#353）：
// 与 load 路径分键——「强刷」是删除重建，与进行中的普通加载合并会把强刷
// 退化成「加入当前加载」，等待者可能拿回刷新请求之前的旧加载结果。
//
// 与 loadFlightKeyPrefix / mergeFlightKeyPrefix 是三个互不重叠的命名空间
// （前缀不同 ⇒ 键必不同 ⇒ 任何业务键内容都撞不进别条路径）。
const refreshFlightKeyPrefix = "\x00refresh:"

// Refresh 刷新缓存（带 singleflight 保护）。
//
// 合并语义（pkg#353）：Refresh 只与同 key 的其他 Refresh 合并（语义同一：
// 都是删除重建）；与进行中的 GetOrLoad 不合并——否则强刷退化为加入当前
// 加载，返回旧值。Refresh 只对构造期 Source 的形态有意义（与
// GetOrLoadWithSource 不同，这里无逐调用参数，按 key 合并安全）。
//
// 共享刷新的生命周期（2026-12-02 第七轮审计·数据族 条目 4e，对齐 GetOrLoad
// 的 #566 纪律）：flight 闭包在 context.WithoutCancel(ctx) 上执行并套
// [sharedLoadTimeout] 上界——leader 断开/超时不再把取消传染给同批等待的
// Refresh。⚠️ 该上界只对**随 ctx 取消返回的 source** 生效：无视 ctx 的
// source 会占住 flight 键直至其自然返回，期间同 key 的新调用方成为 waiter
// 阻塞等待（#702）。首轮结果仍由全体调用方共享（含 leader 自己）。
func (sf *SingleFlightCache[T]) Refresh(ctx context.Context, key string) (*T, error) {
	// 入口取消检查（#915，与 GetOrLoad 同口径）：已取消的调用方不拉起新的
	// 共享刷新（Checker.Check 同款纪律）。
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	val, err := sf.flight.Do(ctx, refreshFlightKeyPrefix+key, func(ctx context.Context) (*T, error) {
		// #566 同款纪律：共享刷新与 leader 生命周期解耦（取值保留、取消/
		// 超时剥离），再套有界超时——等待者不被先到者的断开连坐，故障源
		// 也不永久占键。
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedLoadTimeout)
		defer cancel()
		return sf.inner.Refresh(refreshCtx, key)
	})
	if err != nil {
		return nil, err
	}
	return val, nil
}

// Sweep 手动清扫过期条目（Sweeper 能力转发，#566）：内层具备 Sweeper 时
// 原样委托；否则返回 0——能力缺失是内层的事实（没有可手动清扫的过期表），
// 与 Stats 的零值快照同口径。
func (sf *SingleFlightCache[T]) Sweep(ctx context.Context) int {
	if sw, ok := sf.inner.(Sweeper); ok {
		return sw.Sweep(ctx)
	}
	return 0
}

// Close 释放内层资源（生命周期转发，#566）：内层提供 Close(ctx) error 时
// 原样委托；否则返回 nil——装饰器自身没有后台 goroutine/外部资源。
// 幂等：组件自身 sync.Once（仓规「Close + sync.Once」守卫落在装饰器方法体，
// 2026-11-28 治理波 B1 契约燃尽）——此前幂等性完全押在被委托方（装饰器对
// 任意 inner 静态判不出守卫），现在装饰器自身保证「重复 Close 只下探一次」。
func (sf *SingleFlightCache[T]) Close(ctx context.Context) error {
	sf.closeOnce.Do(func() {
		if c, ok := sf.inner.(interface{ Close(context.Context) error }); ok {
			sf.closeErr = c.Close(ctx)
		}
	})
	return sf.closeErr
}

// 编译期能力契约：SingleFlightCache 具备观测计数能力（pkg#76）、按调用
// 注入回源的能力（pkg#77）、NX 写入能力（NXSetter）以及读命中/批量命中/
// 手动清扫/关闭能力（#566）——装饰器不丢能力。
var (
	_ StatsProvider                             = (*SingleFlightCache[int])(nil)
	_ SourceInjector[int]                       = (*SingleFlightCache[int])(nil)
	_ NXSetter[int]                             = (*SingleFlightCache[int])(nil)
	_ InvalidationGuard[int]                    = (*SingleFlightCache[int])(nil)
	_ HitGetter[int]                            = (*SingleFlightCache[int])(nil)
	_ BatchHitGetter[int]                       = (*SingleFlightCache[int])(nil)
	_ Sweeper                                   = (*SingleFlightCache[int])(nil)
	_ interface{ Close(context.Context) error } = (*SingleFlightCache[int])(nil)
)
