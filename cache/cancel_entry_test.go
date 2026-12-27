package cache

// GetOrLoad 家族的入口取消纪律（#915）：调用方 ctx 在进入时已取消/已超时
// ⇒ 入口直接返回 ctx.Err()——不查缓存、不计读数、不进 flight、不拉起新的
// 回源（对齐同包 Checker.Check 的「已取消的调用方在入口直接返回」）。
// 修前读路径不看 ctx.Err()，已取消的调用方会成为 flight leader 触发 Source
// 且返回成功值（客户端断开/超时后的请求仍打满一次回源）。

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// getOrLoader 两个被测实现共同具备的入口（LocalCache / SingleFlightCache）。
type getOrLoader interface {
	GetOrLoad(ctx context.Context, key string) (*int, error)
}

// cancelAside 非 noMissLoader / 非 PeekGetter / 非 HitGetter 的最小
// CacheAside[int] 实现：SingleFlightCache 的入口取消检查不应依赖内层能力
// （内层不支持 noMiss 时退回 inner.GetOrLoad——这里计数证明它没被走到）。
type cancelAside struct {
	calls *atomic.Int64
}

func (p *cancelAside) Get(context.Context, string) (*int, error)                     { return nil, nil }
func (p *cancelAside) Set(context.Context, string, *int) error                       { return nil }
func (p *cancelAside) SetWithTTL(context.Context, string, *int, time.Duration) error { return nil }
func (p *cancelAside) Del(context.Context, string) error                             { return nil }
func (p *cancelAside) DelBatch(context.Context, ...string) error                     { return nil }
func (p *cancelAside) Exists(context.Context, string) (bool, error)                  { return false, nil }
func (p *cancelAside) GetOrLoad(context.Context, string) (*int, error) {
	p.calls.Add(1)
	return ptr(9), nil
}
func (p *cancelAside) Refresh(context.Context, string) (*int, error) { return ptr(9), nil }

// canceledCtx 返回一个已取消的 ctx（context.Canceled）。
func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// expiredCtx 返回一个已过期的 deadline ctx（context.DeadlineExceeded）。
func expiredCtx() context.Context {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	_ = cancel
	return ctx
}

