package locallock

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/oekit/pkg/distlock"
)

// fakeClock 是测试时钟：固定 T0，Advance 手动步进（TTL 与超时确定性）。
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Unix(1767225600, 0)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// TestTryLockAcquireAndContention 抢锁/争用：首次成功、二次
// ErrLockNotAcquired；ownerID 互异。
func TestTryLockAcquireAndContention(t *testing.T) {
	fc := newFakeClock()
	l, err := New(WithClock(fc.Now))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	o1, err := l.TryLock(ctx, "job", time.Minute)
	if err != nil {
		t.Fatalf("TryLock 应成功: %v", err)
	}
	o2, err := l.TryLock(ctx, "job", time.Minute)
	if !errors.Is(err, distlock.ErrLockNotAcquired) || o2 != "" {
		t.Fatalf("争用应 ErrLockNotAcquired, got (%q,%v)", o2, err)
	}
	if o1 == "" || o1 == o2 {
		t.Fatalf("ownerID 应非空且互异, got %q", o1)
	}
	// 不同 key 互不影响。
	if _, err := l.TryLock(ctx, "job2", time.Minute); err != nil {
		t.Fatalf("不同 key 应成功: %v", err)
	}
}

// TestTTLExpiryTakeover TTL 死线：过期后他人可接管；陈旧持有者 Unlock 得
// ErrLockNotHeld（「只有持有人能释放」+「过期即失效」双底线）。
func TestTTLExpiryTakeover(t *testing.T) {
	fc := newFakeClock()
	l, err := New(WithClock(fc.Now))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	stale, err := l.TryLock(ctx, "k", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	fc.Advance(2 * time.Second) // 过期
	// 新持有者接管成功。
	fresh, err := l.TryLock(ctx, "k", time.Minute)
	if err != nil {
		t.Fatalf("过期后应可接管: %v", err)
	}
	if fresh == stale {
		t.Fatal("新 ownerID 应与陈旧者互异")
	}
	// 陈旧持有者 Unlock ⇒ ErrLockNotHeld 且不动新租约。
	if err := l.Unlock(ctx, "k", stale); !errors.Is(err, distlock.ErrLockNotHeld) {
		t.Fatalf("陈旧持有者 Unlock 应 ErrLockNotHeld, got %v", err)
	}
	if o, err := l.TryLock(ctx, "k", time.Minute); !errors.Is(err, distlock.ErrLockNotAcquired) {
		t.Fatalf("新租约不应被动过, got (%q,%v)", o, err)
	}
	// 正主 Unlock 成功。
	if err := l.Unlock(ctx, "k", fresh); err != nil {
		t.Fatalf("正主 Unlock 应成功: %v", err)
	}
	if _, err := l.TryLock(ctx, "k", time.Minute); err != nil {
		t.Fatalf("释放后应可再抢: %v", err)
	}
}

// TestLockBlockingTimeout Lock 阻塞面：timeout<=0 = 单次尝试；deadline 是
// 严格上界（redisx#178 口径，到点不再投递）。用真实时钟——假时钟不动时
// remaining 永不缩减，Lock 的 deadline 封口永不触发（would hang）；假时钟
// 只留给 TTL 过期语义（见 TestTTLExpiryTakeover）。
func TestLockBlockingTimeout(t *testing.T) {
	l, err := New(WithRetryInterval(20 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := l.TryLock(ctx, "k", time.Second); err != nil {
		t.Fatal(err)
	}
	// timeout<=0 ⇒ 单次尝试即超时。
	if _, err := l.Lock(ctx, "k", time.Second, 0); !errors.Is(err, distlock.ErrLockTimeout) {
		t.Fatalf("timeout=0 应单次尝试后超时, got %v", err)
	}
	// deadline 到点封口：睡过剩余时间不再尝试。
	if _, err := l.Lock(ctx, "k", time.Second, 50*time.Millisecond); !errors.Is(err, distlock.ErrLockTimeout) {
		t.Fatalf("deadline 应返回超时, got %v", err)
	}
	// ctx 取消随时打断。
	cctx, cancel := context.WithCancel(ctx)
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()
	if _, err := l.Lock(cctx, "k", time.Second, 10*time.Second); !errors.Is(err, distlock.ErrLockTimeout) {
		t.Fatalf("ctx 取消应返回超时, got %v", err)
	}
}

// TestLockAcquiresAfterRelease 阻塞 Lock 在持锁者释放后拿到锁（真实时间
// 等待，50ms 重试间隔）。
func TestLockAcquiresAfterRelease(t *testing.T) {
	l, err := New(WithRetryInterval(20 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := l.TryLock(ctx, "k", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(80 * time.Millisecond)
		_ = l.Unlock(ctx, "k", owner)
	}()
	got, err := l.Lock(ctx, "k", time.Minute, 2*time.Second)
	if err != nil {
		t.Fatalf("释放后阻塞 Lock 应成功: %v", err)
	}
	if err := l.Unlock(ctx, "k", got); err != nil {
		t.Fatalf("Unlock: %v", err)
	}
}

// TestConcurrentSingleWinner 并发正确性：N 个 goroutine 抢同一把锁，任一
// 时刻只有一人持锁（互斥不变量，-race 盯）。
func TestConcurrentSingleWinner(t *testing.T) {
	l, err := New(WithRetryInterval(5 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const n = 16
	var winners sync.Map
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			owner, err := l.TryLock(ctx, "hot", time.Minute)
			if err == nil {
				winners.Store(owner, true)
			}
		}()
	}
	wg.Wait()
	count := 0
	winners.Range(func(_, _ any) bool { count++; return true })
	if count != 1 {
		t.Fatalf("并发争用必须恰好一人持锁, got %d", count)
	}
}

// TestConstructorValidation 构造期校验：非正重试间隔 fail-fast。
func TestConstructorValidation(t *testing.T) {
	if _, err := New(WithRetryInterval(0)); err == nil {
		t.Fatal("非正重试间隔应构造期拒绝")
	}
	if _, err := New(WithRetryInterval(-time.Second)); err == nil {
		t.Fatal("负重试间隔应构造期拒绝")
	}
	if _, err := New(); err != nil {
		t.Fatalf("缺省构造应成功: %v", err)
	}
}

// TestTryLockInvalidTTL ttl<=0 拒绝（后端同律）。
func TestTryLockInvalidTTL(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for _, ttl := range []time.Duration{0, -time.Second} {
		if _, err := l.TryLock(context.Background(), "k", ttl); err == nil {
			t.Fatalf("ttl=%v 应拒绝", ttl)
		}
	}
	if err := l.Unlock(context.Background(), "k", ""); !errors.Is(err, distlock.ErrLockNotHeld) {
		t.Fatalf("空 ownerID Unlock 应 ErrLockNotHeld, got %v", err)
	}
}

// TestSweep 过期租约的显式回收口。
func TestSweep(t *testing.T) {
	fc := newFakeClock()
	l, err := New(WithClock(fc.Now))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, k := range []string{"a", "b"} {
		if _, err := l.TryLock(ctx, k, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if l.Sweep() != 0 {
		t.Fatal("未过期时清扫应回收 0")
	}
	fc.Advance(2 * time.Second)
	if n := l.Sweep(); n != 2 {
		t.Fatalf("应回收 2 个过期租约, got %d", n)
	}
	if o, err := l.TryLock(ctx, "a", time.Minute); err != nil {
		t.Fatalf("清扫后应可再抢: %v", err)
	} else if o == "" {
		t.Fatal("ownerID 不应为空")
	}
}

// 编译期钉住：实现 distlock.Locker。
var _ distlock.Locker = (*Locker)(nil)

// TestFallbackOwnerID_UniqueWithinProcess（#913）：crypto/rand 失败时的回退
// 凭据必须兑现注释声称的不变量「单进程内互异」。旧实现取
// hex(time.Now().String())[:32]——恰是时间串前 16 字节（年-月-日 时:分，
// 分钟分辨率），同一分钟内两次调用逐字节相同，Unlock 只比字符串相等 ⇒
// 跨 key 互解。连续取 1000 次（必在同一分钟内）断言全异且非空。
func TestFallbackOwnerID_UniqueWithinProcess(t *testing.T) {
	const n = 1000
	seen := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		id := fallbackOwnerID()
		if id == "" {
			t.Fatalf("第 %d 次回退凭据为空", i)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("第 %d 次回退凭据碰撞: %q（同一进程内必须互异）", i, id)
		}
		seen[id] = struct{}{}
	}
}

// TestFallbackOwnerID_ConcurrentUnique：并发取回退凭据同样互异（原子计数器，
// -race 盯）。
func TestFallbackOwnerID_ConcurrentUnique(t *testing.T) {
	const workers, perWorker = 16, 200
	out := make(chan string, workers*perWorker)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				out <- fallbackOwnerID()
			}
		}()
	}
	wg.Wait()
	close(out)
	seen := make(map[string]struct{}, workers*perWorker)
	for id := range out {
		if _, dup := seen[id]; dup {
			t.Fatalf("并发回退凭据碰撞: %q", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("凭据数 = %d, want %d", len(seen), workers*perWorker)
	}
}
