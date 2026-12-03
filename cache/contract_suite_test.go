package cache_test

// cache 契约套件接入点。放外部测试包（package cache_test）而非内部包：
// cachetest 反向 import cache（被测接口），内部测试包再 import cachetest
// 会构成 import cycle；外部测试包允许同时 import 两者。
//
// 后续新增 CacheAside 后端（etcd/consul/...，可能在他仓）直接 import
// github.com/oekit/pkg/cache/cachetest 跑 Run 即可，无需复刻本文件。

import (
	"context"
	"testing"
	"time"

	"github.com/oekit/pkg/cache"
	cachetest "github.com/oekit/pkg/cache/cachetest"
)

// TestContract_LocalCache 跑 cachetest 契约套件（LocalCache 直连）。
// 通用语义（miss (nil,nil)、往返/覆盖、显式 TTL、Del 幂等、回填计数、
// null marker、Refresh、并发混合、nil ctx、Refresh fail-fast、回填 vs 写后
// 失效仲裁——第 11 场景）由套件固化，本包不再重复编写。
func TestContract_LocalCache(t *testing.T) {
	cachetest.Run(t, cachetest.Comparable[int](), func(t *testing.T, source cache.SourceFunc[int]) cache.CacheAside[int] {
		c := cache.NewLocalCache(cache.LocalConfig[int]{TTL: 5 * time.Minute, Source: source})
		t.Cleanup(func() { _ = c.Close(context.Background()) })
		return c
	})
}

// TestContract_SingleFlightCache_LocalCache 跑契约套件
// （SingleFlightCache 包装 LocalCache 组合场景——装饰器必须透明满足同一契约）。
func TestContract_SingleFlightCache_LocalCache(t *testing.T) {
	cachetest.Run(t, cachetest.Comparable[int](), func(t *testing.T, source cache.SourceFunc[int]) cache.CacheAside[int] {
		inner := cache.NewLocalCache(cache.LocalConfig[int]{TTL: 5 * time.Minute, Source: source})
		t.Cleanup(func() { _ = inner.Close(context.Background()) })
		return cache.NewSingleFlightCache(inner)
	})
}

// TestContract_LocalCache_Extras 跑 pkg#25 的可选能力契约（手动清扫、
// 命中语义、读命中返回副本、读命中提升顺序、无后台 goroutine）——
// 这些是 LocalCache 显式提供的能力，套件硬断言（能力缺失即红）。
func TestContract_LocalCache_Extras(t *testing.T) {
	// 手动清扫（无后台件，由调用方显式回收）
	cachetest.RunSweepWithClock(t, cachetest.Comparable[string](),
		func(t *testing.T, source cache.SourceFunc[string], clock *cachetest.FakeClock) cache.CacheAside[string] {
			c := cache.NewLocalCache(cache.LocalConfig[string]{
				TTL:               30 * time.Second,
				NullTTL:           time.Minute,
				Source:            source,
				Now:               clock.Now,
				NoBackgroundSweep: true,
			})
			t.Cleanup(func() { _ = c.Close(context.Background()) })
			return c
		})

	// 命中语义（GetEx）
	cachetest.RunHitWithClock(t, cachetest.Comparable[string](),
		func(t *testing.T, source cache.SourceFunc[string], clock *cachetest.FakeClock) cache.CacheAside[string] {
			c := cache.NewLocalCache(cache.LocalConfig[string]{
				TTL:     30 * time.Second,
				NullTTL: time.Minute,
				Source:  source,
				Now:     clock.Now,
			})
			t.Cleanup(func() { _ = c.Close(context.Background()) })
			return c
		})

	// 读命中返回副本
	cachetest.RunReadIsolation(t, cachetest.Comparable[string](),
		func(t *testing.T, source cache.SourceFunc[string]) cache.CacheAside[string] {
			c := cache.NewLocalCache(cache.LocalConfig[string]{
				TTL:    5 * time.Minute,
				Source: source,
				CloneOnRead: func(v *string) *string {
					cp := *v
					return &cp
				},
			})
			t.Cleanup(func() { _ = c.Close(context.Background()) })
			return c
		})

	// 读命中提升顺序（LRU，容量 3）
	cachetest.RunReadPromotion(t, cachetest.Comparable[string](), 3,
		func(t *testing.T, source cache.SourceFunc[string]) cache.CacheAside[string] {
			c := cache.NewLocalCache(cache.LocalConfig[string]{
				TTL:         5 * time.Minute,
				MaxSize:     3,
				EvictPolicy: cache.EvictLRU,
				Source:      source,
			})
			t.Cleanup(func() { _ = c.Close(context.Background()) })
			return c
		})

	// 无后台 goroutine
	cachetest.RunNoBackgroundGoroutine(t,
		func(t *testing.T, source cache.SourceFunc[string]) cache.CacheAside[string] {
			c := cache.NewLocalCache(cache.LocalConfig[string]{
				TTL:               5 * time.Minute,
				Source:            source,
				NoBackgroundSweep: true,
			})
			t.Cleanup(func() { _ = c.Close(context.Background()) })
			return c
		})
}

