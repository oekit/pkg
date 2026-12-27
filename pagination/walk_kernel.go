package pagination

import (
	"context"
	"reflect"

	pkgerrors "github.com/oekit/pkg/errors"
)

// pageWalkConfig 是两个公开行走入口（Walk / WalkEach）共用的内部翻页内核
// 配置。两入口只保留各自的「入参校验 + 结果处置」薄皮，页循环里的
// ctx 检查、fetch 错误包装、无进展检测（reflect.DeepEqual）、页快照深拷贝
// （pageSnapshot）、页数上限/预算与短页终止全部收敛在 walkPages 一处——
// 此前两份循环各自演化（WalkEach 的短页/预算/上下文口径与 Walk 平行）。
type pageWalkConfig[T any] struct {
	ctx      context.Context
	op       string // 错误包装前缀：「Walk」/「WalkEach」
	pageSize int    // >0：Walk 的已知页长；<=0：未知页长（WalkEach，按上一页长度判定短页）
	maxPages int    // 循环页数上限（Walk=MaxWalkPages；WalkEach=budget，<=0 已归一）
	fetch    func(ctx context.Context, page int) ([]T, error)
	// wrapFetch 是 fetch 错误的入口专属包装（Walk 额外携带 page_size）。
	wrapFetch func(err error, page int) error
	// visit 在无进展检测之后、短页判定/页快照推进之前被调用；返回 true
	// 表示访问方主动终止（WalkEach 的 yield 返回 false）。
	visit func(page int, items, snap []T) bool
	// onNoProgress 在「无进展收手」（伪翻页检测命中：第 2 页起与上一页逐值
	// 相同）时被调用，参数是触发判定的页码（#916 观测出口；nil = 不观测）。
	onNoProgress func(page int)
	// exhausted 在循环跑满 maxPages 仍未自然终止时构造入口专属哨兵错误
	// （Walk=ErrTooManyPages；WalkEach=ErrBudgetExceeded）。
	exhausted func() error
}

// walkPages 共享翻页内核。返回 nil 表示自然结束（短页/无进展）或访问方
// 主动终止；返回非 nil 表示 ctx 取消、fetch 失败或页数上限/预算耗尽。
//
// 语义顺序（两份入口此前逐条一致，此处单源固定）：
//  1. 每页先做 ctx 取消检查（带入口前缀与页码上下文）；
//  2. fetch 该页，失败带入口前缀与页码上下文（errors.Is 链路保持）；
//  3. 第 2 页起与上一页快照逐值比较（reflect.DeepEqual），相同即伪翻页
//     （无进展）按列表末尾收手——返回 nil，且重复页不交给 visit；收手前
//     若配置了 onNoProgress（#916 观测出口）即回调触发页码；
//  4. 快照：pageSnapshot 深拷贝，与 fetch 缓冲彻底脱钩（池化缓冲原地覆写
//     不会造成别名误判，已收集数据也不会被下一页覆写）；
//  5. visit 访问该页（Walk 聚合快照；WalkEach 逐条 yield，false 即终止）；
//  6. 短页终止：已知页长（Walk）时 len(items) < pageSize；未知页长
//     （WalkEach）时 len(items)==0 或 len(items) < 上一页长度；
//  7. 更新上一页快照（作为下一页无进展比较基准）。
func walkPages[T any](cfg pageWalkConfig[T]) error {
	var prev []T
	prevLen := -1
	for page := 1; page <= cfg.maxPages; page++ {
		if err := cfg.ctx.Err(); err != nil {
			return pkgerrors.Wrap(err, "pagination."+cfg.op+" ctx", "page", page)
		}
		items, err := cfg.fetch(cfg.ctx, page)
		if err != nil {
			if cfg.wrapFetch != nil {
				return cfg.wrapFetch(err, page)
			}
			return pkgerrors.Wrap(err, "pagination."+cfg.op+" fetch", "page", page)
		}
		// 伪翻页（无进展）检测（#285）：同页重复 = 列表已到尾；重复页不再
		// 访问/拼接（不产出重复条目）。prev 是深拷贝快照，池化 fetch 原地
		// 覆写也不会让比较恒真。
		if page > 1 && reflect.DeepEqual(items, prev) {
			// #916：收手是「成功路径 + 可能不完整的已收集数据」——给可选的
			// 观测出口一个回调（消费方据此告警），随后按 nil 结束（既有语义）。
			if cfg.onNoProgress != nil {
				cfg.onNoProgress(page)
			}
			return nil
		}
		snap := pageSnapshot(items)
		if cfg.visit != nil && cfg.visit(page, items, snap) {
			return nil
		}
		if cfg.pageSize > 0 {
			// 短页即末页（已知页长）：某页条数少于 pageSize（含 0）即最后一页。
			if len(items) < cfg.pageSize {
				return nil
			}
		} else {
			// 未知页长（WalkEach）：首页长度建立上一页基准；空页直接结束，
			// 非末页不可能凭空变长，后续页短于上一页即末页。
			if len(items) == 0 || (prevLen >= 0 && len(items) < prevLen) {
				return nil
			}
			prevLen = len(items)
		}
		prev = snap
	}
	return cfg.exhausted()
}
