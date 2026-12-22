package kv

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestLocalMaxEntriesLRU 上限淘汰：先回收已过期，仍超限按 LRU 从最久未
// 访问端淘汰——最近访问的 key 与刚写入的 key 必须存活。
func TestLocalMaxEntriesLRU(t *testing.T) {
	now := time.Unix(1767225600, 0)
	ls := NewLocalStore(WithClock(func() time.Time { return now }), WithNoSweep(), WithMaxEntries(3))
	t.Cleanup(func() { _ = ls.Close(context.Background()) })
	ctx := context.Background()

	for _, k := range []string{"a", "b", "c"} {
		if err := ls.SetString(ctx, k, k, 0); err != nil {
			t.Fatal(err)
		}
	}
	// 访问 a ⇒ a 变最近；b 成最久未访问。
	if _, found, _ := ls.GetString(ctx, "a"); !found {
		t.Fatal("a 应命中")
	}
	if err := ls.SetString(ctx, "d", "d", 0); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]bool{"a": true, "b": false, "c": true, "d": true} {
		if _, found, _ := ls.GetString(ctx, k); found != want {
			t.Errorf("key %q found = %v, want %v", k, found, want)
		}
	}
}

// TestLocalMaxEntriesExpiredFirst 超限时先回收已过期条目（过期的 c 腾位，
// 未过期的 abde 全保留）。
func TestLocalMaxEntriesExpiredFirst(t *testing.T) {
	now := time.Unix(1767225600, 0)
	ls := NewLocalStore(WithClock(func() time.Time { return now }), WithNoSweep(), WithMaxEntries(4))
	t.Cleanup(func() { _ = ls.Close(context.Background()) })
	ctx := context.Background()

	if err := ls.SetString(ctx, "a", "a", 0); err != nil {
		t.Fatal(err)
	}
	if err := ls.SetString(ctx, "b", "b", 0); err != nil {
		t.Fatal(err)
	}
	if err := ls.SetString(ctx, "c", "c", time.Second); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if err := ls.SetString(ctx, "d", "d", 0); err != nil {
		t.Fatal(err)
	}
	if err := ls.SetString(ctx, "e", "e", 0); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a", "b", "d", "e"} {
		if _, found, _ := ls.GetString(ctx, k); !found {
			t.Errorf("key %q 不应被淘汰", k)
		}
	}
	if _, found, _ := ls.GetString(ctx, "c"); found {
		t.Error("过期的 c 不应复活")
	}
}

