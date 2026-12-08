package cache

// #701 的端到端钉子测试（LocalCache + 两个 mergeKey + 首个 source 返回 nil）：
//
// 为什么另起文件：原 mergeKey 测试全部用 noStoreAside（不留任何条目）⇒ 缓存层
// 完全缺席 ⇒ 覆盖不到 null marker 投毒面——那正是 #701 的要害。本文件用真实
// LocalCache 走完「回源 ⇒ 回填 ⇒ 前置检查命中」全链路。
//
// 两层行为分别钉住：
//   - 变体（GetOrLoadWithSourceTTLKeyedEntry）：回填键取 (cacheKey, mergeKey)
//     ⇒ tenantA 的 null marker 不短路 tenantB 的回源；
//   - 默认路径（GetOrLoadWithSourceTTLKeyed）：回填键仍是 cacheKey ⇒ 跨
//     mergeKey 共享条目（首段 ⚠ 披露的既有行为，此处钉住——披露的行为不能悄悄
//     变化；要按 mergeKey 隔离缓存层须改用变体）。

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_NullMarkerNotSharedAcrossMergeKeys
// 变体（#701 实现层）：回填键取 (cacheKey, mergeKey) ⇒ tenantA 的 (nil, nil)
// 落下的 null marker **不短路** tenantB 的回源（tenantB 的 source 必须执行、
// 必须拿到自己的真值）；tenantA 自己的 marker 仍然生效（负缓存语义不变）。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_NullMarkerNotSharedAcrossMergeKeys(t *testing.T) {
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute})
	t.Cleanup(func() { _ = inner.Close(context.Background()) })
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var callsA, callsB atomic.Int64
	srcA := func(ctx context.Context, key string) (*string, time.Duration, error) {
		callsA.Add(1)
		return nil, 0, nil // (nil, nil) ⇒ 落 null marker（默认 NullTTL 1 分钟）
	}
	srcB := func(ctx context.Context, key string) (*string, time.Duration, error) {
		callsB.Add(1)
		return ptr("B"), 0, nil
	}

	// tenantA 先到：它的 (nil, nil) 落 null marker。
	gotA, err := sf.GetOrLoadWithSourceTTLKeyedEntry(ctx,
		KeyedEntry{CacheKey: "api-token", MergeKey: "tenantA"}, srcA, 0)
	if err != nil {
		t.Fatalf("tenantA: %v", err)
	}
	if gotA != nil {
		t.Fatalf("tenantA 应拿到 nil（负缓存），got %q", *gotA)
	}

	// tenantB 后到：不得被 tenantA 的 marker 短路——自己的 source 必须执行。
	gotB, err := sf.GetOrLoadWithSourceTTLKeyedEntry(ctx,
		KeyedEntry{CacheKey: "api-token", MergeKey: "tenantB"}, srcB, 0)
	if err != nil {
		t.Fatalf("tenantB: %v", err)
	}
	if gotB == nil || *gotB != "B" {
		t.Fatalf("tenantB 应拿到自己的回源值 B，got %v", gotB)
	}
	if got := callsB.Load(); got != 1 {
		t.Fatalf("tenantB 的 source 应执行恰 1 次（未被 tenantA 的 marker 短路），got %d", got)
	}

	// tenantA 再来一次：命中**自己**的 marker ⇒ 不重复回源（负缓存语义不变）。
	gotA2, err := sf.GetOrLoadWithSourceTTLKeyedEntry(ctx,
		KeyedEntry{CacheKey: "api-token", MergeKey: "tenantA"}, srcA, 0)
	if err != nil {
		t.Fatalf("tenantA 二次: %v", err)
	}
	if gotA2 != nil {
		t.Fatalf("tenantA 二次应拿到 nil（负缓存），got %q", *gotA2)
	}
	if got := callsA.Load(); got != 1 {
		t.Fatalf("tenantA 命中自己的 null marker，不应再次回源，calls got %d", got)
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_EntryStoredUnderCompositeKey
// 条目归属：变体把条目写在**复合键**下，业务 cacheKey 下不落任何条目——
// 否则「按值域隔离」只是换个说法，条目仍在共享键空间里。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_EntryStoredUnderCompositeKey(t *testing.T) {
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute})
	t.Cleanup(func() { _ = inner.Close(context.Background()) })
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	if _, err := sf.GetOrLoadWithSourceTTLKeyedEntry(ctx,
		KeyedEntry{CacheKey: "api-token", MergeKey: "tenantA"},
		func(ctx context.Context, key string) (*string, time.Duration, error) {
			return ptr("A"), 0, nil
		}, 0); err != nil {
		t.Fatalf("tenantA: %v", err)
	}

	if ok, err := inner.Exists(ctx, "api-token"); err != nil {
		t.Fatalf("Exists(业务键): %v", err)
	} else if ok {
		t.Fatal("复合条目不应落在业务 cacheKey 下（否则仍与默认路径共享键空间）")
	}
	if ok, err := inner.Exists(ctx, keyedEntryCacheKey("api-token", "tenantA")); err != nil {
		t.Fatalf("Exists(复合键): %v", err)
	} else if !ok {
		t.Fatal("tenantA 的复合条目应存在于复合键下")
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_DefaultPathSharesCacheKeyAcrossMergeKeys
// 默认路径（GetOrLoadWithSourceTTLKeyed）的既有行为：回填键是 cacheKey ⇒ 跨
// mergeKey 共享条目 ⇒ tenantA 的 (nil, nil) null marker **会**短路 tenantB
// （tenantB 的 source 一次都不执行）。
//
// 这是首段 ⚠ 披露的边界（#701）：披露的行为不能悄悄变化；要按 mergeKey 隔离
// 缓存层须改用 GetOrLoadWithSourceTTLKeyedEntry。此测试把「文档化的默认
// 行为」钉成回归，避免后续有人误以为默认路径已经隔离。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_DefaultPathSharesCacheKeyAcrossMergeKeys(t *testing.T) {
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute})
	t.Cleanup(func() { _ = inner.Close(context.Background()) })
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var callsA, callsB atomic.Int64
	srcA := func(ctx context.Context, key string) (*string, time.Duration, error) {
		callsA.Add(1)
		return nil, 0, nil
	}
	srcB := func(ctx context.Context, key string) (*string, time.Duration, error) {
		callsB.Add(1)
		return ptr("B"), 0, nil
	}

	if _, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "api-token", "tenantA", srcA, 0); err != nil {
		t.Fatalf("tenantA: %v", err)
	}
	gotB, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "api-token", "tenantB", srcB, 0)
	if err != nil {
		t.Fatalf("tenantB: %v", err)
	}
	if gotB != nil {
		t.Fatalf("默认路径下 tenantB 应被 tenantA 的 marker 短路（拿到 nil），got %q", *gotB)
	}
	if got := callsB.Load(); got != 0 {
		t.Fatalf("默认路径下 tenantB 的 source 应一次都不执行，got %d", got)
	}
	if got := callsA.Load(); got != 1 {
		t.Fatalf("tenantA 应回源恰 1 次，got %d", got)
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_SameMergeKeyStillMerges
// 变体不丢合并语义：同 (cacheKey, mergeKey) 的并发调用仍只回源一次。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_SameMergeKeyStillMerges(t *testing.T) {
	const n = 8
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute})
	t.Cleanup(func() { _ = inner.Close(context.Background()) })
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var calls atomic.Int64
	src := func(ctx context.Context, key string) (*string, time.Duration, error) {
		c := calls.Add(1)
		return ptr(fmt.Sprintf("v%d", c)), 0, nil
	}

	results := make([]string, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			got, err := sf.GetOrLoadWithSourceTTLKeyedEntry(ctx,
				KeyedEntry{CacheKey: "k", MergeKey: "tenant-a"}, src, 0)
			if err != nil {
				t.Errorf("GetOrLoadWithSourceTTLKeyedEntry: %v", err)
				return
			}
			if got == nil {
				t.Errorf("调用方 %d 拿到 nil", i)
				return
			}
			results[i] = *got
		})
	}
	close(start)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("同 mergeKey 并发回源应恰 1 次，got %d", got)
	}
	for i, v := range results {
		if v != "v1" {
			t.Fatalf("调用方 %d 应拿到同一结果 v1，got %q", i, v)
		}
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_EmptyMergeKeyFallsBackToPlainPath
// mergeKey 为空 ⇒ 变体与既有合并路径逐字节一致（不合并、各回源各的，
// #353 的安全裁决不变）。用 noStoreAside（不留条目）排除缓存层掩盖。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyedEntry_EmptyMergeKeyFallsBackToPlainPath(t *testing.T) {
	const n = 4
	cases := []struct {
		name string
		call func(sf *SingleFlightCache[string], ctx context.Context, key string, src SourceFuncWithTTL[string], ttl time.Duration) (*string, error)
	}{
		{"现有合并路径 mergeKey 为空", func(sf *SingleFlightCache[string], ctx context.Context, key string, src SourceFuncWithTTL[string], ttl time.Duration) (*string, error) {
			return sf.GetOrLoadWithSourceTTLKeyed(ctx, key, "", src, ttl)
		}},
		{"变体 mergeKey 为空", func(sf *SingleFlightCache[string], ctx context.Context, key string, src SourceFuncWithTTL[string], ttl time.Duration) (*string, error) {
			return sf.GetOrLoadWithSourceTTLKeyedEntry(ctx, KeyedEntry{CacheKey: key}, src, ttl)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inner := &noStoreAside[string]{}
			sf := NewSingleFlightCache(inner)
			ctx := context.Background()

			var calls atomic.Int64
			results := make([]string, n)
			var wg sync.WaitGroup
			for i := range n {
				wg.Go(func() {
					want := fmt.Sprintf("v%d", i)
					src := func(ctx context.Context, key string) (*string, time.Duration, error) {
						calls.Add(1)
						return ptr(want), 0, nil
					}
					got, err := c.call(sf, ctx, "k", src, 0)
					if err != nil {
						t.Errorf("回源: %v", err)
						return
					}
					if got == nil {
						t.Errorf("调用方 %d 拿到 nil", i)
						return
					}
					results[i] = *got
				})
			}
			wg.Wait()

			if got := calls.Load(); got != n {
				t.Fatalf("mergeKey 为空不应合并：回源次数 want %d got %d", n, got)
			}
			for i, v := range results {
				if want := fmt.Sprintf("v%d", i); v != want {
					t.Fatalf("调用方 %d 应拿到自己的结果 %q，got %q", i, want, v)
				}
			}
		})
	}
}

