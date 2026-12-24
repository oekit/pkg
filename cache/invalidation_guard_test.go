package cache

// InvalidationGuard 可选能力接口的 LocalCache 实现语义测试（2026-12-02 第七轮
// 审计·数据族 条目 1）：#200 私有世代机制的导出形态——组合层（如 data/twolevel
// 的 L1 回填）在构造期强制要求并持有（缺失即 fail-fast 拒绝装配）。本文件钉实现契约：捕获-条件写入的放行/放弃
// 两分支与「纯无操作」副作用零容忍。失效交错回归见 invalidation_race_test.go。

import (
	"context"
	"testing"
	"time"
)

// guardNewCache 构造被测 LocalCache（TTL 有限，写路径推进世代）。
// NoBackgroundSweep：世代守卫语义不依赖清扫协程，关闭它让本文件的缓存
// 不留后台件——goroutine 计数型测试（local_extra_test.go）对前序测试
// 遗留的「已 Close、尚未退出」的清扫协程敏感。
func guardNewCache(t *testing.T) *LocalCache[string] {
	t.Helper()
	c := NewLocalCache(LocalConfig[string]{TTL: time.Minute, NoBackgroundSweep: true})
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// TestLocalCache_InvalidationGuard_SetIfUnchanged_WritesWhenUnchanged
// 世代未变（捕获后无任何写）⇒ 放行写入，语义与 Set 同口径（默认 TTL）。
func TestLocalCache_InvalidationGuard_SetIfUnchanged_WritesWhenUnchanged(t *testing.T) {
	ctx := context.Background()
	c := guardNewCache(t)

	gen, err := c.GenerationSnapshot(ctx, "k")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}

	written, err := c.SetIfUnchanged(ctx, "k", ptr("v0"), gen)
	if err != nil {
		t.Fatalf("SetIfUnchanged: %v", err)
	}
	if !written {
		t.Fatal("世代未变时应放行写入")
	}
	got, hit, err := c.GetEx(ctx, "k")
	if err != nil || !hit || got == nil || *got != "v0" {
		t.Fatalf("SetIfUnchanged 后应可读回 v0，got (%v, %v, %v)", got, hit, err)
	}
}

// TestLocalCache_InvalidationGuard_SetIfUnchanged_AbortsAfterDel
// 捕获后 Del（写后失效）⇒ 放弃写入（纯无操作），条目保持缺席。
func TestLocalCache_InvalidationGuard_SetIfUnchanged_AbortsAfterDel(t *testing.T) {
	ctx := context.Background()
	c := guardNewCache(t)

	gen, err := c.GenerationSnapshot(ctx, "k")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	if err = c.Del(ctx, "k"); err != nil {
		t.Fatalf("Del: %v", err)
	}

	written, err := c.SetIfUnchanged(ctx, "k", ptr("stale"), gen)
	if err != nil {
		t.Fatalf("SetIfUnchanged: %v", err)
	}
	if written {
		t.Fatal("快照后发生过 Del（世代推进）⇒ 必须放弃写入")
	}
	if got, hit, _ := c.GetEx(ctx, "k"); hit {
		t.Fatalf("放弃写入是纯无操作，条目应保持缺席，got %v", got)
	}
}

// TestLocalCache_InvalidationGuard_SetIfUnchanged_AbortsAfterOverwrite
// 捕获后覆盖写（SetWithTTL 推进世代）⇒ 放弃写入，新值不被旧快照回写覆盖。
func TestLocalCache_InvalidationGuard_SetIfUnchanged_AbortsAfterOverwrite(t *testing.T) {
	ctx := context.Background()
	c := guardNewCache(t)

	vNew := "new"
	if err := c.SetWithTTL(ctx, "k", &vNew, time.Minute); err != nil {
		t.Fatalf("SetWithTTL: %v", err)
	}
	gen, err := c.GenerationSnapshot(ctx, "k")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	// 快照之后又发生一次覆盖写（世代再次推进）
	vNewer := "newer"
	if err = c.SetWithTTL(ctx, "k", &vNewer, time.Minute); err != nil {
		t.Fatalf("SetWithTTL second: %v", err)
	}

	written, err := c.SetIfUnchanged(ctx, "k", ptr("stale"), gen)
	if err != nil {
		t.Fatalf("SetIfUnchanged: %v", err)
	}
	if written {
		t.Fatal("快照后发生过覆盖写 ⇒ 必须放弃写入")
	}
	got, _, err := c.GetEx(ctx, "k")
	if err != nil || got == nil || *got != "newer" {
		t.Fatalf("新值不得被旧快照回写覆盖，got (%v, %v)", got, err)
	}
}

// TestLocalCache_InvalidationGuard_FreshKeyZeroGeneration
// 从未写过的 key 快照为 0 值 Generation（合法）：捕获 0 后 key 仍无任何写
// ⇒ 写入放行；Del 造墓碑（世代推进）后同样 0 快照 ⇒ 放弃。
func TestLocalCache_InvalidationGuard_FreshKeyZeroGeneration(t *testing.T) {
	ctx := context.Background()
	c := guardNewCache(t)

	gen, err := c.GenerationSnapshot(ctx, "fresh")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	if gen != 0 {
		t.Fatalf("从未写过的 key 快照应为 0 值 Generation，got %d", gen)
	}
	if written, _ := c.SetIfUnchanged(ctx, "fresh", ptr("v0"), gen); !written {
		t.Fatal("捕获 0 后 key 仍无任何写 ⇒ 写入放行")
	}

	// 0 快照 + Del 墓碑：世代推进 ⇒ 放弃（失效语义对首次加载同样生效）
	gen0, _ := c.GenerationSnapshot(ctx, "another")
	if err := c.Del(ctx, "another"); err != nil {
		t.Fatalf("Del: %v", err)
	}
	if written, _ := c.SetIfUnchanged(ctx, "another", ptr("v0"), gen0); written {
		t.Fatal("0 快照在 Del 墓碑后必须放弃写入")
	}
}

// TestLocalCache_InvalidationGuard_ClearAbortsCapturedGeneration
// Clear 重置世代表：捕获过旧世代（>0）的快照判等必败 ⇒ 放弃写入
// （与 Clear 的回源复查语义一致；genSeq 单调不复用）。
func TestLocalCache_InvalidationGuard_ClearAbortsCapturedGeneration(t *testing.T) {
	ctx := context.Background()
	c := guardNewCache(t)

	v := "v0"
	if err := c.Set(ctx, "k", &v); err != nil {
		t.Fatalf("Set: %v", err)
	}
	gen, err := c.GenerationSnapshot(ctx, "k")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	c.Clear()
	if written, _ := c.SetIfUnchanged(ctx, "k", ptr("stale"), gen); written {
		t.Fatal("Clear 后捕获过的世代判等必败 ⇒ 必须放弃写入")
	}
}
