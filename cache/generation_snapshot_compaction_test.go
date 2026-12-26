package cache

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestGenerationSnapshotTombstoneCompaction（#859）：导出守卫路径
// 「GenerationSnapshot → Del → 触发墓碑压缩 → SetIfUnchanged」必须判等失败
// （保守放弃回填），压缩不得让旧快照重新等于空键世代令牌。
func TestGenerationSnapshotTombstoneCompaction(t *testing.T) {
	ctx := context.Background()
	c := NewLocalCache(LocalConfig[int]{TTL: time.Minute, NoBackgroundSweep: true})
	t.Cleanup(func() { _ = c.Close(ctx) })

	gen, err := c.GenerationSnapshot(ctx, "k")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	if gen != 0 {
		t.Fatalf("冷 key 快照应为 0，got %d", gen)
	}

	// 写后失效：Del 造墓碑。
	if delErr := c.Del(ctx, "k"); delErr != nil {
		t.Fatalf("Del: %v", delErr)
	}
	// 造足够多墓碑触发压缩（判据 len(gens) > 2*len(data)+64）。
	for i := 0; i < 200; i++ {
		if delErr := c.Del(ctx, fmt.Sprintf("tomb-%d", i)); delErr != nil {
			t.Fatalf("Del tomb: %v", delErr)
		}
	}
	c.Sweep(ctx)

	ok, err := c.SetIfUnchanged(ctx, "k", ptr(42), gen)
	if err != nil {
		t.Fatalf("SetIfUnchanged: %v", err)
	}
	if ok {
		t.Fatalf("Del 发生在捕获之后，SetIfUnchanged 仍放行——失效被击穿")
	}

	// 压缩后新捕获的快照在无写的情况下照常放行。
	gen2, err := c.GenerationSnapshot(ctx, "k2")
	if err != nil {
		t.Fatalf("GenerationSnapshot: %v", err)
	}
	if ok, err := c.SetIfUnchanged(ctx, "k2", ptr(7), gen2); !ok || err != nil {
		t.Fatalf("压缩后新快照应照常放行: ok=%v err=%v", ok, err)
	}
}