// TestContract_NX 跑「不存在才写入」契约（NXSetter）——LocalCache 直连与
// SingleFlightCache 包装 LocalCache 两个形态都跑（装饰器必须透明转发 NX
// 语义，不得退化为 Get+Set 两步：并发下会双双判「不存在」互相覆盖）。
// 套件入口硬失败（能力缺失即红）：显式调用即视为声明该能力。
func TestContract_NX(t *testing.T) {
	localFactory := func(t *testing.T, source cache.SourceFunc[string], clock *cachetest.FakeClock) cache.CacheAside[string] {
		c := cache.NewLocalCache(cache.LocalConfig[string]{
			TTL:     30 * time.Second,
			NullTTL: time.Minute,
			Source:  source,
			Now:     clock.Now,
		})
		t.Cleanup(func() { _ = c.Close(context.Background()) })
		return c
	}
	cachetest.RunSetNXWithClock(t, cachetest.Comparable[string](), localFactory)

	cachetest.RunSetNXWithClock(t, cachetest.Comparable[string](),
		func(t *testing.T, source cache.SourceFunc[string], clock *cachetest.FakeClock) cache.CacheAside[string] {
			return cache.NewSingleFlightCache(localFactory(t, source, clock))
		})
}

// TestContract_StaleIfError 跑 pkg#72 的 stale-if-error 契约（回源失败回退
// 已过期的历史真值，fail-open）——LocalCache 直连与 SingleFlightCache 包装
// LocalCache 两个形态都跑。
//
// 包装形态是这条契约的重点：「装饰器不得改变内层语义」。修复前
// SingleFlightCache.GetOrLoad 的前置检查走 Get（惰性删除路径），把 stale
// 兜底需要的那份过期真值提前删掉 ⇒ 兜底失效 ⇒ 回源错误被原样抛出。
//
// 套件入口硬失败（能力缺失即红）：显式调用即视为声明该能力。
func TestContract_StaleIfError(t *testing.T) {
	// LocalCache 直连
	t.Run("LocalCache", func(t *testing.T) {
		cachetest.RunStaleIfErrorWithClock(t, cachetest.Comparable[int](),
			func(t *testing.T, source cache.SourceFunc[int], clock *cachetest.FakeClock) cache.CacheAside[int] {
				c := cache.NewLocalCache(cache.LocalConfig[int]{
					TTL:          30 * time.Second,
					NullTTL:      time.Minute,
					Source:       source,
					Now:          clock.Now,
					StaleIfError: true,
				})
				t.Cleanup(func() { _ = c.Close(context.Background()) })
				return c
			})
	})

	// SingleFlightCache 包装 LocalCache（装饰器透明性——pkg#72 的回归场景）
	t.Run("SingleFlightCache_LocalCache", func(t *testing.T) {
		cachetest.RunStaleIfErrorWithClock(t, cachetest.Comparable[int](),
			func(t *testing.T, source cache.SourceFunc[int], clock *cachetest.FakeClock) cache.CacheAside[int] {
				inner := cache.NewLocalCache(cache.LocalConfig[int]{
					TTL:          30 * time.Second,
					NullTTL:      time.Minute,
					Source:       source,
					Now:          clock.Now,
					StaleIfError: true,
				})
				t.Cleanup(func() { _ = inner.Close(context.Background()) })
				return cache.NewSingleFlightCache(inner)
			})
	})

	// stale 兜底必须可反复生效（兜底值留在表内，不是只生效一次）
	t.Run("RepeatedFallback", func(t *testing.T) {
		cachetest.RunStaleIfErrorRepeatedWithClock(t, cachetest.Comparable[int](),
			func(t *testing.T, source cache.SourceFunc[int], clock *cachetest.FakeClock) cache.CacheAside[int] {
				inner := cache.NewLocalCache(cache.LocalConfig[int]{
					TTL:          30 * time.Second,
					NullTTL:      time.Minute,
					Source:       source,
					Now:          clock.Now,
					StaleIfError: true,
				})
				t.Cleanup(func() { _ = inner.Close(context.Background()) })
				return cache.NewSingleFlightCache(inner)
			})
	})
}

