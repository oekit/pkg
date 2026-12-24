package cache

import (
	"context"
	"time"

	"github.com/oekit/pkg/errors"
)

// Cache 是泛型缓存接口，面向接口编程。
// 只定义通用的缓存操作，不绑定具体实现或模式。
//
// # 实现契约（所有 Cache[T]/CacheAside[T] 实现必须遵守）
//
// 值语义（别名警告）：
//
//	实现**可以**返回缓存内部共享引用（零拷贝热路径，如 LocalCache），
//	调用方**禁止改写**返回的 *T 指向的值——改写会直接污染缓存条目，
//	并与并发读构成 data race；需要可变副本时调用方自行拷贝。
//	序列化型实现（如 Redis 后端）每次反序列化返回新副本，天然无别名。
//	同一接口允许两种别名语义，因此调用方一律按"只读"对待返回值。
//	Set/SetWithTTL 传入的 value 同理：实现不拷贝时调用方此后不得改写。
//	实现可以额外提供「读命中返回副本」的可选开关（LocalCache：
//	LocalConfig.CloneOnRead）——开启后读命中返回副本，调用方可改写
//	返回值而不污染缓存条目；未开启时按上面的共享引用口径。
//
// (nil, nil) 三种情形：
//
//		Get/GetOrLoad 返回 (nil, nil) 表示"无值可返"，具体有**三种**情形：
//
//	 1. key miss——key 不存在或条目已过期；
//	 2. 命中 null marker（见 SourceFunc）——回源曾判定"数据不存在"的
//	    防穿透标记；
//	 3. 命中**显式存入的 nil 真值**——Set/SetWithTTL(ctx, key, nil) 存入
//	    isNull=false、value=nil 的条目：调用方声明"该 key 的值就是 nil"，
//	    它不是 miss，TTL 内不应回源。
//
//		按本契约实现「(nil, nil) ⇒ 数据不存在 ⇒ 回源回填」的装饰器/后端
//		必须把情形 3 排除在外（否则会在该条目 TTL 内反复回源覆盖）。
//		区分三种情形是 GetEx/Peek（HitGetter/PeekGetter 可选接口）的职责：
//		hit=true 即情形 3（命中真值条目，值可能为 nil）；hit=false 覆盖
//		情形 1/2（对读语义等价，区分它们是回源策略/Exists 的事）。
//		error 非 nil 时值无效；miss 不是 error，不应记错误日志。
//
// 回填 best-effort：
//
//	GetOrLoad/Refresh 从 Source 取到数据后的回填写入失败**不阻断**返回
//	已取到的数据（实现自行记日志）；下次请求会重新回填。
//
// 回填 vs 写后失效（并发竞态条款，实现分档，2026-12-01 数据族审计条目 2；
// 2026-12-02 第七轮审计·数据族 条目 3 升档：两档守卫均已兑现，本段此前
// 的「待补档挂账 + 消费方短期缓解」指引随之撤回——消费方无需再自行缓解）：
//
//	GetOrLoad 在 Source 执行期间，同 key 可能被并发 Del/覆盖写（写后失效
//	纪律）。回填把**旧时刻**取到的数据写回，会在失效之后复活旧值——
//	回填 TTL 越长复活窗口越久。两档守卫均已落地：
//	  - 世代守卫档（LocalCache，#200）：回源前捕获 key 世代，回填阶段
//	    世代已推进即放弃——写后失效不被在途回源击穿（回归见本包
//	    invalidation_race_test.go）。该能力已外置为可选接口 InvalidationGuard
//	    （GenerationSnapshot/SetIfUnchanged）：组合层（如 data/twolevel 的
//	    L1 回填）在构造期强制要求该接口，缺失即返回 error 拒绝装配
//	    （fail-fast，不再退回裸 Set）；
//	  - 复核写入档（Redis 后端，redisx#303）：Del/Set 族写面同管道 bump
//	    世代键，回填经 Lua 代数比对（gen 未变才 SET，变了整笔放弃）——
//	    见 redisx/cache/generation.go 及其 backfill_race_test.go。
//	跨实现通用语义由 cachetest 契约套件钉住（pkg/cache/cachetest 的第 11
//	场景 backfill_vs_write_invalidation，data/cachetest 门面同套转发）——
//	**仲裁权归套件**，本包 invalidation_race_test.go 与 redisx 的
//	backfill_race_test.go 是实现级回归，降为补充（2026-12-02 第七轮审计·
//	数据族 Lane-2 条目 6）。
//
// TTL 来源：
//
//   - Set：使用实现构造时配置的默认 TTL；
//   - SetWithTTL：显式传参；
//   - GetOrLoad 回填：默认 TTL；实现若支持动态回填 TTL（SourceFuncWithTTL，
//     pkg#11——如第三方 token 的 expires_in），按回源结果的 TTL 覆盖，<=0 回退默认。
//
// TTL<=0 的语义（0 = 不过期还是实现默认值）由各实现的配置文档定义
// （LocalCache：0 = 不过期；Redis 后端见各自 Config）。
//
// 生命周期：
//
//	接口不含 Close——生命周期属于具体实现的资源管理，不由接口约束。
//	需要停止后台资源的实现自行提供 Close，并遵循仓库硬规则签名
//	Close(ctx context.Context) error + sync.Once 幂等。
type Cache[T any] interface {
	// Get 获取缓存。
	// 返回 (nil, nil) 表示无值可返（miss / null marker / 显式存入的 nil 真值
	// 三种情形，见包级"实现契约"）。
	Get(ctx context.Context, key string) (*T, error)

	// Set 设置缓存（使用实现构造时的默认 TTL）。
	Set(ctx context.Context, key string, value *T) error

	// SetWithTTL 设置缓存（显式 TTL）。
	SetWithTTL(ctx context.Context, key string, value *T, ttl time.Duration) error

	// Del 删除缓存。key 不存在时不得报错（幂等）。
	Del(ctx context.Context, key string) error

	// DelBatch 批量删除缓存。同 Del 幂等。
	DelBatch(ctx context.Context, keys ...string) error

	// Exists 检查缓存是否存在。
	// 对 null marker 返回 true（"缓存知道该 key 不存在"也是一种存在）。
	Exists(ctx context.Context, key string) (bool, error)
}

