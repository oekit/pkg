package cache

import (
	"context"
	"strconv"
	"time"

	"github.com/oekit/pkg/contextx"
)

// KeyedEntry 描述一个「按 (cacheKey, mergeKey) 复合键存放」的缓存条目
// （#701 实现层提案）。
//
// 存在的理由：GetOrLoadWithSourceTTLKeyed 的 mergeKey **只隔离 flight 侧**
// ——回填键是 cacheKey ⇒ 同 cacheKey 的不同 mergeKey 共享同一条缓存条目
// （含 null marker）。当不同 mergeKey 属于**不同值域**（如按租户取凭据）时，
// 先到者的 (nil, nil) 回源会落 null marker，把后到者本可成功的回源整个
// 短路（投毒成本 = 一次 (nil,nil) 回源，受害窗口 = 整个 NullTTL）。
// KeyedEntry 把值域标识纳入**回填键**：条目按 (cacheKey, mergeKey) 存放 ⇒
// 不同 mergeKey 各存各的条目，null marker 也不例外。
//
// 零值（CacheKey 与 MergeKey 皆空）是合法输入：语义等同
// GetOrLoadWithSourceTTLKeyed(ctx, "", "", ...)——mergeKey 为空 ⇒ 不合并、
// 不做复合键隔离（与既有路径逐字节一致）。
type KeyedEntry struct {
	// CacheKey 调用方的业务缓存键——值域标识的第一段。
	CacheKey string
	// MergeKey 合并键——值域标识的第二段；同 (CacheKey, MergeKey) 的并发
	// 调用在 flight 侧合并（调用方声明语义等价），不同 MergeKey 的条目
	// 互不可见（null marker 也不例外）。
	MergeKey string
}

// keyedEntryCacheKeyPrefix 复合条目键的命名空间前缀（#701）。
//
// 前导 NUL 标出「这是内部编码的复合键」⇒ 与业务 cacheKey 空间互不相交
// （业务键不会以 NUL 开头）：复合条目不会撞进普通路径的条目，普通条目也不
// 会被复合键读中。
const keyedEntryCacheKeyPrefix = "\x00entry:"

// keyedEntryFlightKeyPrefix 复合条目路径的 flight 键命名空间前缀（#701）。
//
// 与 loadFlightKeyPrefix / mergeFlightKeyPrefix / refreshFlightKeyPrefix 是
// 四个互不重叠的命名空间（前导 NUL 标出命名空间）。
//
// 为什么不复用 mergeFlightKeyPrefix：合并路径（GetOrLoadWithSourceTTLKeyed）
// 的回填键是 cacheKey，本路径的回填键是复合键 ⇒ 同一 (cacheKey, mergeKey)
// 走两条路径时若共用 flight 键，等待者会拿到「回填键不同」的结果（条目归属
// 被污染）。分键 ⇒ 两条路径互不合并、互不交付。
const keyedEntryFlightKeyPrefix = "\x00merge-entry:"

// keyedEntryCacheKey 构造复合条目的缓存键：(cacheKey, mergeKey)。
//
// 编码必须**无歧义**（同 mergeFlightKey 的理由）：裸拼在分隔符出现在业务键里
// 时不可逆 ⇒ 不同 (cacheKey, mergeKey) 拼出同一个键 ⇒ 跨值域交付错条目。
// ⇒ 长度前缀编码：前缀 + len(cacheKey) + ":" + cacheKey + mergeKey（长度是
// **字节数** ⇒ 切分点由长度决定，不由字符决定）。
func keyedEntryCacheKey(cacheKey, mergeKey string) string {
	return keyedEntryCacheKeyPrefix + strconv.Itoa(len(cacheKey)) + ":" + cacheKey + mergeKey
}

// keyedEntryFlightKey 构造复合条目路径的 flight 键：(cacheKey, mergeKey)。
//
// 与 keyedEntryCacheKey 同款长度前缀编码（歧义 ⇒ 跨值域合并 ⇒ 交付错值）。
func keyedEntryFlightKey(cacheKey, mergeKey string) string {
	return keyedEntryFlightKeyPrefix + strconv.Itoa(len(cacheKey)) + ":" + cacheKey + mergeKey
}

// keyedEntrySource 包装调用方注入的 source：内层按**复合键**寻址，回源函数
// 收到的仍是**原始 cacheKey**（复合键是内部编码，不泄漏到业务回源）。
//
// source 为 nil ⇒ 返回 nil（内层退回构造期回源；nil 参数 = 显式回退默认值，
// 不是非法参数）。
func keyedEntrySource[T any](cacheKey string, source SourceFuncWithTTL[T]) SourceFuncWithTTL[T] {
	if source == nil {
		return nil
	}
	return func(ctx context.Context, _ string) (*T, time.Duration, error) {
		return source(ctx, cacheKey)
	}
}

