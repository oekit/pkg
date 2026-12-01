package cache

import "context"

// GetExOrGet 能力探测降级读的单源：依次探测 PeekGetter → HitGetter → Get，
// 统一返回 (值, 是否命中真值条目, err)。
//
// 「断言能力接口 → 命中判定，否则退 Get 且 v != nil 才算命中」这一形状此前
// 在 SingleFlightCache.peek、data/cached 的 getQueryHit、data/twolevel 的批量
// 降级读三处各手写一份，退化口径靠注释各自论证（#203/#253/data#123）——
// 收敛为一份后，nil-真值语义再演进时只需改一处（2026-12-01 数据族审计
// 条目 3）。PeekGetter 优先：命中行为与 Get 一致（含顺序提升与 CloneOnRead），
// 差异仅在过期条目不删除（留待后续 Get 自清）；探测不到任何能力接口时
// 退化路径与三处历史实现逐字一致。
//
// 消费方（含 data 侧两仓）随各自地板波迁移。
func GetExOrGet[T any](ctx context.Context, c Cache[T], key string) (*T, bool, error) {
	if pg, ok := c.(PeekGetter[T]); ok {
		return pg.Peek(ctx, key)
	}
	if hg, ok := c.(HitGetter[T]); ok {
		return hg.GetEx(ctx, key)
	}
	v, err := c.Get(ctx, key)
	if err != nil {
		return nil, false, err
	}
	return v, v != nil, nil
}