// SourceFunc 缓存未命中时的数据获取函数。
//
// 返回 (nil, nil) 表示数据不存在——实现会缓存 null marker 防穿透：
// 后续 GetOrLoad 命中 null marker 时直接返回 (nil, nil)，不再调用 Source；
// Exists 对 null marker 返回 true。
//
// null 标记的 TTL 语义由各实现的配置定义
// （LocalCache：NullTTL 0 = 默认 1 分钟，负值 = 显式禁用空值缓存）。
//
// Source 返回的 *T 所有权随值语义契约：实现回填后调用方与实现共享引用
// 或各持副本，取决于实现（同"实现契约"的值语义，调用方一律只读对待）。
type SourceFunc[T any] func(ctx context.Context, key string) (*T, error)

// SourceFuncWithTTL 携带动态回填 TTL 的数据获取函数（pkg#11）。
// ttl > 0 按其缓存；ttl <= 0 回退实现配置的默认 TTL；
// 返回 (nil, ttl, nil) 仍走 null marker 防穿透（此时 ttl 不生效，null marker
// 的 TTL 由实现配置治理——LocalCache 为 NullTTL）。
// 典型场景：第三方 token 的 expires_in、上游按内容给出的缓存窗口。
type SourceFuncWithTTL[T any] func(ctx context.Context, key string) (*T, time.Duration, error)

// StaleIfError 语义（pkg#11，由支持它的实现提供——LocalCache 经 LocalConfig
// 开启）：回源失败且存在已过期的历史真值时返回陈旧值（fail-open——防上游
// 抖动放大为拒绝服务）；null marker 不参与 stale，TTL=0 永不过期条目无
// stale 语义（它们不会过期）。命中时实现的 OnStale 回调（若配置）可观测。
//
// 选择性 stale（#172）：SourceFunc/SourceFuncWithTTL 在**被调用期间**即可
// 取消本次兜底，不必让消费方发明毒标记绕行——
//
//   - 返回 unwrap 命中 ErrNoStale 的错误（errors.Is(err, ErrNoStale)）：
//     即使 StaleIfError 开启也原样回传，不吃 stale——「上游明确拒绝」类
//     错误（401/403/业务拒绝）用它表达「此错误不配吃 stale」；
//   - 对本 key 调 Del：兜底资格在回源**之后**重新捕获（不是调 Source 前的
//     快照），Del 掉过期真值即取消兜底。
//
// 装饰器（SingleFlightCache）语义同步：singleflight 共享的是 leader 过滤后
// 的结果，等待方拿到的与 leader 一致（取消即全员拿错误，兜底即全员拿陈旧值）。

