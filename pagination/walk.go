package pagination

import (
	"context"

	"github.com/oekit/pkg/contextx"
	pkgerrors "github.com/oekit/pkg/errors"
)

// MaxWalkPages 单次 Walk 的页数上限：按最小可用页长 1 计也远超真实 API 的
// 数据量，唯一目的是把「上游恒返整页」这类契约违例从死循环变成明确报错。
const MaxWalkPages = 10000

var (
	// 哨兵只承载 errors.Is 身份，一律用普通 error（#565）：pagination 是
	// 底层库，不替 delivery 层决定 HTTP 映射。此前五个哨兵全用
	// NewBizError(1, ...)，被 middleware 的 defaultStatusMapper 统一落成
	// HTTP 400——「上游分页契约损坏」「调用方编程错误」「预算耗尽」三种
	// 语义完全不同的错误共享同一 wire code，监控记成 4xx 不告警，客户端
	// 被引导去改请求。对外状态码由 delivery 层按场景包装（上游违约 →
	// 5xx/502、调用方参数 → 4xx）。

	// ErrBadPageSize pageSize 非法（<=0）。
	ErrBadPageSize = pkgerrors.New("pagination: pageSize 必须为正数")
	// ErrNilFetcher fetch 回调为 nil。
	ErrNilFetcher = pkgerrors.New("pagination: fetch 不能为 nil")
	// ErrTooManyPages 页数超出 MaxWalkPages——上游违反短页契约（越界页恒返
	// **内容不同**的整页）或数据量真的越界，两者都需要人来看。「恒返同一批
	// 整页」的伪翻页形态由无进展检测收口（#285，返回已收集数据不报错；
	// 该收手走成功路径且可能不完整，#916 起可经 WalkWithOptions 的
	// OnNoProgress 观测，见 Walk 文档）。
	ErrTooManyPages = pkgerrors.New("pagination: 页数超出上限（疑似上游恒返整页）")
)

// Walk 翻页聚合单源：以固定 pageSize 从第 1 页起逐页调 fetch，把全部元素
// 按页序拼接返回。终止条件有三：
//
//   - **短页即末页**——某页返回的元素数少于 pageSize（含 0）即为最后一页，
//     此后不再请求；
//
//   - **伪翻页（无进展）即末尾**（#285）：第 2 页起与上一页逐值相同
//     （reflect.DeepEqual）——「忽略 page 参数」的服务器（实测 Forgejo
//     15.0.1 的 issue 评论列表）每页返回同一批全量数据，长度判定对它与
//     正常等长页序列不可区分，唯一可靠信号是逐值相同。此时视为列表已到
//     末尾，返回已收集数据（首页即全量，部分数据优于空转到 MaxWalkPages
//     报错丢全部）；「忽略 page 但遵守 limit」的形态会截断到首页，doc
//     显式声明该取舍。上一页快照与已收集条目均按引用结构深拷贝（#285
//     逐值拷贝、#318 补齐指针元素形态），fetch 复用底层缓冲原地覆写不会
//     造成别名误判、也不会把已收集数据覆写成下一页的内容。
//
//     ⚠️ **无进展收手返回的可能是半截结果**（#916 契约澄清）：判据只看「两页
//     逐值相同」，区分不了「忽略 page 的病理性服务器」（收手即全量）与
//     「诚实消费 page 参数、只是两页内容恰好逐值相同」的服务器（批量导入的
//     同状态行、同分钟的心跳记录——第 2 页起的数据被丢弃）。后者在返回值上
//     与自然取完不可区分（已收集数据 + nil 错误）。需要告警/区分时用
//     [WalkWithOptions] 的 [WalkOptions].OnNoProgress 观测出口；逐值相同的
//     分页不能靠本函数取全量。该检测不移除（#285 现场实证了它的价值），
//     取舍显式声明于此。正常等长页序列（内容逐页不同）不误判。
//
// 契约（fetch 一侧）：
//   - page 从 1 计数，fetch 自行把页码与页长翻译成具体 API 的查询参数；
//   - fetch 必须**诚实短页**：末页返回实际条数而非凑满 pageSize。上游 API
//     若在越界页恒返**内容不同**的整页（数据量真的越界或变体契约违例），
//     短页与无进展判定都不满足，将撞 MaxWalkPages 上限返回 ErrTooManyPages
//     ——这是防呆，不是功能；
//   - 任何一页 fetch 失败立即返回该页错误（带页码上下文），已聚合的部分
//     不返回——**错误路径**要么拿到全量要么拿到错误，没有半截结果。
//     「无进展收手」走的是**成功路径**（返回已收集数据，可能不完整，见上
//     一条 #916 说明）——两类终止不要混为一谈；
//   - 逐页做 ctx 取消检查，长翻页调用方传值即可获得取消语义。ctx 传 nil
//     视同 context.Background()（与 WalkEach 同口径，#554）。
//
// 不做并发预取：上游 API 多数按页序有 token/游标依赖，收益不值得复杂度。
// 此前 zentao-mini 的 client_* 五个「翻页直到 len<pageSize」循环各写一份
// （页长 100/200/500 各异），下沉为一份原语（上游 zentao-mini#22）。
func Walk[T any](ctx context.Context, pageSize int, fetch func(ctx context.Context, page int) ([]T, error)) ([]T, error) {
	return WalkWithOptions(ctx, pageSize, fetch, WalkOptions{})
}

