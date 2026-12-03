package cachetest

// 本文件是 2026-12-02 第七轮审计·数据族 Lane-2 条目 6 的「回填 vs 写后失效」
// 竞态场景（契约第 11 场景 backfill_vs_write_invalidation）：把两档**实现级**
// 回归（pkg#200 世代守卫 / redisx#303 Lua 代数比对）升格为**跨实现仲裁**——
// 仲裁权归套件，实现级回归（pkg/cache/invalidation_race_test.go、redisx/cache/
// backfill_race_test.go）降为补充。
//
// 形态裁决（此前「工厂签名无法注入 Source 执行中失效钩子」的裁决被本文件证伪）：
// 套件自持 source 与 factory 两方——**先造 wrapper source**（首调时触发钩子槽），
// **factory 返回被测实例之后**再把槽回填为对该实例的失效动作（两段式：源先建、
// 实例后建、动作最后回填——redisx/cache/backfill_race_test.go:24-36 的 var cc
// 形态即此）。工厂签名
// func(t, source) CacheAside[T] 无需任何改动：钩子回填点落在 factory 返回之后、
// 首次 GetOrLoad 之前，Source 首次被调时钩子必然在场。
//
// 交错是**确定性**的：失效动作在 Source 的同一次调用内同步发生（无 sleep、
// 无 channel 时序），-race 下稳定。钩子动作的错误被记录下来、由场景在
// GetOrLoad 返回后统一断言（不在回源回调里 t.Fatal——回调可能不在测程上）。

import (
	"context"
	"testing"

	"github.com/oekit/pkg/cache"
)

// invalidationHook 是「Source 执行中做写后失效」的钩子槽：wrapper source
// 首次被调用时触发；场景在 factory 返回被测实例后回填动作。回填之前槽恒为
// no-op——构造期即使触发 source 也不 nil 解引用。
type invalidationHook struct {
	// fire 是回填的失效动作（Del/Set 等，作用于被测实例）。
	fire func() error
	// err 记录动作失败（回源回调内不 t.Fatal，回源后统一断言）。
	err error
}

// trigger 执行钩子动作并记录首个错误。
func (h *invalidationHook) trigger() {
	if h == nil || h.fire == nil {
		return
	}
	if err := h.fire(); err != nil && h.err == nil {
		h.err = err
	}
}

// raceSource 是「首调触发钩子槽」的 wrapper source（场景 11 的回源函数）：
// 首次被调先记录本次 ctx/key、触发钩子（写后失效动作因此**落在 Source 执行中**），
// 再返回 first；其后每次返回 later。first/later 为 nil 表示 (nil, nil)
// （数据不存在 → null marker 路径）。
//
// 钩子动作失败时以回源错误浮出（正常路径 err 恒 nil）：失效动作没做成 ⇒
// 本次交错无意义，让场景立刻红，而不是拿一个假交错去断言。
type raceSource[T any] struct {
	hook  *invalidationHook
	first *T
	later *T

	calls int
	ctx   context.Context // 首次回源收到的 ctx（钩子动作的执行上下文）
	key   string          // 首次回源收到的 key（钩子动作的目标键）
}

func (s *raceSource[T]) source(ctx context.Context, key string) (*T, error) {
	s.calls++
	if s.calls == 1 {
		s.ctx, s.key = ctx, key
		s.hook.trigger()
		return s.first, s.hook.err
	}
	return s.later, s.hook.err
}

// runBackfillVsWriteInvalidation 场景 11：回填 vs 写后失效（并发竞态条款的
// 跨实现仲裁，pkg/cache/interface.go「回填 vs 写后失效」段；2026-12-02 第七轮
// 审计·数据族 Lane-2 条目 6）。
//
// 契约：GetOrLoad 在 Source 执行期间，同 key 被并发 Del/覆盖写（写后失效
// 纪律）时，回填**不得**把失效前取到的旧值灌回缓存——旧值照常返回给发起读的
// 调用方（回填 best-effort 不改返回契约），但缓存里不得出现它。
//
// 四个嵌套子场景（第 4 个是负向控制，钉住守卫不误伤正常回填）：
//
//	del_during_source           Del 落在 Source 执行中 ⇒ 旧值不复活，下次读重新回源
//	set_during_source           覆盖写落在 Source 执行中 ⇒ 显式写入的新值不被旧值覆盖
//	null_marker_during_source   Source 返回 (nil,nil) 期间被失效 ⇒ 脏 null marker 不回填
//	no_invalidation_control     Source 期间无写 ⇒ 回填照常生效（守卫不误伤）
func runBackfillVsWriteInvalidation[T any](t *testing.T, c Contract[T], factory func(t *testing.T, source cache.SourceFunc[T]) cache.CacheAside[T]) {
	t.Helper()

	t.Run("del_during_source", func(t *testing.T) { runInvalidationDel(t, c, factory) })
	t.Run("set_during_source", func(t *testing.T) { runInvalidationSet(t, c, factory) })
	t.Run("null_marker_during_source", func(t *testing.T) { runInvalidationNullMarker(t, c, factory) })
	t.Run("no_invalidation_control", func(t *testing.T) { runInvalidationControl(t, c, factory) })
}