// TestKeyedEntryCacheKeyIsInjective 复合条目键的编码是单射：不同
// (cacheKey, mergeKey) 必须得到不同键（否则跨值域交付错条目）。
//
// 钉子用例同 flight 键空间测试：业务键里含 NUL / 含冒号 / 前缀形似内部
// 前缀——这些都不能让两个不同组合撞进同一个键。
func TestKeyedEntryCacheKeyIsInjective(t *testing.T) {
	cases := []struct {
		name               string
		cacheKey, mergeKey string
	}{
		{"朴素", "a", "b"},
		{"cacheKey 含 NUL", "a\x00b", "c"},
		{"mergeKey 含 NUL", "a", "b\x00c"},
		{"两侧都含 NUL", "a\x00b", "c\x00d"},
		{"cacheKey 含冒号", "a:b", "c"},
		{"cacheKey 以内部前缀开头", "\x00entry:a\x00b", "c"},
		{"cacheKey 以 merge 前缀开头", "\x00merge:a", "b"},
		{"空 mergeKey 形态", "", "c"},
	}
	seen := make(map[string]string, len(cases))
	for _, c := range cases {
		k := keyedEntryCacheKey(c.cacheKey, c.mergeKey)
		if prev, dup := seen[k]; dup {
			t.Fatalf("复合条目键编码非单射：(%q,%q) 与 %s 撞出同一个键 %q",
				c.cacheKey, c.mergeKey, prev, k)
		}
		seen[k] = "(" + c.cacheKey + "," + c.mergeKey + ")"
	}
}

// TestSingleFlightCache_KeyedEntryFlightKeyIsolatedFromMergePath 变体与既有
// 合并路径的 flight 键必须分开：两条路径的回填键不同（cacheKey vs 复合键），
// 共用 flight 键会把「回填键不同」的结果交付给等待者。
func TestSingleFlightCache_KeyedEntryFlightKeyIsolatedFromMergePath(t *testing.T) {
	if mergeFlightKey("k", "tenant-a") == keyedEntryFlightKey("k", "tenant-a") {
		t.Fatal("变体与合并路径的 flight 键撞键（条目归属会被污染）")
	}
	if keyedEntryFlightKeyPrefix == mergeFlightKeyPrefix {
		t.Fatal("变体与合并路径的 flight 键命名空间前缀相同")
	}
}
