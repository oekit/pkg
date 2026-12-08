package cache

// ctx-盲（无视 ctx）source 的行为钉子（#702 的文档钉子用例）：
//
// sharedLoadTimeout 的 30s 上界**只取消 loadCtx**，夺不回 flight 键——键的
// 摘除在 Flight.Do 的 defer 里，只在闭包函数自然返回后执行。于是：
//
//  1. leader 进闭包 → source 无视 ctx 一直阻塞 ⇒ 闭包不返回 ⇒ 键仍在册；
//  2. 期间同键的新调用方命中仍在册的调用 → 全部成为 waiter，挂在
//     select { <-existing.ready; <-ctx.Done() } 上——自带 ctx 的调用方在
//     source 自然返回前**一直阻塞**；
//  3. 只有 source 自然返回后，键才摘除、waiter 才拿到结果。
//
// 本文件把这条边界钉成回归（godoc 的条件式承诺不许悄悄变回无条件承诺）。
// 观察点：用「显式放行才返回」的 source 模拟 ctx-盲行为——不依赖真实的 30s
// 超时（测试等不起 30s，也等不起一次失败演练的代价）。

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSingleFlightCache_CtxBlindSourceHoldsFlightKey ctx-盲 source 占住
// flight 键直至其自然返回，期间同键的新调用方成为 waiter 阻塞等待
// （#702 的条件式承诺的行为钉子）。
//
// 断言要点：
//   - 后到者**不另起回源**（回源次数仍为 1）⇒ 它是 waiter 而非新 leader；
//   - 后到者在 leader 放行前**不返回**（自带 ctx 的调用方被阻塞）。
func TestSingleFlightCache_CtxBlindSourceHoldsFlightKey(t *testing.T) {
	type buildCase struct {
		name  string
		build func(calls *atomic.Int64, release <-chan struct{}) func(ctx context.Context) (*string, error)
	}
	cases := []buildCase{
		{
			name: "合并路径 GetOrLoadWithSourceTTLKeyed",
			build: func(calls *atomic.Int64, release <-chan struct{}) func(ctx context.Context) (*string, error) {
				sf := NewSingleFlightCache(&noStoreAside[string]{})
				return func(ctx context.Context) (*string, error) {
					return sf.GetOrLoadWithSourceTTLKeyed(ctx, "k", "tenant-a",
						func(ctx context.Context, key string) (*string, time.Duration, error) {
							calls.Add(1)
							<-release // ctx-盲：不看 ctx.Done()
							return ptr("v"), 0, nil
						}, 0)
				}
			},
		},
		{
			name: "普通路径 GetOrLoad（构造期 source）",
			build: func(calls *atomic.Int64, release <-chan struct{}) func(ctx context.Context) (*string, error) {
				inner := &noStoreAside[string]{}
				inner.ctor = func(ctx context.Context, key string) (*string, error) {
					calls.Add(1)
					<-release // ctx-盲：不看 ctx.Done()
					return ptr("v"), nil
				}
				sf := NewSingleFlightCache(inner)
				return func(ctx context.Context) (*string, error) {
					return sf.GetOrLoad(ctx, "k")
				}
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			var calls atomic.Int64
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releaseAll)

			call := c.build(&calls, release)

			// leader：进入回源并卡住（ctx-盲）。
			leaderDone := make(chan string, 1)
			go func() {
				got, err := call(ctx)
				if err != nil {
					t.Errorf("leader: %v", err)
					return
				}
				if got != nil {
					leaderDone <- *got
				}
			}()
			waitFor(t, func() bool { return calls.Load() >= 1 }, 5*time.Second, "leader 未进入回源")

			// 后到者：同键 ⇒ 命中仍在册的 flight ⇒ 成为 waiter。
			waiterDone := make(chan string, 1)
			go func() {
				got, err := call(ctx)
				if err != nil {
					t.Errorf("waiter: %v", err)
					return
				}
				if got != nil {
					waiterDone <- *got
				}
			}()
			time.Sleep(200 * time.Millisecond) // 沉降窗口：确认 waiter 仍挂着

			select {
			case v := <-waiterDone:
				t.Fatalf("ctx-盲 source 未自然返回前，后到者不应完成（它应是 waiter）：got %q", v)
			default:
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("后到者应成为 waiter（不再回源），回源次数 want 1 got %d", got)
			}

			// 放行 source ⇒ leader 与 waiter 都拿到同一结果，flight 键才摘除。
			releaseAll()
			select {
			case v := <-leaderDone:
				if v != "v" {
					t.Fatalf("leader 应拿到 v，got %q", v)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("leader 未完成")
			}
			select {
			case v := <-waiterDone:
				if v != "v" {
					t.Fatalf("waiter 应拿到 v，got %q", v)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("waiter 未完成")
			}
		})
	}
}
