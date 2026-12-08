package cache

// SingleFlightCache「按调用注入 + 显式合并键」的测试（#692）：
//   - mergeKey 非空：同 (cacheKey, mergeKey) 的并发调用在包内合并——只回源
//     一次，全部调用方拿到同一结果；
//   - 同 cacheKey + 不同 mergeKey 互不串味（各回源一次）；
//   - mergeKey 为空：行为与现有 GetOrLoadWithSourceTTL 逐字节一致（不合并，
//     #353 的安全裁决不变——不声明就不合并）；
//   - 负缓存（null marker）与动态 TTL 语义在合并路径上不变；
//   - 合并路径的 flight 键空间与普通 GetOrLoad 隔离（互不污染）。
//
// 观察点说明：合并效果分两层——flight 层（包内合并）与缓存层（条目回填）。
// 下面两组用例分别钉住两层：LocalCache 用例钉住「对外可观察的契约」
// （回源一次 + 同值），noStoreAside 用例钉住「合并确实发生在 flight 侧」
// （不留条目 ⇒ 不可能被缓存层掩盖）。

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// noStoreAside 是不留任何条目的 CacheAside + SourceInjector 内层：调用直接
// 转给 source（注入的或构造期的），不写缓存。观察点干净——合并效果只可能
// 来自 flight 侧，不会被缓存条目掩盖。
type noStoreAside[T any] struct {
	ctor      SourceFunc[T]
	ctorCalls atomic.Int64
}

func (n *noStoreAside[T]) Get(ctx context.Context, key string) (*T, error) { return nil, nil }

func (n *noStoreAside[T]) Set(ctx context.Context, key string, value *T) error { return nil }

func (n *noStoreAside[T]) SetWithTTL(ctx context.Context, key string, value *T, ttl time.Duration) error {
	return nil
}

func (n *noStoreAside[T]) Del(ctx context.Context, key string) error { return nil }

func (n *noStoreAside[T]) DelBatch(ctx context.Context, keys ...string) error { return nil }

func (n *noStoreAside[T]) Exists(ctx context.Context, key string) (bool, error) { return false, nil }

func (n *noStoreAside[T]) GetOrLoad(ctx context.Context, key string) (*T, error) {
	n.ctorCalls.Add(1)
	if n.ctor == nil {
		return nil, nil
	}
	return n.ctor(ctx, key)
}

func (n *noStoreAside[T]) Refresh(ctx context.Context, key string) (*T, error) {
	return n.GetOrLoad(ctx, key)
}

func (n *noStoreAside[T]) GetOrLoadWithSource(ctx context.Context, key string, source SourceFunc[T]) (*T, error) {
	if source == nil {
		return n.GetOrLoad(ctx, key)
	}
	return source(ctx, key)
}

func (n *noStoreAside[T]) GetOrLoadWithSourceTTL(ctx context.Context, key string, source SourceFuncWithTTL[T], ttl time.Duration) (*T, error) {
	if source == nil {
		return n.GetOrLoad(ctx, key)
	}
	v, _, err := source(ctx, key)
	return v, err
}