// WalkOptions 是 [WalkWithOptions] / [WalkEachWithOptions] 的可选观测配置
// （#916）。零值 = 与 [Walk] / [WalkEach] 行为逐字节一致（不观测）。
type WalkOptions struct {
	// OnNoProgress 在「无进展收手」命中时被调用（#916 观测出口）：第 2 页起
	// 某页与上一页逐值相同（reflect.DeepEqual），按 #285 伪翻页检测视为列表
	// 已到末尾时触发。参数是触发判定的页码（该重复页不拼接、不再请求后续页）。
	//
	// 为什么需要它：无进展收手返回的**可能是半截结果**——对忽略 page 参数的
	// 服务器它是首页全量，对「诚实消费 page、只是两页内容恰好逐值相同」的
	// 服务器它是第 2 页起的数据被丢弃。两者在返回值上同为「已收集数据 +
	// nil 错误」，消费方靠本回调至少能告警/记录这次可能不完整的终止。
	// nil = 不观测（零值与 Walk / WalkEach 一致）。
	OnNoProgress func(page int)
}

// WalkWithOptions 与 [Walk] 同语义，另经 opts 暴露可选的观测出口（#916）：
// 无进展收手时回调 opts.OnNoProgress（见 [WalkOptions]）。opts 取零值即
// 与 Walk 逐字节一致。
func WalkWithOptions[T any](ctx context.Context, pageSize int, fetch func(ctx context.Context, page int) ([]T, error), opts WalkOptions) ([]T, error) {
	ctx = contextx.OrBackground(ctx) // nil ctx 兜底单源（#529 收割 wave 漏网补齐，#554）——循环体首行裸 ctx.Err() 对 nil 接口即 panic
	if pageSize <= 0 {
		return nil, ErrBadPageSize
	}
	if fetch == nil {
		return nil, ErrNilFetcher
	}

	var all []T
	err := walkPages(pageWalkConfig[T]{
		ctx:          ctx,
		op:           "Walk",
		pageSize:     pageSize,
		maxPages:     MaxWalkPages,
		fetch:        fetch,
		onNoProgress: opts.OnNoProgress,
		wrapFetch: func(err error, page int) error {
			return pkgerrors.Wrap(err, "pagination.Walk fetch", "page", page, "page_size", pageSize)
		},
		visit: func(_ int, items, snap []T) bool {
			// 快照（#285/#318）：与 fetch 缓冲脱钩——聚合条目与上一页基准都
			// 必须独立于 fetch 的切片，池化 fetch 原地覆写时浅拷贝会让
			// 「已收集数据」变成下一页的内容（页 1 槽位、页 2 内容）。
			if len(items) > 0 {
				all = append(all, snap...)
			}
			return false
		},
		exhausted: func() error {
			return pkgerrors.Wrap(ErrTooManyPages, "pagination.Walk", "pages", MaxWalkPages, "page_size", pageSize)
		},
	})
	if err != nil {
		return nil, err
	}
	return all, nil
}