// runInvalidationDel 子场景 11.1：Del 落在 Source 执行中（写后失效的原形态，
// 此时键本就不存在、DEL 对值面是 no-op——失效必须留下世代/代数痕迹才挡得住
// 在途回填）。
func runInvalidationDel[T any](t *testing.T, c Contract[T], factory func(t *testing.T, source cache.SourceFunc[T]) cache.CacheAside[T]) {
	t.Helper()
	const key = "cachetest-iv-del"
	stale, fresh := c.NewValue(0), c.NewValue(1) // stale：失效前取到的旧值；fresh：失效后重查的新值
	hook := &invalidationHook{}
	src := &raceSource[T]{hook: hook, first: stale, later: fresh}

	// 两段式：阶段一由 factory 返回被测实例，阶段二把钩子回填为**对该实例**
	// 的失效动作——钩子必然在首次 GetOrLoad 之前就位。源函数与钩子槽全程
	// 自持在套件手里（此前「工厂签名无法注入 Source 执行中失效钩子」的裁决
	// 正是被这一形态证伪）。
	cc := factory(t, src.source)
	hook.fire = func() error { return cc.Del(src.ctx, src.key) }
	ctx := context.Background()

	got, err := cc.GetOrLoad(ctx, key)
	// 失效动作失败优先报（回源错误正是它浮出来的，消息要点名动作本身）。
	if hook.err != nil {
		t.Fatalf("Source 执行中的 Del（写后失效）失败: %v", hook.err)
	}
	if err != nil {
		t.Fatalf("GetOrLoad: %v", err)
	}
	if !c.Equal(got, stale) {
		t.Fatalf("在途回源应把 Source 取到的值原样返回给发起方（回填 best-effort 不改返回契约），got %+v", got)
	}
	if src.calls != 1 {
		t.Fatalf("首次 GetOrLoad 应回源恰 1 次，got %d", src.calls)
	}

	// 关键断言：Source 返回的旧值不得在失效之后出现在缓存——Get 命中即失败。
	if g, e := cc.Get(ctx, key); e != nil {
		t.Fatalf("Get after invalidation: %v", e)
	} else if g != nil {
		t.Fatalf("Del 写后失效被在途回源击穿：旧值在失效之后复活于缓存（Get 命中 %+v）", g)
	}

	// 下一次读必须重新回源拿新值（旧值不回填 ⇒ Source 第二次被调）。
	g2, err := cc.GetOrLoad(ctx, key)
	if err != nil {
		t.Fatalf("GetOrLoad after invalidation: %v", err)
	}
	if !c.Equal(g2, fresh) {
		t.Fatalf("失效后的下一次读应重新回源拿到新值，got %+v", g2)
	}
	if src.calls != 2 {
		t.Fatalf("旧值不得回填 ⇒ 应回源 2 次，got %d", src.calls)
	}
}

// runInvalidationSet 子场景 11.2：覆盖写（Set）落在 Source 执行中——同样推进
// 世代/代数，在途回源的旧值不得覆盖显式写入的新值。
func runInvalidationSet[T any](t *testing.T, c Contract[T], factory func(t *testing.T, source cache.SourceFunc[T]) cache.CacheAside[T]) {
	t.Helper()
	const key = "cachetest-iv-set"
	stale, fresh := c.NewValue(0), c.NewValue(1) // stale：在途回源产物；fresh：Source 期间被显式写入的新值
	hook := &invalidationHook{}
	src := &raceSource[T]{hook: hook, first: stale, later: stale}

	cc := factory(t, src.source)
	hook.fire = func() error { return cc.Set(src.ctx, src.key, fresh) }
	ctx := context.Background()

	got, err := cc.GetOrLoad(ctx, key)
	// 失效动作失败优先报（回源错误正是它浮出来的，消息要点名动作本身）。
	if hook.err != nil {
		t.Fatalf("Source 执行中的 Set（覆盖写）失败: %v", hook.err)
	}
	if err != nil {
		t.Fatalf("GetOrLoad: %v", err)
	}
	if !c.Equal(got, stale) {
		t.Fatalf("在途回源应把 Source 取到的值原样返回给发起方，got %+v", got)
	}

	// 关键断言：Source 返回的旧值不得覆盖 Source 期间写入的新值。
	if g, e := cc.Get(ctx, key); e != nil {
		t.Fatalf("Get after overwrite: %v", e)
	} else if g == nil || !c.Equal(g, fresh) {
		t.Fatalf("Source 执行中的覆盖写被在途回源旧值击穿：显式写入的新值不见了，got %+v", g)
	}

	// 显式写入在场 ⇒ 下一次读命中缓存、不再回源（守卫只放弃回填，不误伤命中）。
	g2, err := cc.GetOrLoad(ctx, key)
	if err != nil {
		t.Fatalf("GetOrLoad second: %v", err)
	}
	if !c.Equal(g2, fresh) {
		t.Fatalf("下一次读应命中显式写入的新值，got %+v", g2)
	}
	if src.calls != 1 {
		t.Fatalf("显式写入在场 ⇒ 不应再次回源，got %d 次", src.calls)
	}
}