// GetOrLoadWithSourceTTLKeyedEntry 按调用注入的 source 回源并按 ttl 回填，
// **回填键取 (cacheKey, mergeKey)**——缓存条目与 flight 合并键都按合并键
// 隔离（#701 实现层提案）。
//
// 与 GetOrLoadWithSourceTTLKeyed 的差别只有一处，但正是 #701 的要害：
//   - GetOrLoadWithSourceTTLKeyed：mergeKey **只隔离 flight 侧**，回填键
//     仍是 cacheKey ⇒ 同 cacheKey 的不同 mergeKey 共享同一条目（含 null
//     marker）⇒ 跨值域投毒面照旧（反例见该方法首段 ⚠）；
//   - 本方法：回填键取 (cacheKey, mergeKey) 的复合键 ⇒ 不同 mergeKey 各存
//     各的条目，tenantA 的 (nil, nil) null marker 不会短路 tenantB 的回源。
//
// 复合键是**内部编码**（命名空间前缀 + 长度前缀，见 keyedEntryCacheKey）：
//   - 调用方注入的 source 收到的仍是**原始 cacheKey**（复合键只用于缓存层
//     寻址，不泄漏到回源函数）；
//   - 复合键与业务 cacheKey 空间互不相交（前导 NUL 命名空间前缀）⇒ 不会
//     撞进普通路径的条目；
//   - 内层**构造期**回源（未注入 source 时的回退路径）收到的是复合键——
//     构造期回源是内层自有闭包、拿不到原始 cacheKey ⇒ 需要按原始 cacheKey
//     回源时必须注入 source。
//
// mergeKey 为空 ⇒ 退回 GetOrLoadWithSourceTTL（不合并、不做复合键隔离，
// 与既有路径逐字节一致）。
//
// 共享回源的生命周期（与 GetOrLoadWithSourceTTLKeyed 同口径，#566/#701）：
// flight 闭包跑在 context.WithoutCancel(ctx) 上并套 sharedLoadTimeout（30s）
// 上界——**该上界只对随 ctx 取消返回的 source 生效**（#702）：无视 ctx 的
// source 会占住 flight 键直至其自然返回，期间同 (cacheKey, mergeKey) 的新
// 调用方命中仍在册的调用、成为 waiter 阻塞等待。
//
// 本方法与 GetOrLoadWithSourceTTLKeyed 使用**不同的 flight 键命名空间**
// ⇒ 同一 (cacheKey, mergeKey) 走两条路径时互不合并（两条路径的回填键不同，
// 合并会交付错条目）。
func (sf *SingleFlightCache[T]) GetOrLoadWithSourceTTLKeyedEntry(
	ctx context.Context, entry KeyedEntry,
	source SourceFuncWithTTL[T], ttl time.Duration,
) (*T, error) {
	// mergeKey 为空 ⇒ 与现有路径逐字节一致（不合并、不隔离；#353 的裁决不变）。
	if entry.MergeKey == "" {
		return sf.GetOrLoadWithSourceTTL(ctx, entry.CacheKey, source, ttl)
	}

	// 0. 入口取消检查（#915，与 GetOrLoad 同口径）
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 复合键：缓存层的寻址键（条目按 (cacheKey, mergeKey) 存放 ⇒ 不同值域
	// 互不可见，null marker 也不例外）。
	cacheKey := keyedEntryCacheKey(entry.CacheKey, entry.MergeKey)

	// 1. 前置检查走非删除式读路径（同 GetOrLoad——pkg#72；命中即返含 nil 值
	//    真值命中，#203），读的是**复合键** ⇒ 只看得到本值域的条目。
	value, hit, err := sf.peek(ctx, cacheKey)
	if err != nil {
		return nil, err
	}
	if hit {
		return value, nil
	}

	// 2. 包内合并：flight 键 = 独立命名空间 + 长度前缀编码的 (cacheKey,
	//    mergeKey)——与普通 / 合并 / 刷新三条路径的键空间物理隔离（四条路径
	//    互不污染）。
	val, err := sf.flight.Do(ctx, keyedEntryFlightKey(entry.CacheKey, entry.MergeKey), func(ctx context.Context) (*T, error) {
		// #566：共享回源与 leader 生命周期解耦（取消/超时剥离），再套有界
		// 超时——等待者不被先到者的断开连坐。
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedLoadTimeout)
		defer cancel()
		// leader 用首个调用方注入的那份 source（mergeKey 相同即调用方承诺
		// 语义等价）；负缓存与动态 TTL 语义由内层注入分支承担（不绕开它）。
		return sf.loadOnce(loadCtx, cacheKey, sfWithSourceTTL, nil, keyedEntrySource(entry.CacheKey, source), ttl)
	})
	if err != nil {
		return nil, err
	}
	return val, nil
}
