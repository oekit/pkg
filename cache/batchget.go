package cache

import "context"

// MGetExOrMGet 批量能力探测降级读的单源：依次探测 BatchGetter →
// BatchHitGetter → 逐键 GetExOrGet，统一返回「键在场 = 命中」的
// map[string]*T（命中 nil 真值条目同样在场，值为 nil；缺席键不在 map 中）。
//
// 与 GetExOrGet（单键面能力探测单源）对位：批量能力探测此前在
// SingleFlightCache 的 MGet/MGetEx 降级分支、data/twolevel 的 L1 MGet 与
// remoteMGet、data/cached 的 GetByIDs 各手写一份（pkg#839 设计评审）。
// 收敛为一份后，nil 真值命中/缺席口径再演进时只需改一处。
//
// 探测顺序与语义：
//
//   - BatchGetter：直接委托 MGet（契约：map 只含命中真值键，键在场即命中、
//     值可能为 nil）；
//   - BatchHitGetter：委托 MGetEx 后按 Hit 过滤为键在场 map（Hit=true 的
//     nil Value 保键到场）；
//   - 逐键 GetExOrGet（PeekGetter → HitGetter → Get）：按 hit 决定是否入 map。
//
// 纯读：不回源、不回填、不产生 null marker；后端返回错误时原样上抛。
func MGetExOrMGet[T any](ctx context.Context, c Cache[T], keys ...string) (map[string]*T, error) {
	if bg, ok := c.(BatchGetter[T]); ok {
		return bg.MGet(ctx, keys...)
	}
	if bhg, ok := c.(BatchHitGetter[T]); ok {
		entries, err := bhg.MGetEx(ctx, keys...)
		if err != nil {
			return nil, err
		}
		out := make(map[string]*T, len(entries))
		for key, entry := range entries {
			if entry.Hit {
				out[key] = entry.Value
			}
		}
		return out, nil
	}
	out := make(map[string]*T, len(keys))
	for _, key := range keys {
		v, hit, err := GetExOrGet(ctx, c, key)
		if err != nil {
			return nil, err
		}
		if hit {
			out[key] = v
		}
	}
	return out, nil
}
