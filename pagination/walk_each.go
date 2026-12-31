package pagination

import (
	"context"

	"github.com/oekit/pkg/contextx"
	pkgerrors "github.com/oekit/pkg/errors"
)

// ErrBudgetExceeded 是 WalkEach 的页数预算哨兵（#211）：行走因 budget 上限
// 停止而非自然取完（短页/无进展）。调用方 errors.Is 判定后自行决定加大预算
// 重扫或接受部分结果——被预算截断的行走**不完整**，静默当全量用是消费方的
// 事故（上游生态的无预算全量扫描形态后来自己都要在 doc 里提醒「列表多
// 时每次都是全量扫描」，预算是防失控护栏，不是可选优化）。
//
// 普通 error、不是 BizError（#565）：本包不决定 HTTP 映射，见 walk.go
// 哨兵块注释。
var ErrBudgetExceeded = pkgerrors.New("pagination: 页数预算耗尽（行走未自然结束）")

// ErrNilYielder 是 WalkEach 的 yield 回调为 nil 哨兵（同 ErrNilFetcher 口径）。
// 普通 error、不是 BizError（#565）。
var ErrNilYielder = pkgerrors.New("pagination: yield 不能为 nil")

// WalkEach 按页行走第三方分页 API 的**流式形态**（#211）——与 Walk
// （翻页聚合单源）同族两个入口：
//
//   - Walk：收集全量返回（[]T, error），短页按 pageSize 判定，适合「取
//     全量再处理」；
//   - WalkEach：逐条经 yield 回调流出，返回 false **提前终止整个行走**
//     （不是跳页）——「找到即停」的搜索型消费（按 tag 找 release）不必
//     扫全量；适合大结果集与流式处理。
//
// 语义（三家下游独立实现收敛出的取舍）：
//
//   - ctx 贯穿（#286）：WalkEach 逐页把 ctx 传给 fetch 并在页间做
//     ctx.Err() 检查（与 Walk 同形态）——数千页的长行走拿到取消信号即
//     中止（错误带页码上下文，errors.Is 链路保持），不必等 fetch 内部
//     自行失败或预算耗尽；fetch 闭包把 ctx 继续透传给下游 SDK 的调用
//     即获得页内取消；
//   - 页号从 1 起、逐页递增；fetch(ctx, page) 返回该页条目（回调式而非
//     接口式——消费方的 fetch 都是闭包，捕获各自的 SDK client 与 perPage）；
//   - **短页停止**：空页（len == 0）直接结束；非空首页建立上一页长度
//     基准，此后 len(items) < 上一页长度 即最后一页——不多打一次空页
//     请求；
//   - **伪翻页（无进展）停止**（#285）：第 2 页起与上一页逐值相同
//     （reflect.DeepEqual）即视为列表已到末尾（「忽略 page 参数」的服务器
//     形态，如 Forgejo 15.0.1 的 issue 评论列表——首页即全量，这正是它
//     无法分页的原因）——按末尾收手、返回/流出已收集数据，优于空转到
//     预算耗尽后整体报错丢全部；上一页快照按引用结构深拷贝（#285 逐值
//     拷贝、#318 补齐指针元素形态），fetch 复用底层缓冲（pooled buffer
//     原地覆写）不会造成别名误判；正常等长页序列（内容逐页不同）不误判，
//     无进展收手不算自然结束、不报预算哨兵；
//     ⚠️ 无进展收手走的是**成功路径**且**流出/返回的可能是不完整的半截
//     结果**（#916 契约澄清）：判据只看「两页逐值相同」，诚实消费 page、
//     只是两页内容恰好逐值相同的服务器（同状态批量行、同分钟心跳）同样
//     命中——第 2 页起的条目被静默丢弃。需要告警/区分时用
//     [WalkEachWithOptions] 的 [WalkOptions].OnNoProgress 观测出口；该检测
//     不移除（#285 现场实证了它的价值），取舍显式声明于此；
//   - budget 是页数上限（防失控护栏）：fetch 页数达到 budget 仍未走到
//     短页/无进展时返回 ErrBudgetExceeded。budget <= 0 套用 [MaxWalkPages]
//     默认上限（10000，与 Walk 同口径的硬防呆）——零值/漏配不再等于
//     「无预算」，上游忽略 page 恒返整页时不会永久空转；
//   - **快照隔离**（#985）：与 Walk 同口径，yield 拿到的是 pageSnapshot
//     深拷贝条目而非 fetch 原切片——fetch 复用底层池化缓冲（原地覆写）时，
//     消费方留存的条目不会被下一页覆写；
//   - yield 返回 false 提前终止，返回 nil（主动终止不是错误）；
//   - fetch 返回错误中止行走，错误带页码上下文包装（errors.Is 链路保持）；
//   - 不做并发预取（同 Walk——上游 API 多数按页序有 token/游标依赖）。
//
// fetch/yield 为 nil 返回 ErrNilFetcher / ErrNilYielder。ctx 传 nil 视同
// context.Background()（与仓内「nil ctx 兜底」总则一致）。游标制 API 的
// 行走是另一个域，不在本原语范围。
//
// 页循环与 Walk 共用同一内部内核（walk_kernel.go）：ctx 检查、fetch 错误
// 包装、无进展检测、pageSnapshot 深拷贝、页数上限/预算与终止判定两入口
// 单源，避免 Walk/WalkEach 各自漂移。
//
// 用法：
//
//	var found *Release
//	err := pagination.WalkEach(ctx, 50,
//	    func(ctx context.Context, page int) ([]*Release, error) {
//	        return client.ListReleases(ctx, page, 100)
//	    },
//	    func(r *Release) bool {
//	        if hasTag(r, want) {
//	            found = r
//	            return false // 找到即停
//	        }
//	        return true
//	    },
//	)
func WalkEach[T any](ctx context.Context, budget int, fetch func(ctx context.Context, page int) ([]T, error), yield func(T) bool) error {
	return WalkEachWithOptions(ctx, budget, fetch, yield, WalkOptions{})
}