// 编译期断言：noStoreAside 实现 CacheAside 与 SourceInjector（注入路径走通）。
var (
	_ CacheAside[string]     = (*noStoreAside[string])(nil)
	_ SourceInjector[string] = (*noStoreAside[string])(nil)
)

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_SameMergeKeyMerges 同
// (cacheKey, mergeKey) 的并发调用只回源一次，全部拿到同一结果。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_SameMergeKeyMerges(t *testing.T) {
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
			got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0)
			if err != nil {
				t.Errorf("GetOrLoadWithSourceTTLKeyed: %v", err)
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

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_SameMergeKeyMergesInFlight
// 合并确实发生在 flight 侧：内层不留任何条目（noStoreAside），并发调用仍只
// 回源一次——合并不是缓存回填掩盖出来的。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_SameMergeKeyMergesInFlight(t *testing.T) {
	const n = 8
	inner := &noStoreAside[string]{}
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var calls atomic.Int64
	var entered atomic.Int64
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	src := func(ctx context.Context, key string) (*string, time.Duration, error) {
		c := calls.Add(1)
		<-release
		return ptr(fmt.Sprintf("v%d", c)), 0, nil
	}

	results := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			entered.Add(1)
			got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0)
			if err != nil {
				t.Errorf("GetOrLoadWithSourceTTLKeyed: %v", err)
				return
			}
			if got == nil {
				t.Errorf("调用方 %d 拿到 nil", i)
				return
			}
			results[i] = *got
		})
	}

	// 等 leader 进入回源，再等所有调用方都进入方法；随后留出沉降窗口让
	// 其余调用方落进同一个 flight（leader 仍卡在回源里，flight 键在册）。
	waitFor(t, func() bool { return calls.Load() >= 1 }, 5*time.Second, "leader 未进入回源")
	waitFor(t, func() bool { return entered.Load() >= n }, 5*time.Second, "调用方未全部进入方法")
	time.Sleep(100 * time.Millisecond)
	releaseAll()
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("flight 层合并：回源应恰 1 次，got %d", got)
	}
	for i, v := range results {
		if v != "v1" {
			t.Fatalf("调用方 %d 应拿到同一结果 v1，got %q", i, v)
		}
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_DifferentMergeKeysIsolated
// 同 cacheKey + 不同 mergeKey 互不串味：各回源一次，各自拿到自己的值。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_DifferentMergeKeysIsolated(t *testing.T) {
	inner := &noStoreAside[string]{}
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var callsA, callsB atomic.Int64
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	srcA := func(ctx context.Context, key string) (*string, time.Duration, error) {
		callsA.Add(1)
		<-release
		return ptr("A"), 0, nil
	}
	srcB := func(ctx context.Context, key string) (*string, time.Duration, error) {
		callsB.Add(1)
		<-release
		return ptr("B"), 0, nil
	}

	var gotA, gotB string
	var wg sync.WaitGroup
	wg.Go(func() {
		got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", srcA, 0)
		if err != nil {
			t.Errorf("tenant-a: %v", err)
			return
		}
		if got != nil {
			gotA = *got
		}
	})
	wg.Go(func() {
		got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-b", srcB, 0)
		if err != nil {
			t.Errorf("tenant-b: %v", err)
			return
		}
		if got != nil {
			gotB = *got
		}
	})

	waitFor(t, func() bool { return callsA.Load() >= 1 && callsB.Load() >= 1 }, 5*time.Second,
		"两个 mergeKey 的回源未都启动")
	time.Sleep(100 * time.Millisecond)
	releaseAll()
	wg.Wait()

	if gotA != "A" || gotB != "B" {
		t.Fatalf("不同 mergeKey 互不串味：gotA=%q gotB=%q", gotA, gotB)
	}
	if callsA.Load() != 1 || callsB.Load() != 1 {
		t.Fatalf("不同 mergeKey 各回源一次：callsA=%d callsB=%d", callsA.Load(), callsB.Load())
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_EmptyMergeKeyNoMerge
// mergeKey 为空 ⇒ 与现有 GetOrLoadWithSourceTTL 逐字节一致：不合并、各自
// 回源、各自拿到自己的结果（#353 的安全裁决不变——不声明就不合并）。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_EmptyMergeKeyNoMerge(t *testing.T) {
	const n = 4
	cases := []struct {
		name string
		call func(sf *SingleFlightCache[string], ctx context.Context, key string, src SourceFuncWithTTL[string], ttl time.Duration) (*string, error)
	}{
		{"现有 GetOrLoadWithSourceTTL", func(sf *SingleFlightCache[string], ctx context.Context, key string, src SourceFuncWithTTL[string], ttl time.Duration) (*string, error) {
			return sf.GetOrLoadWithSourceTTL(ctx, key, src, ttl)
		}},
		{"新方法 mergeKey 为空", func(sf *SingleFlightCache[string], ctx context.Context, key string, src SourceFuncWithTTL[string], ttl time.Duration) (*string, error) {
			return sf.GetOrLoadWithSourceTTLKeyed(ctx, key, "", src, ttl)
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

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_FlightKeySpaceIsolated
// 合并路径的 flight 键空间与普通 GetOrLoad 隔离：同 cacheKey 并发时，两条
// 路径互不污染（普通路径的构造期 Source 结果不会被合并路径抢走，反之亦然）。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_FlightKeySpaceIsolated(t *testing.T) {
	ctx := context.Background()

	t.Run("普通 GetOrLoad 占住 flight 时合并路径不受阻", func(t *testing.T) {
		var ctorCalls atomic.Int64
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseAll)

		inner := &noStoreAside[string]{}
		inner.ctor = func(ctx context.Context, key string) (*string, error) {
			ctorCalls.Add(1)
			<-release
			return ptr("ctor"), nil
		}
		sf := NewSingleFlightCache(inner)

		go func() {
			_, _ = sf.GetOrLoad(ctx, "k")
		}()
		waitFor(t, func() bool { return ctorCalls.Load() >= 1 }, 5*time.Second, "普通路径未进入构造期回源")

		done := make(chan string, 1)
		go func() {
			got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a",
				func(ctx context.Context, key string) (*string, time.Duration, error) {
					return ptr("keyed"), 0, nil
				}, 0)
			if err != nil {
				t.Errorf("合并路径: %v", err)
				return
			}
			if got != nil {
				done <- *got
			}
		}()
		select {
		case v := <-done:
			if v != "keyed" {
				t.Fatalf("合并路径应拿到自己的结果 keyed，got %q", v)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("合并路径被普通 GetOrLoad 的 flight 阻塞（flight 键空间未隔离）")
		}
		releaseAll()
	})

	t.Run("合并路径占住 flight 时普通 GetOrLoad 不受阻", func(t *testing.T) {
		inner := &noStoreAside[string]{}
		inner.ctor = func(ctx context.Context, key string) (*string, error) {
			return ptr("ctor"), nil
		}
		sf := NewSingleFlightCache(inner)

		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseAll)

		var keyedCalls atomic.Int64
		go func() {
			_, _ = sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a",
				func(ctx context.Context, key string) (*string, time.Duration, error) {
					keyedCalls.Add(1)
					<-release
					return ptr("keyed"), 0, nil
				}, 0)
		}()
		waitFor(t, func() bool { return keyedCalls.Load() >= 1 }, 5*time.Second, "合并路径未进入回源")

		done := make(chan string, 1)
		go func() {
			got, err := sf.GetOrLoad(ctx, "k")
			if err != nil {
				t.Errorf("普通路径: %v", err)
				return
			}
			if got != nil {
				done <- *got
			}
		}()
		select {
		case v := <-done:
			if v != "ctor" {
				t.Fatalf("普通路径应拿到构造期结果 ctor，got %q", v)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("普通 GetOrLoad 被合并路径的 flight 阻塞（flight 键空间未隔离）")
		}
		releaseAll()
	})
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_NullMarker 负缓存语义在
// 合并路径上不变：回源返回 (nil, nil) ⇒ 落 null marker，后续命中不再回源。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_NullMarker(t *testing.T) {
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute})
	t.Cleanup(func() { _ = inner.Close(context.Background()) })
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var calls atomic.Int64
	src := func(ctx context.Context, key string) (*string, time.Duration, error) {
		calls.Add(1)
		return nil, 0, nil // (nil, nil) ⇒ null marker 防穿透
	}

	for i := range 2 {
		got, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0)
		if err != nil {
			t.Fatalf("第 %d 次: %v", i, err)
		}
		if got != nil {
			t.Fatalf("第 %d 次应返回 nil（负缓存），got %v", i, *got)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("负缓存命中后不应再次回源，调用次数 want 1 got %d", got)
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_DynamicTTL 动态 TTL 语义
// 在合并路径上不变：回源给出的 TTL 生效，到期后重新回源。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_DynamicTTL(t *testing.T) {
	now := time.Now()
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute, Now: func() time.Time { return now }})
	t.Cleanup(func() { _ = inner.Close(context.Background()) })
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	var calls atomic.Int64
	src := func(ctx context.Context, key string) (*string, time.Duration, error) {
		calls.Add(1)
		return ptr("v"), 30 * time.Second, nil
	}

	if _, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0); err != nil {
		t.Fatalf("首次回源: %v", err)
	}
	now = now.Add(31 * time.Second)
	if _, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0); err != nil {
		t.Fatalf("到期后回源: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("动态 TTL 到期后应重新回源，调用次数 want 2 got %d", got)
	}
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_CtxSemantics 合并路径的
// ctx 口径与同包非注入路径一致：waiter 自身 ctx 取消即时返回；leader 断开
// 不传染取消（共享回源跑在 WithoutCancel 上）。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_CtxSemantics(t *testing.T) {
	ctx := context.Background()

	t.Run("waiter ctx 取消即时返回", func(t *testing.T) {
		inner := &noStoreAside[string]{}
		sf := NewSingleFlightCache(inner)

		var calls atomic.Int64
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseAll)

		src := func(ctx context.Context, key string) (*string, time.Duration, error) {
			calls.Add(1)
			<-release
			return ptr("v"), 0, nil
		}
		go func() {
			_, _ = sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0)
		}()
		waitFor(t, func() bool { return calls.Load() >= 1 }, 5*time.Second, "leader 未进入回源")

		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := sf.GetOrLoadWithSourceTTLKeyed(cctx, "k", "tenant-a", src, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter ctx 取消应返回 context.Canceled，got %v", err)
		}
		releaseAll()
	})

	t.Run("leader 断开不传染取消", func(t *testing.T) {
		inner := &noStoreAside[string]{}
		sf := NewSingleFlightCache(inner)

		var calls atomic.Int64
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseAll)

		src := func(ctx context.Context, key string) (*string, time.Duration, error) {
			calls.Add(1)
			<-release
			return ptr("v"), 0, nil
		}
		leaderCtx, cancelLeader := context.WithCancel(ctx)
		defer cancelLeader()

		done := make(chan string, 1)
		go func() {
			got, err := sf.GetOrLoadWithSourceTTLKeyed(leaderCtx, "k", "tenant-a", src, 0)
			if err != nil {
				t.Errorf("leader: %v", err)
				return
			}
			if got != nil {
				done <- *got
			}
		}()
		waitFor(t, func() bool { return calls.Load() >= 1 }, 5*time.Second, "leader 未进入回源")
		cancelLeader() // leader 断开——共享回源不应被取消传染
		releaseAll()

		select {
		case v := <-done:
			if v != "v" {
				t.Fatalf("leader 应拿到回源结果 v，got %q", v)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("leader 断开后共享回源未完成")
		}
	})
}