// newCancelLocal 构造 LocalCache[int]：Source 计数并返回成功值 7（issue
// #915 的复现形态：修前 Source 被调且返回成功值）；seed=true 时预热缓存。
func newCancelLocal(t *testing.T, calls *atomic.Int64, seed bool) *LocalCache[int] {
	t.Helper()
	c := NewLocalCache(LocalConfig[int]{
		TTL: time.Minute,
		Source: func(context.Context, string) (*int, error) {
			calls.Add(1)
			return ptr(7), nil
		},
	})
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	if seed {
		if err := c.Set(context.Background(), "k", ptr(7)); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	return c
}

// TestGetOrLoadCanceledCtxDoesNotTriggerSource 表驱动：已取消/已超时的调用方
// 在两路实现（LocalCache 直连、SingleFlightCache 包装）、冷缓存与预热缓存、
// 全部 GetOrLoad 变体与 Refresh 上都不触发回源，返回 ctx.Err()。
func TestGetOrLoadCanceledCtxDoesNotTriggerSource(t *testing.T) {
	tests := []struct {
		name    string
		ctx     context.Context
		wantErr error
		cold    bool // true=空缓存（修前会触发 Source）；false=预热缓存（入口检查也不读它）
		build   func(t *testing.T, lc *LocalCache[int], sf *SingleFlightCache[int], calls *atomic.Int64) getOrLoader
	}{
		{
			name:    "LocalCache.GetOrLoad（冷缓存）",
			ctx:     canceledCtx(),
			wantErr: context.Canceled,
			cold:    true,
			build: func(_ *testing.T, lc *LocalCache[int], _ *SingleFlightCache[int], _ *atomic.Int64) getOrLoader {
				return lc
			},
		},
		{
			name:    "LocalCache.GetOrLoad（预热缓存：入口检查也返回 ctx.Err）",
			ctx:     canceledCtx(),
			wantErr: context.Canceled,
			cold:    false,
			build: func(_ *testing.T, lc *LocalCache[int], _ *SingleFlightCache[int], _ *atomic.Int64) getOrLoader {
				return lc
			},
		},
		{
			name:    "LocalCache.GetOrLoad（已过期 deadline）",
			ctx:     expiredCtx(),
			wantErr: context.DeadlineExceeded,
			cold:    true,
			build: func(_ *testing.T, lc *LocalCache[int], _ *SingleFlightCache[int], _ *atomic.Int64) getOrLoader {
				return lc
			},
		},
		{
			name:    "SingleFlightCache.GetOrLoad（包装 LocalCache，冷缓存）",
			ctx:     canceledCtx(),
			wantErr: context.Canceled,
			cold:    true,
			build: func(_ *testing.T, _ *LocalCache[int], sf *SingleFlightCache[int], _ *atomic.Int64) getOrLoader {
				return sf
			},
		},
		{
			name:    "SingleFlightCache.GetOrLoad（包装 LocalCache，预热缓存）",
			ctx:     canceledCtx(),
			wantErr: context.Canceled,
			cold:    false,
			build: func(_ *testing.T, _ *LocalCache[int], sf *SingleFlightCache[int], _ *atomic.Int64) getOrLoader {
				return sf
			},
		},
		{
			name:    "SingleFlightCache.GetOrLoad（包装自定义内层：不依赖 noMiss 能力）",
			ctx:     canceledCtx(),
			wantErr: context.Canceled,
			cold:    true,
			build: func(_ *testing.T, _ *LocalCache[int], _ *SingleFlightCache[int], calls *atomic.Int64) getOrLoader {
				return NewSingleFlightCache(&cancelAside{calls: calls})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int64
			lc := newCancelLocal(t, &calls, !tt.cold)
			sf := NewSingleFlightCache[int](lc)
			t.Cleanup(func() { _ = sf.Close(context.Background()) })

			loader := tt.build(t, lc, sf, &calls)
			got, err := loader.GetOrLoad(tt.ctx, "k")
			if got != nil {
				t.Fatalf("已取消的调用不应拿到值, got %v", *got)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("应返回 %v, got %v", tt.wantErr, err)
			}
			if n := calls.Load(); n != 0 {
				t.Fatalf("已取消的调用不得触发回源（Source/inner.GetOrLoad 被调 %d 次）", n)
			}
		})
	}
}

// TestGetOrLoadCanceledCtx_WithSourceVariants 按调用注入回源的变体与
// LocalCache.Refresh 同口径：已取消调用方不触发注入的 source、也不清掉旧条目。
func TestGetOrLoadCanceledCtx_WithSourceVariants(t *testing.T) {

	mkSrc := func(calls *atomic.Int64) (SourceFunc[int], SourceFuncWithTTL[int]) {
		plain := func(context.Context, string) (*int, error) {
			calls.Add(1)
			return ptr(7), nil
		}
		withTTL := func(context.Context, string) (*int, time.Duration, error) {
			calls.Add(1)
			return ptr(7), time.Minute, nil
		}
		return plain, withTTL
	}

	t.Run("LocalCache.GetOrLoadWithSource", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		src, _ := mkSrc(&calls)
		got, err := lc.GetOrLoadWithSource(canceledCtx(), "k", src)
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
	t.Run("LocalCache.GetOrLoadWithSourceTTL", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		_, withTTL := mkSrc(&calls)
		got, err := lc.GetOrLoadWithSourceTTL(canceledCtx(), "k", withTTL, time.Minute)
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
	t.Run("LocalCache.Refresh 不删旧条目（入口先于 Del）", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, true) // 预热 value=7
		got, err := lc.Refresh(canceledCtx(), "k")
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
		if v, gerr := lc.Get(context.Background(), "k"); gerr != nil || v == nil || *v != 7 {
			t.Fatalf("被取消的 Refresh 不得清掉旧条目: got (%v, %v)", v, gerr)
		}
	})

	t.Run("SingleFlightCache.GetOrLoadWithSource", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		sf := NewSingleFlightCache[int](lc)
		t.Cleanup(func() { _ = sf.Close(context.Background()) })
		src, _ := mkSrc(&calls)
		got, err := sf.GetOrLoadWithSource(canceledCtx(), "k", src)
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
	t.Run("SingleFlightCache.GetOrLoadWithSourceTTL", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		sf := NewSingleFlightCache[int](lc)
		t.Cleanup(func() { _ = sf.Close(context.Background()) })
		_, withTTL := mkSrc(&calls)
		got, err := sf.GetOrLoadWithSourceTTL(canceledCtx(), "k", withTTL, time.Minute)
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
	t.Run("SingleFlightCache.GetOrLoadWithSourceTTLKeyed（mergeKey 非空）", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		sf := NewSingleFlightCache[int](lc)
		t.Cleanup(func() { _ = sf.Close(context.Background()) })
		_, withTTL := mkSrc(&calls)
		got, err := sf.GetOrLoadWithSourceTTLKeyed(canceledCtx(), "k", "tenant-a", withTTL, time.Minute)
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
	t.Run("SingleFlightCache.GetOrLoadWithSourceTTLKeyedEntry（mergeKey 非空）", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		sf := NewSingleFlightCache[int](lc)
		t.Cleanup(func() { _ = sf.Close(context.Background()) })
		_, withTTL := mkSrc(&calls)
		got, err := sf.GetOrLoadWithSourceTTLKeyedEntry(canceledCtx(), KeyedEntry{CacheKey: "k", MergeKey: "tenant-a"}, withTTL, time.Minute)
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
	t.Run("SingleFlightCache.Refresh", func(t *testing.T) {
		var calls atomic.Int64
		lc := newCancelLocal(t, &calls, false)
		sf := NewSingleFlightCache[int](lc)
		t.Cleanup(func() { _ = sf.Close(context.Background()) })
		got, err := sf.Refresh(canceledCtx(), "k")
		if got != nil || !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("want (nil, Canceled, 0 calls), got (%v, %v, %d)", got, err, calls.Load())
		}
	})
}

// TestGetOrLoadLiveCtxStillLoads 对照护栏：入口取消检查不得误伤正常调用——
// 未取消的 ctx 仍回源一次并回填（两路实现），nil ctx 仍按 Background 处理。
func TestGetOrLoadLiveCtxStillLoads(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"正常 ctx", context.Background()},
		{"nil ctx 按 Background（#554 契约）", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int64
			lc := newCancelLocal(t, &calls, false)
			sf := NewSingleFlightCache[int](lc)
			t.Cleanup(func() { _ = sf.Close(context.Background()) })

			for i, loader := range []getOrLoader{lc, sf} {
				got, err := loader.GetOrLoad(tc.ctx, "k")
				if err != nil || got == nil || *got != 7 {
					t.Fatalf("loader#%d: want (7, nil), got (%v, %v)", i, got, err)
				}
			}
			if n := calls.Load(); n != 1 {
				t.Fatalf("正常路径应恰回源一次并共享缓存, calls=%d", n)
			}
		})
	}
}