// TestLocalSweep 手动清扫回收过期条目并返回回收数。
func TestLocalSweep(t *testing.T) {
	now := time.Unix(1767225600, 0)
	ls := NewLocalStore(WithClock(func() time.Time { return now }), WithNoSweep())
	t.Cleanup(func() { _ = ls.Close(context.Background()) })
	ctx := context.Background()

	if err := ls.SetString(ctx, "ttl", "v", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := ls.SetString(ctx, "perm", "v", 0); err != nil {
		t.Fatal(err)
	}
	if ls.Sweep() != 0 {
		t.Fatal("未过期时清扫应回收 0")
	}
	now = now.Add(2 * time.Second)
	if n := ls.Sweep(); n != 1 {
		t.Fatalf("应回收 1 个过期条目, got %d", n)
	}
	if _, found, _ := ls.GetString(ctx, "perm"); !found {
		t.Fatal("永久键不应被清扫")
	}
}

// TestLocalDefaultSweepRuns 后台清扫默认开启（WithSweepInterval 20ms 加速
// 验证 goroutine 真在跑）。
func TestLocalDefaultSweepRuns(t *testing.T) {
	ls := NewLocalStore(WithSweepInterval(20 * time.Millisecond))
	t.Cleanup(func() { _ = ls.Close(context.Background()) })
	ctx := context.Background()
	if err := ls.SetString(ctx, "k", "v", 30*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, found, _ := ls.GetString(ctx, "k"); !found {
			return // 后台清扫已回收
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("后台清扫 2s 内未回收过期条目")
}

// TestLocalClose 关闭语义（Close(ctx) error + sync.Once 幂等）：停止后台
// 清扫、清空条目；重复 Close 返回 nil；关闭后全部 Store 操作返回 ErrClosed。
func TestLocalClose(t *testing.T) {
	ctx := context.Background()
	ls := NewLocalStore(WithSweepInterval(time.Hour))
	if err := ls.SetString(ctx, "k", "v", 0); err != nil {
		t.Fatalf("Close 前应可写: %v", err)
	}
	if err := ls.Close(ctx); err != nil {
		t.Fatalf("首次 Close 应返回 nil: %v", err)
	}
	if err := ls.Close(ctx); err != nil {
		t.Fatalf("重复 Close 应幂等返回 nil: %v", err)
	}
	if n := ls.Sweep(); n != 0 {
		t.Fatalf("Close 后 Sweep 应恒为 0, got %d", n)
	}
	if _, found, err := ls.GetString(ctx, "k"); !errors.Is(err, ErrClosed) || found {
		t.Fatalf("Close 后 GetString 应 ErrClosed, got found=%v err=%v", found, err)
	}
	if err := ls.SetString(ctx, "k", "v", 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("Close 后 SetString 应 ErrClosed, got %v", err)
	}
	if n, err := ls.Del(ctx, "k"); !errors.Is(err, ErrClosed) || n != 0 {
		t.Fatalf("Close 后 Del 应 ErrClosed, got n=%d err=%v", n, err)
	}
	if _, found, err := ls.HGetString(ctx, "h", "f"); !errors.Is(err, ErrClosed) || found {
		t.Fatalf("Close 后 HGetString 应 ErrClosed, got found=%v err=%v", found, err)
	}
	if err := ls.HSet(ctx, "h", "f", "v"); !errors.Is(err, ErrClosed) {
		t.Fatalf("Close 后 HSet 应 ErrClosed, got %v", err)
	}
	if n, err := ls.HDel(ctx, "h", "f"); !errors.Is(err, ErrClosed) || n != 0 {
		t.Fatalf("Close 后 HDel 应 ErrClosed, got n=%d err=%v", n, err)
	}
	if ok, err := ls.Expire(ctx, "k", time.Minute); !errors.Is(err, ErrClosed) || ok {
		t.Fatalf("Close 后 Expire 应 ErrClosed, got ok=%v err=%v", ok, err)
	}
}

// TestLocalMaxEntriesOverwriteNoEviction 回归：容量满时覆盖已有 key 不得
// 误淘汰无关 key（此前 evictLocked 先执行、且按 len>=max 驱逐，覆盖也会踢
// 掉 LRU 尾端）。SetString 与 HSet 两条写路径同判。
func TestLocalMaxEntriesOverwriteNoEviction(t *testing.T) {
	ctx := context.Background()

	t.Run("SetString", func(t *testing.T) {
		ls := NewLocalStore(WithNoSweep(), WithMaxEntries(2))
		t.Cleanup(func() { _ = ls.Close(ctx) })
		if err := ls.SetString(ctx, "A", "a", 0); err != nil {
			t.Fatal(err)
		}
		if err := ls.SetString(ctx, "B", "b1", 0); err != nil {
			t.Fatal(err)
		}
		if err := ls.SetString(ctx, "B", "b2", 0); err != nil {
			t.Fatal(err)
		}
		if v, found, err := ls.GetString(ctx, "A"); err != nil || !found || v != "a" {
			t.Fatalf("覆盖 B 不应淘汰 A: got (%q, %v, %v)", v, found, err)
		}
		if v, found, err := ls.GetString(ctx, "B"); err != nil || !found || v != "b2" {
			t.Fatalf("B 应更新为 b2: got (%q, %v, %v)", v, found, err)
		}
	})

	t.Run("HSet", func(t *testing.T) {
		ls := NewLocalStore(WithNoSweep(), WithMaxEntries(2))
		t.Cleanup(func() { _ = ls.Close(ctx) })
		if err := ls.HSet(ctx, "A", "f", "a"); err != nil {
			t.Fatal(err)
		}
		if err := ls.HSet(ctx, "B", "f", "b1"); err != nil {
			t.Fatal(err)
		}
		if err := ls.HSet(ctx, "B", "f", "b2"); err != nil {
			t.Fatal(err)
		}
		if v, found, err := ls.HGetString(ctx, "A", "f"); err != nil || !found || v != "a" {
			t.Fatalf("覆盖 B 不应淘汰 A: got (%q, %v, %v)", v, found, err)
		}
		if v, found, err := ls.HGetString(ctx, "B", "f"); err != nil || !found || v != "b2" {
			t.Fatalf("B.f 应更新为 b2: got (%q, %v, %v)", v, found, err)
		}
	})
}