// ---- helpers ----

// waitFor 等待条件成立（最多 timeout）；超时即测试失败并给出等待目标。
func waitFor(t *testing.T, cond func() bool, timeout time.Duration, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("等待超时：%s", msg)
}

// TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_ErrorSharedByWaiters
// 合并路径的**错误共享**：leader 回源失败 ⇒ 全体 waiter 拿到**同一个 error
// 身份**（不是各自重新回源得到的副本）；flight 键释放后下一次调用重新回源
// ——错误既不被钉进 flight 结果，也不进缓存。
//
// 为什么测这个：现有合并用例只覆盖成功路径。若回归成「错误被钉进 flight 结果」
// 或「waiter 各自重新回源（合并对错误路径失效）」，那些用例全绿。
func TestSingleFlightCache_GetOrLoadWithSourceTTLKeyed_ErrorSharedByWaiters(t *testing.T) {
	const n = 4
	inner := &noStoreAside[string]{}
	sf := NewSingleFlightCache(inner)
	ctx := context.Background()

	sentinel := errors.New("回源失败")
	var calls atomic.Int64
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	src := func(ctx context.Context, key string) (*string, time.Duration, error) {
		calls.Add(1)
		<-release
		return nil, 0, sentinel
	}

	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			_, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0)
			errs[i] = err
		})
	}
	close(start)
	waitFor(t, func() bool { return calls.Load() >= 1 }, 5*time.Second, "leader 未进入回源")
	time.Sleep(100 * time.Millisecond) // 沉降窗口：其余调用方落进同一个 flight
	releaseAll()
	wg.Wait()

	for i, err := range errs {
		if err == nil {
			t.Fatalf("调用方 %d 应拿到回源错误", i)
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("调用方 %d 应命中哨兵错误，got %v", i, err)
		}
		if err != errs[0] {
			t.Fatalf("调用方 %d 的错误身份应与 leader 同一（错误共享），got %v vs %v", i, err, errs[0])
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("同 mergeKey 的失败回源应只发生 1 次（合并对错误路径同样生效），got %d", got)
	}

	// flight 键释放后下一次调用重新回源（错误不被钉住）
	if _, err := sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, 0); !errors.Is(err, sentinel) {
		t.Fatalf("第二次调用应重新回源并再次拿到哨兵错误，got %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("flight 键释放后应重新回源，回源次数 want 2 got %d", got)
	}
}