// WalkEachWithOptions 与 [WalkEach] 同语义，另经 opts 暴露可选的观测出口
// （#916）：无进展收手时回调 opts.OnNoProgress（见 [WalkOptions]）。opts 取
// 零值即与 WalkEach 逐字节一致。
func WalkEachWithOptions[T any](ctx context.Context, budget int, fetch func(ctx context.Context, page int) ([]T, error), yield func(T) bool, opts WalkOptions) error {
	ctx = contextx.OrBackground(ctx) // nil ctx 兜底单源（#529 收割，原为内联形态）
	if fetch == nil {
		return ErrNilFetcher
	}
	if yield == nil {
		return ErrNilYielder
	}
	// budget <= 0（零值/漏配/负数）套用 MaxWalkPages 默认上限（#565）：
	// 此前 budget<=0 表示「无预算」，上游忽略 page 恒返整页时永久空转；
	// 与 Walk 的 10000 页硬防呆同口径，零值不再是无保护状态。
	if budget <= 0 {
		budget = MaxWalkPages
	}

	return walkPages(pageWalkConfig[T]{
		ctx:          ctx,
		op:           "WalkEach",
		pageSize:     0, // 未知页长：按上一页长度/空页判定末页（见 WalkEach 文档）
		maxPages:     budget,
		fetch:        fetch,
		onNoProgress: opts.OnNoProgress,
		visit: func(_ int, _, snap []T) bool {
			// 快照（#985）：与 Walk 的 #285/#318 同口径——流出的是 pageSnapshot
			// 深拷贝条目而非 fetch 原切片，池化 fetch 原地覆写不会改到 yield
			// 已交给调用方留存的条目。
			for _, item := range snap {
				if !yield(item) {
					return true // 调用方主动终止
				}
			}
			return false
		},
		exhausted: func() error {
			return pkgerrors.Wrap(ErrBudgetExceeded, "pagination.WalkEach", "budget", budget)
		},
	})
}