// TestContract_LocalCache_Stats 跑 pkg#76 的观测计数契约（读命中/未命中
// 计数口径自洽、单调不减）——LocalCache 直连与 SingleFlightCache 包装
// LocalCache 两个形态都跑。
//
// 包装形态是这条契约的重点：「装饰器不得丢能力」——内层实现
// cache.StatsProvider 时装饰器原样透出内层快照。
//
// 套件入口硬失败（能力缺失即红）：显式调用即视为声明该能力。
func TestContract_LocalCache_Stats(t *testing.T) {
	t.Run("LocalCache", func(t *testing.T) {
		cachetest.RunStatsWithClock(t, cachetest.Comparable[string](),
			func(t *testing.T, source cache.SourceFunc[string], clock *cachetest.FakeClock) cache.CacheAside[string] {
				c := cache.NewLocalCache(cache.LocalConfig[string]{
					TTL:     30 * time.Second,
					NullTTL: time.Minute,
					Source:  source,
					Now:     clock.Now,
				})
				t.Cleanup(func() { _ = c.Close(context.Background()) })
				return c
			})
	})

	t.Run("SingleFlightCache_LocalCache", func(t *testing.T) {
		cachetest.RunStatsWithClock(t, cachetest.Comparable[string](),
			func(t *testing.T, source cache.SourceFunc[string], clock *cachetest.FakeClock) cache.CacheAside[string] {
				inner := cache.NewLocalCache(cache.LocalConfig[string]{
					TTL:     30 * time.Second,
					NullTTL: time.Minute,
					Source:  source,
					Now:     clock.Now,
				})
				t.Cleanup(func() { _ = inner.Close(context.Background()) })
				return cache.NewSingleFlightCache(inner)
			})
	})
}

// TestContract_SourceInjection 跑 pkg#77 的「按调用注入回源」契约——
// LocalCache 直连与 SingleFlightCache 包装 LocalCache 两个形态都跑。
//
// 覆盖：注入的 source 生效、命中时不回源、注入为 nil 时退回构造期 source、
// 注入的动态 TTL 生效、显式 ttl 覆盖动态 TTL。
func TestContract_SourceInjection(t *testing.T) {
	t.Run("LocalCache", func(t *testing.T) {
		cachetest.RunSourceInjectionWithClock(t, cachetest.Comparable[int](),
			func(t *testing.T, source cache.SourceFunc[int], clock *cachetest.FakeClock) cache.CacheAside[int] {
				c := cache.NewLocalCache(cache.LocalConfig[int]{
					TTL:     30 * time.Second,
					NullTTL: time.Minute,
					Source:  source,
					Now:     clock.Now,
				})
				t.Cleanup(func() { _ = c.Close(context.Background()) })
				return c
			})
	})

	t.Run("SingleFlightCache_LocalCache", func(t *testing.T) {
		cachetest.RunSourceInjectionWithClock(t, cachetest.Comparable[int](),
			func(t *testing.T, source cache.SourceFunc[int], clock *cachetest.FakeClock) cache.CacheAside[int] {
				inner := cache.NewLocalCache(cache.LocalConfig[int]{
					TTL:     30 * time.Second,
					NullTTL: time.Minute,
					Source:  source,
					Now:     clock.Now,
				})
				t.Cleanup(func() { _ = inner.Close(context.Background()) })
				return cache.NewSingleFlightCache(inner)
			})
	})
}