// TestSingleFlightCache_KeyedPath_DegenerateInnerDropsInjection 退化口径：
// 内层既不是 noMissLoader 也不是 SourceInjector（普通 CacheAside）时，合并
// 路径落回 inner.GetOrLoad——注入的 source 与 ttl **双双丢弃**（能力缺失是
// 内层的事实，与既有 GetOrLoadWithSourceTTL 同一退化口径）。
//
// 为什么测这个：该退化分支此前对 Keyed 方法零覆盖。若回归成「注入的 source
// 被静默使用但 ttl 丢失」之类的半退化形态，现有用例抓不住。
func TestSingleFlightCache_KeyedPath_DegenerateInnerDropsInjection(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		call func(sf *SingleFlightCache[string], ctx context.Context, src SourceFuncWithTTL[string]) (*string, error)
	}{
		{"合并路径 GetOrLoadWithSourceTTLKeyed", func(sf *SingleFlightCache[string], ctx context.Context, src SourceFuncWithTTL[string]) (*string, error) {
			return sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a", src, time.Minute)
		}},
		{"复合键变体 GetOrLoadWithSourceTTLKeyedEntry", func(sf *SingleFlightCache[string], ctx context.Context, src SourceFuncWithTTL[string]) (*string, error) {
			return sf.GetOrLoadWithSourceTTLKeyedEntry(ctx, KeyedEntry{CacheKey: "k", MergeKey: "tenant-a"}, src, time.Minute)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ctorCalls atomic.Int64
			local := NewLocalCache(LocalConfig[string]{
				TTL: time.Minute,
				Source: func(ctx context.Context, key string) (*string, error) {
					ctorCalls.Add(1)
					return ptr("ctor"), nil
				},
			})
			t.Cleanup(func() { _ = local.Close(context.Background()) })
			// plainAside（同包既有 helper）只暴露 CacheAside 能力——刻意不实现
			// SourceInjector ⇒ 注入路径退化到 inner.GetOrLoad。
			sf := NewSingleFlightCache(&plainAside[string]{inner: local})

			var injectedCalls atomic.Int64
			src := func(ctx context.Context, key string) (*string, time.Duration, error) {
				injectedCalls.Add(1)
				return ptr("injected"), 0, nil
			}

			got, err := c.call(sf, ctx, src)
			if err != nil {
				t.Fatalf("退化口径不应报错: %v", err)
			}
			if got == nil || *got != "ctor" {
				t.Fatalf("退化口径应落回内层构造期回源 ctor，got %v", got)
			}
			if got := injectedCalls.Load(); got != 0 {
				t.Fatalf("内层不支持按调用注入时，注入的 source 应被丢弃，实际被调用 %d 次", got)
			}
			if got := ctorCalls.Load(); got != 1 {
				t.Fatalf("退化口径应落到 inner.GetOrLoad，构造期 source 调用次数 want 1 got %d", got)
			}
		})
	}
}