// runInvalidationNullMarker 子场景 11.3：null marker 路径——Source 返回
// (nil, nil)（数据不存在）期间该 key 被 Del，回填的 null marker 同样受
// 世代/代数复查约束：失效后的脏 marker 不得落缓存（否则下一次读被防穿透
// 短路挡在 NullTTL 窗口外，「数据已出现」却拿不到）。
func runInvalidationNullMarker[T any](t *testing.T, c Contract[T], factory func(t *testing.T, source cache.SourceFunc[T]) cache.CacheAside[T]) {
	t.Helper()
	const key = "cachetest-iv-null"
	real := c.NewValue(1) // 失效后重查：数据出现了
	hook := &invalidationHook{}
	src := &raceSource[T]{hook: hook, first: nil, later: real} // 首查：数据不存在

	cc := factory(t, src.source)
	hook.fire = func() error { return cc.Del(src.ctx, src.key) }
	ctx := context.Background()

	got, err := cc.GetOrLoad(ctx, key)
	// 失效动作失败优先报（回源错误正是它浮出来的，消息要点名动作本身）。
	if hook.err != nil {
		t.Fatalf("Source 执行中的 Del（写后失效）失败: %v", hook.err)
	}
	if err != nil {
		t.Fatalf("首查无真值应无错误，got %v", err)
	}
	if got != nil {
		t.Fatalf("首查 Source 返回 (nil, nil) ⇒ GetOrLoad 应返回 nil，got %+v", got)
	}
	if src.calls != 1 {
		t.Fatalf("首次 GetOrLoad 应回源恰 1 次，got %d", src.calls)
	}

	// 关键断言：失效之后不得回填 null marker——marker 在场时下一次读直接
	// 短路返回 (nil, nil)、不再回源，表现为 source 计数不增长。
	g2, err := cc.GetOrLoad(ctx, key)
	if err != nil {
		t.Fatalf("GetOrLoad after invalidation: %v", err)
	}
	if !c.Equal(g2, real) {
		t.Fatalf("失效后的下一次读应回源拿到新值，got %+v", g2)
	}
	if src.calls != 2 {
		t.Fatalf("失效后的 null marker 不得回填 ⇒ 应回源 2 次（脏 marker 会把下一次读挡在 NullTTL 窗口外），got %d", src.calls)
	}
}

// runInvalidationControl 子场景 11.4（负向控制）：Source 执行期间无任何写——
// 回填必须照常落缓存。守卫的误伤方向必须钉死：放弃回填是安全的，但「全放弃」
// 等于缓存失效。
func runInvalidationControl[T any](t *testing.T, c Contract[T], factory func(t *testing.T, source cache.SourceFunc[T]) cache.CacheAside[T]) {
	t.Helper()
	const key = "cachetest-iv-control"
	v0 := c.NewValue(0)
	var calls int
	cc := factory(t, func(context.Context, string) (*T, error) {
		calls++
		return v0, nil
	})
	ctx := context.Background()

	got, err := cc.GetOrLoad(ctx, key)
	if err != nil {
		t.Fatalf("GetOrLoad: %v", err)
	}
	if !c.Equal(got, v0) {
		t.Fatalf("GetOrLoad 应返回 source 值，got %+v", got)
	}

	// 关键断言：无失效交错时回填照常生效。
	if g, e := cc.Get(ctx, key); e != nil {
		t.Fatalf("Get after backfill: %v", e)
	} else if g == nil || !c.Equal(g, v0) {
		t.Fatalf("Source 期间无写时回填必须落缓存（守卫不得误伤正常路径），got %+v", g)
	}

	g2, err := cc.GetOrLoad(ctx, key)
	if err != nil {
		t.Fatalf("GetOrLoad second: %v", err)
	}
	if !c.Equal(g2, v0) {
		t.Fatalf("第二次应命中回填值，got %+v", g2)
	}
	if calls != 1 {
		t.Fatalf("命中缓存不应回源：source 计数应仍为 1，got %d", calls)
	}
}