// ErrNoStale 是「取消 stale 兜底」的可识别哨兵错误（#172）。
//
// 回源错误 unwrap 命中本哨兵（errors.Is(err, ErrNoStale)）时，即使
// StaleIfError 开启也**原样回传**、不吃 stale 兜底。用法：把哨兵包进错误
// 链即可（errors.Wrap(cache.ErrNoStale, "upstream denied") 或
// fmt.Errorf("...: %w", cache.ErrNoStale)），消费方对业务错误的 errors.Is
// 判定不受影响。
//
// 典型场景：被撤销的权限、被踢的会话借旧缓存旁路认证——「上游明确拒绝」
// 类错误必须原样传播，不能 fail-open 到过期真值。另一条取消路径是 Source
// 内对本 key 调 Del（见 StaleIfError 语义的「选择性 stale」）。
var ErrNoStale = errors.New("cache: stale-if-error fallback declined for this error")

// CacheAside 是 Cache-Aside 模式扩展接口。
// 在 Cache 基础上增加数据源回填、刷新等能力。
//
// GetOrLoad/Refresh 遵循包级"实现契约"：miss 非 error、回填 best-effort、
// null marker 防穿透。
//
// 新增后端（etcd/consul/...）必须实现本接口并通过
// github.com/oekit/data/cachetest 契约测试套件（Run 全绿）方可接入。
type CacheAside[T any] interface {
	Cache[T]

	// GetOrLoad 获取缓存，未命中时通过 Source 加载并回填。
	// Source 返回 (nil, nil) 时缓存 null marker（防穿透，TTL 见 SourceFunc）；
	// 后续调用命中 null marker 直接返回 (nil, nil)，不再调用 Source。
	GetOrLoad(ctx context.Context, key string) (*T, error)

	// Refresh 刷新缓存（删除后重新从 Source 加载）。
	Refresh(ctx context.Context, key string) (*T, error)
}

// BatchGetter 是批量读取的可选能力接口：实现方在单次网络往返（或单次
// 锁区间）内取回一批键，消费方经类型断言探测选用（缓存装饰器应向下
// 透传：内层具备批量能力时不得在外层退化为逐键）。
//
// 实现契约（与包级 (nil, nil) 双关一致的键缺席语义）：
//
//   - 返回 map 只含命中真值的键；key 不存在与命中 null marker 一律缺席。
//     缺席键的消费方应回退 GetOrLoad——真 miss 回源回填，marker 命中在
//     后端短路，两种情况都不会重复回源；
//   - MGet 是纯读：不回源、不回填、不产生 null marker；
//   - 批量中的反序列化失败按整批错误处理（与单键 Get 同口径）。
type BatchGetter[T any] interface {
	// MGet 批量获取。keys 为空时返回空 map。
	MGet(ctx context.Context, keys ...string) (map[string]*T, error)
}

// Sweeper 是可选能力接口：支持手动清扫过期条目（LocalCache 实现）。
//
// 供「不起后台清扫协程」的部署形态使用——短命命令行/宿主内嵌场景
// 由调用方在合适时机调用 Sweep 回收过期条目，避免为缓存常驻后台
// goroutine。实现须保证 Sweep 可重复调用（幂等：已回收的条目不再计数）。
type Sweeper interface {
	// Sweep 清扫过期条目，返回本次清除的条目数。
	Sweep(ctx context.Context) int
}

// HitGetter 是可选能力接口：取值时可区分「未命中」与「命中但值为 nil」。
//
// 既有 Cache[T].Get 以 (nil, nil) 同时表达「key 不存在」「命中 null
// marker」「命中但值为 nil」三种情况；实现本接口的方法额外给出命中
// 标志位（LocalCache：GetEx）。既有 Get 签名不变——本接口是可选能力，
// 不加入 Cache[T]（避免破坏其他后端实现）。
type HitGetter[T any] interface {
	// GetEx 获取缓存，第二个返回值为是否命中真值条目。
	// hit=false 表示未命中（不存在/已过期/null marker）；hit=true 时
	// 返回值可能为 nil（命中但值为 nil）。
	GetEx(ctx context.Context, key string) (*T, bool, error)
}

