package cache

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSingleFlightCache_InvalidationGuardForwarding 装饰器必须转发
// InvalidationGuard（GenerationSnapshot/SetIfUnchanged）：包装 LocalCache 后
// 世代守卫语义不丢；内层不具备能力时 fail-loud 返回
// ErrInvalidationGuardUnsupported（不退化为无条件 Set/假成功）。
func TestSingleFlightCache_InvalidationGuardForwarding(t *testing.T) {
	ctx := context.Background()
	inner := NewLocalCache(LocalConfig[string]{TTL: time.Minute, NoBackgroundSweep: true})
	t.Cleanup(func() { _ = inner.Close(ctx) })
	sf := NewSingleFlightCache(inner)

	gen, err := sf.GenerationSnapshot(ctx, "k")
	if err != nil {
		t.Fatalf("GenerationSnapshot 转发出错: %v", err)
	}
	written, err := sf.SetIfUnchanged(ctx, "k", ptr("v"), gen)
	if err != nil || !written {
		t.Fatalf("世代未变应放行写入，got (%v, %v)", written, err)
	}
	if got, hit, err := sf.GetEx(ctx, "k"); err != nil || !hit || got == nil || *got != "v" {
		t.Fatalf("转发写入后应读回 v，got (%v, %v, %v)", got, hit, err)
	}
	// 写入推进世代后，旧快照必须被拒（条件写入语义确实穿透到内层）。
	if written, err := sf.SetIfUnchanged(ctx, "k", ptr("stale"), gen); err != nil || written {
		t.Fatalf("旧世代快照应被拒，got (%v, %v)", written, err)
	}

	// 内层不支持 InvalidationGuard：显式哨兵错误，不能静默假成功。
	unsupported := NewSingleFlightCache[string](&noPeekInner{values: map[string]*string{}})
	if _, err := unsupported.GenerationSnapshot(ctx, "k"); !errors.Is(err, ErrInvalidationGuardUnsupported) {
		t.Fatalf("GenerationSnapshot 应报 ErrInvalidationGuardUnsupported，got %v", err)
	}
	if ok, err := unsupported.SetIfUnchanged(ctx, "k", ptr("v"), 0); ok || !errors.Is(err, ErrInvalidationGuardUnsupported) {
		t.Fatalf("SetIfUnchanged 应报 ErrInvalidationGuardUnsupported，got (%v, %v)", ok, err)
	}
}

type closeFailingInner struct {
	*noPeekInner
	err   error
	calls int
}

func (c *closeFailingInner) Close(context.Context) error {
	c.calls++
	return c.err
}

// TestSingleFlightCache_ClosePersistsFirstError 重复 Close 必须继续返回首次
// Close 的错误（此前 sync.Once.Do 只执行一次，后续调用返回 nil 把首次错误吞掉）。
func TestSingleFlightCache_ClosePersistsFirstError(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("close boom")
	inner := &closeFailingInner{
		noPeekInner: &noPeekInner{values: map[string]*string{}},
		err:         boom,
	}
	sf := NewSingleFlightCache[string](inner)

	if err := sf.Close(ctx); !errors.Is(err, boom) {
		t.Fatalf("首次 Close 应返回内层错误，got %v", err)
	}
	if err := sf.Close(ctx); !errors.Is(err, boom) {
		t.Fatalf("重复 Close 应仍返回首次错误（不得吞掉），got %v", err)
	}
	if inner.calls != 1 {
		t.Fatalf("内层 Close 只应被调用一次，got %d", inner.calls)
	}
}

// TestLocalCache_ClearInvalidatesInFlightBackfill 阻塞 Source 时序回归：
// Source 执行期间 Clear，释放后旧回填（真值与 null marker 两路径）都不得
// 写回已清空的缓存。修复前 Clear 只重置 gens：从未写过的 key Source 前
// 捕获 gen=0、Clear 后复查仍为 0 ⇒ 误判未失效、旧值重新灌回缓存。
func TestLocalCache_ClearInvalidatesInFlightBackfill(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		val  string // 空串=Source 返回 nil（null marker 路径）
	}{
		{"真值回填", "stale"},
		{"null marker 回填", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			c := NewLocalCache(LocalConfig[string]{
				TTL:               time.Minute,
				NoBackgroundSweep: true,
				Source: func(ctx context.Context, _ string) (*string, error) {
					close(started)
					<-release
					if tc.val == "" {
						return nil, nil
					}
					v := tc.val
					return &v, nil
				},
			})
			defer func() { _ = c.Close(ctx) }()

			type loadRes struct {
				v   *string
				err error
			}
			done := make(chan loadRes, 1)
			go func() {
				v, err := c.GetOrLoad(ctx, "k")
				done <- loadRes{v, err}
			}()
			<-started

			c.Clear()
			close(release)
			res := <-done
			if res.err != nil {
				t.Fatalf("GetOrLoad 出错: %v", res.err)
			}
			if tc.val == "" {
				if res.v != nil {
					t.Fatalf("Source 返回 nil 应得 nil，got %v", *res.v)
				}
			} else if res.v == nil || *res.v != tc.val {
				t.Fatalf("本次调用仍应拿到 Source 取到的值 %q，got %v", tc.val, res.v)
			}

			// Clear 之后的旧回填必须被丢弃：缓存保持缺席。
			if v, hit, err := c.GetEx(ctx, "k"); err != nil || hit {
				t.Fatalf("Clear 后旧回填不得写入缓存，got (v=%v, hit=%v, err=%v)", v, hit, err)
			}
			if n := c.Size(); n != 0 {
				t.Fatalf("Clear 后缓存应保持为空，Size=%d", n)
			}
		})
	}
}

// TestLocalCache_ClearInvalidatesFreshGenerationSnapshot Clear 也必须使
// 从未写过的 key 捕获的 0 值世代快照失效（SetIfUnchanged 复查必败）。
func TestLocalCache_ClearInvalidatesFreshGenerationSnapshot(t *testing.T) {
	ctx := context.Background()
	c := NewLocalCache(LocalConfig[string]{TTL: time.Minute, NoBackgroundSweep: true})
	t.Cleanup(func() { _ = c.Close(ctx) })

	gen, err := c.GenerationSnapshot(ctx, "fresh")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	if gen != 0 {
		t.Fatalf("初始从未写过的 key 快照应为 0，got %d", gen)
	}
	c.Clear()
	if written, err := c.SetIfUnchanged(ctx, "fresh", ptr("stale"), gen); err != nil || written {
		t.Fatalf("Clear 后 0 快照必须失效，got (%v, %v)", written, err)
	}
	if v, hit, _ := c.GetEx(ctx, "fresh"); hit {
		t.Fatalf("失效快照不得写入缓存，got %v", v)
	}
}