// BatchEntry 是批量读取的单键结果（pkg#238）：Hit 区分「nil 真值命中」
// 与「缺席」——MGet 返回的 map[string]*T 里，v, ok := m[k] 的 ok 对 nil
// 值条目也为 true，与缺席的区分只能靠键存在性，消费方极易误用
// （v == nil 判缺席 ⇒ nil 真值条目被误判、触发不必要的回源）。
type BatchEntry[T any] struct {
	// Value 命中真值条目的值——可能为 nil（调用方显式存了 nil 值）；
	// Hit=false 时恒为 nil。
	Value *T
	// Hit 是否命中真值条目：false = key 不存在、已过期，或命中 null
	// marker（与 GetEx 的 hit=false 同口径）。
	Hit bool
}

// BatchHitGetter 是可选能力接口：批量读取时区分「未命中」与「命中但值为
// nil」（pkg#238）——HitGetter 的批量形态（LocalCache：MGetEx）。
//
// 与 BatchGetter 的差别只在返回形态：BatchGetter.MGet 的 map 只含命中键
// （nil 值命中与缺席在 map 里不可区分），本接口对每个请求键都给出 Hit
// 标志。既有 MGet 签名不变——本接口是可选能力，不加入 Cache[T]。
type BatchHitGetter[T any] interface {
	// MGetEx 批量获取，返回 map 对每个请求键各给一条 BatchEntry：
	// Hit=true 时 Value 可能为 nil；Hit=false 表示该键缺席。
	MGetEx(ctx context.Context, keys ...string) (map[string]BatchEntry[T], error)
}

// PeekGetter 是可选能力接口：非删除式读取（LocalCache 实现：Peek）。
//
// 与 Get 的唯一差别是**读到过期条目时不删除它**：Get 走惰性删除路径
// （读路径顺带回收过期条目），而 stale-if-error 兜底（回源失败回退已过期
// 的历史真值）需要那份值仍留在表内。装饰器的前置检查若走 Get，会提前把
// 它删掉，使 StaleIfError 形同虚设（pkg#72）。
//
// 命中语义与 HitGetter 一致：hit=false 表示未命中（不存在/已过期/null
// marker）；hit=true 时返回值可能为 nil（命中但值为 nil）。
type PeekGetter[T any] interface {
	// Peek 非删除式获取缓存，第二个返回值为是否命中真值条目。
	// 命中真值条目时行为与 Get 一致（含读命中顺序提升与 CloneOnRead）；
	// 过期条目只算不命中，且**留在表内不被删除**。
	Peek(ctx context.Context, key string) (*T, bool, error)
}

// NXSetter 是可选能力接口：不存在才写入（LocalCache 实现：SetNX）。
//
// 与 Redis SET NX 同语义：占位/一次性标记/生成码唯一性这类「先到先得」的
// 写入，判定与写入必须原子完成（Get + Set 两步在并发下会双双判「不存在」
// 而覆盖彼此）。同 HitGetter/PeekGetter 的「可选能力接口 + 类型断言」哲学
// ——不加入 Cache[T]，不破坏其它后端实现。
//
// 实现契约：
//
//   - 「不存在」= 键无条目、条目已过期（含 StaleIfError 保留的过期真值），
//     或命中 null marker（那是「已知无值」的缓存声明，真值写入自然覆盖）；
//     「已存在」= 有未过期的真值条目——即使其值为 nil（键占位是本原语的
//     核心语义，Redis 对空值键的 SET NX 同样返回未命中）；
//   - 失败（返回 false）必须是**纯无操作**：不覆盖值、不动 TTL、不刷新
//     淘汰顺序（对齐 Redis SET NX 失败零副作用）；
//   - ttl 与 SetWithTTL 同口径：>0 按其过期，<=0 不过期；
//   - 写路径不计入 Stats（与 Set/Del 同口径；失败的 SetNX 是写尝试，
//     不是读 miss）。
type NXSetter[T any] interface {
	// SetNX 仅当 key 不存在时写入并返回 true；已存在返回 false（原子）。
	SetNX(ctx context.Context, key string, value *T, ttl time.Duration) (bool, error)
}

// Stats 是缓存的观测计数快照（pkg#76）。
//
// 口径（LocalCache 实现；各计数单调不减，只增不减）：
//
//   - Hits：读命中次数——读到**未过期的真值条目**。计入的读路径：
//     Get / GetEx / Peek / MGet 与 MGetEx（逐键）/ GetOrLoad（含按调用注入
//     回源的变体）。
//   - Misses：读未命中次数——key 不存在、已过期，或命中 null marker。
//     null marker 表示「数据不存在」、无值可返 ⇒ 计入未命中（与 GetEx/Peek
//     的 hit=false 口径一致）。**stale-if-error 兜底（回源失败回退已过期
//     真值）计入未命中、不计入命中**——它拿到的是已过期的条目，按上面的
//     Hits 口径（「未过期的真值条目」）不属于命中；一次 stale 读取恰好
//     计入一次未命中，不会同时计入命中。
//   - Evictions：容量淘汰次数——MaxSize 触发的 FIFO/LRU 淘汰。
//   - Expirations：TTL 过期回收次数——过期条目被移除（惰性删除或清扫）。
//   - Size：快照时刻的条目数。
//
// **不计入**：Exists（存在性探测，不是取值读路径）、Set/Del（写路径）。
//
// 快照语义：各计数字段分别原子读取、Size 在读锁下取——并发读写下快照是
// 近似一致的（各字段可能来自略有差别的时刻），但计数本身单调不减。
//
// 装饰器叠加的口径（pkg#90 + #250 修正）：SingleFlightCache 的 GetOrLoad
// 先做一次非删除式前置检查（Peek）——该次读计入内层计数；未命中时内层的
// 回源加载路径**不再重复计任何一侧**（未命中不重计是 pkg#90；前置检查与
// 内层自检之间该 key 被并发写入时，加载路径自检命中也**不补计命中**——
// 那是 #250：否则同一次读被计成 miss+hit 两次，命中率被系统性抬高）。
// ⇒ 一次读恰好计入命中或未命中之一，与内层直连口径一致（修正前未命中被
// 计两次，命中率指标失真：实测 90% 的真实命中率被报成 81.8%）。装饰器
// 自身不另设计数，Stats 原样透出内层快照。
//
// 该口径依赖内层提供「加载不计未命中」的能力（pkg 内 LocalCache 提供）；
// 内层不提供时装饰器退回内层原有口径（未命中被计两次）——能力缺失是内层
// 的事实，不是装饰器改写计数语义。
type Stats struct {
	Hits        int64
	Misses      int64
	Evictions   int64
	Expirations int64
	Size        int64
}

// StatsProvider 是可选能力接口：暴露缓存的观测计数快照（LocalCache 实现）。
//
// 消费方经类型断言探测选用（与 BatchGetter/Sweeper/HitGetter/PeekGetter
// 同款「可选能力接口 + 类型断言」哲学）——不加入 Cache[T]，不破坏其它后端
// 实现。典型用法：Prometheus GaugeFunc 在采集时读 Stats() 导出命中率。
type StatsProvider interface {
	// Stats 返回当前观测计数快照。
	Stats() Stats
}

// SourceInjector 是可选能力接口：支持「按调用注入回源函数」的缓存实现
// （LocalCache 实现）。
//
// 面向「回源依赖 key / 依赖调用上下文」的缓存形态（token / 凭据 / 租户级
// 缓存）：构造期固定的 Source 只能覆盖「一个函数管全部 key」，按调用注入则
// 让调用方在**调用点**给出本次回源函数——不必在缓存外再包一层
// key→source 注册表（那等于又自己写了一份缓存）。
//
// 注意：构造期 Source 本就收 key（SourceFunc 形如 func(ctx, key)），
// 「按 key 分派」一直可做；本接口补的是**按调用注入**这一层——
// 同一 key 的不同调用方可以给出不同的回源函数。
//
// 未实现本接口的后端：装饰器（SingleFlightCache）退回内层的构造期 Source
// ——能力缺失是内层的事实，不是装饰器引入的偏差。
type SourceInjector[T any] interface {
	// GetOrLoadWithSource 按调用注入的 source 回源（source 为 nil 时退回
	// 构造期 Source/SourceWithTTL）。
	GetOrLoadWithSource(ctx context.Context, key string, source SourceFunc[T]) (*T, error)

	// GetOrLoadWithSourceTTL 按调用注入的 source 回源并按 ttl 回填
	// （source 为 nil 时退回构造期回源；ttl <= 0 时按回源给出的 TTL，
	// 仍无则退回构造期默认 TTL）。
	GetOrLoadWithSourceTTL(ctx context.Context, key string, source SourceFuncWithTTL[T], ttl time.Duration) (*T, error)
}

// Generation 是世代守卫（InvalidationGuard）的世代快照句柄：实例内的
// opaque 单调值，仅对「同一缓存实例、同一 key」的 GenerationSnapshot
// 快照有意义——SetIfUnchanged 拿它判等，不等即放弃写入。跨实例/跨 key
// 传递快照值属编程错误（实例间世代互不相干，判等结果无契约意义）。
//
// 快照与世代值本身不携带语义（不暴露计数、不参与比较），消费方只做
// 「捕获 → 原样传回」；任何读取/持久化快照值的用法都不受契约保护。
type Generation uint64

// InvalidationGuard 是可选能力接口：带世代守卫的条件写入——「写后失效」
// 纪律下，在途回源（Source 执行）期间 key 被并发 Del/覆盖写时，回填不得
// 把失效前的旧值重新灌回缓存击穿整个 TTL 窗口（2026-12-02 第七轮审计·
// 数据族 条目 1；LocalCache 私有世代实现 #200 的导出形态）。
//
// 用法（组合层 L1 回填守卫的标准时序）：
//
//	var g InvalidationGuard[T] // 组合层构造期断言持有；缺失即返回 error（fail-fast）
//	gen, err := g.GenerationSnapshot(ctx, key) // 回源/L2 读之前捕获
//	// ... Source / L2 读 ...
//	ok, err := g.SetIfUnchanged(ctx, key, val, gen) // 世代未变才写
//
// 实现契约：
//
//   - GenerationSnapshot 返回 key 当前世代快照。世代由实现的一切写路径
//     （Set/SetWithTTL/SetNX/Del/DelBatch/回填）与 Clear 单调推进——捕获之后
//     该 key 发生过任何写/清空，快照即过期（判等必败）。从未写过且未清空的
//     key 快照为 0 值 Generation（合法：捕获 0 后 key 仍无任何写 ⇒ 写入放行；
//     Clear 后空键快照变为非 0 的当前清空世代令牌，使旧 0 快照失效）；快照
//     失败（远端实现可能的 IO 错误）返回 error，调用方应放弃本次受守卫的
//     回填（宁缺不错：不写比写旧值安全，下次读重新回源自愈）；
//   - SetIfUnchanged 世代与快照相等时按实现默认 TTL 写入（与 Set 同口径）
//     并推进世代，返回 (true, nil)；不相等时是**纯无操作**（不写、不动
//     TTL、不动淘汰顺序），返回 (false, nil)；
//   - 「复查世代 + 写入」必须原子（单锁区间或等价机制）——不存在「复查
//     通过、写入前又被失效」的窗口（LocalCache 参考实现见 setWithTTLIfGen；
//     Redis 面的对位实现见 redisx#303 的 Lua 代数比对回填）。
//
// 与 BatchGetter/PeekGetter/NXSetter/SourceInjector 同款「可选能力接口 +
// 类型断言」哲学——不加入 Cache[T]，不破坏其它后端实现。
type InvalidationGuard[T any] interface {
	// GenerationSnapshot 捕获 key 当前世代快照（回源/L2 读之前调用）。
	GenerationSnapshot(ctx context.Context, key string) (Generation, error)

	// SetIfUnchanged 世代与快照相等时写入（实现默认 TTL，同 Set 口径）；
	// 世代已变返回 false 且不写入（纯无操作）。
	SetIfUnchanged(ctx context.Context, key string, value *T, gen Generation) (bool, error)
}
