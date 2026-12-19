package locallock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/oekit/pkg/distlock"
	"github.com/oekit/pkg/errors"
)

// defaultRetryInterval 是 Lock 阻塞重试的缺省等待间隔（与 redisx/distlock
// 同基准）。
const defaultRetryInterval = 100 * time.Millisecond

// lease 是单把锁的租约：持有人凭据 + 死线。expired 判定到点即逝
// （now >= deadline）。
type lease struct {
	ownerID  string
	deadline time.Time
}

func (l *lease) expired(now time.Time) bool { return !now.Before(l.deadline) }

// Locker 是 distlock.Locker 的单进程内存实现。零值不可用，用 [New] 构造；
// 并发安全（单一互斥锁，临界区只有 map 操作）。TTL 过期走惰性判定——
// 过期租约在下次 TryLock/Unlock 触达该 key 时回收，没有后台清扫
// （锁 key 的数量由业务有界性保证，不为假想规模加 goroutine）。
type Locker struct {
	mu            sync.Mutex
	leases        map[string]*lease
	nowFn         func() time.Time
	retryInterval time.Duration
}

// Option 是 New 的函数选项。
type Option func(*Locker)

// WithRetryInterval 设置 Lock 阻塞重试的等待间隔（缺省 100ms）。非正值
// 构造期拒绝 fail-fast——零/负间隔进 Lock 循环就是忙等。
func WithRetryInterval(d time.Duration) Option {
	return func(l *Locker) { l.retryInterval = d }
}

// WithClock 注入时钟（缺省 time.Now），供 TTL 过期与超时重试获得确定性
// 测试。nil 显式回退缺省时钟。
func WithClock(f func() time.Time) Option {
	return func(l *Locker) {
		if f != nil {
			l.nowFn = f
		}
	}
}

// New 构造单进程 Locker。
func New(opts ...Option) (*Locker, error) {
	l := &Locker{
		leases:        make(map[string]*lease),
		nowFn:         time.Now,
		retryInterval: defaultRetryInterval,
	}
	for _, opt := range opts {
		opt(l)
	}
	if l.retryInterval <= 0 {
		return nil, errors.Newf("locallock: retry interval must be positive, got %v", l.retryInterval)
	}
	return l, nil
}

// randomOwnerID 生成 128-bit 随机持有人凭据（hex）。凭据唯一性是 Unlock
// 「只有持有人能释放」校验的根基。
func randomOwnerID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败在正常系统上不发生；回退时间戳兜底（可辨的
		// 弱凭据仍满足「单进程内互异」）。
		return hex.EncodeToString([]byte(time.Now().String()))[:32]
	}
	return hex.EncodeToString(b[:])
}

// sweepExpiredLocked 回收过期租约（调用方持锁），返回回收数。
func (l *Locker) sweepExpiredLocked(now time.Time) int {
	removed := 0
	for k, le := range l.leases {
		if le.expired(now) {
			delete(l.leases, k)
			removed++
		}
	}
	return removed
}

// Sweep 手动回收全部过期租约（锁 key 数量大的场景的显式内存口）。
func (l *Locker) Sweep() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sweepExpiredLocked(l.nowFn())
}

// TryLock 实现 [distlock.Locker.TryLock]：非阻塞单次尝试。ttl<=0 构造期
// 口径拒绝（与 redisx/etcdx 后端同律）；锁被占用返回 ErrLockNotAcquired；
// 过期租约当场回收并接管。
func (l *Locker) TryLock(_ context.Context, key string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errors.Newf("locallock: ttl must be positive, got %v", ttl)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.nowFn()
	if le, ok := l.leases[key]; ok && !le.expired(now) {
		return "", distlock.ErrLockNotAcquired
	}
	ownerID := randomOwnerID()
	l.leases[key] = &lease{ownerID: ownerID, deadline: now.Add(ttl)}
	return ownerID, nil
}

// Lock 实现 [distlock.Locker.Lock]：带超时的阻塞重试。timeout 是严格上界
// （redisx#178 口径：到点后不再投递新的抢锁尝试）；timeout<=0 = 单次非
// 阻塞尝试（两后端对齐面）；ctx 取消随时打断等待并返回 ErrLockTimeout
// （与后端通信错误不同——单进程无通信故障，取消即没拿到）。
func (l *Locker) Lock(ctx context.Context, key string, ttl, timeout time.Duration) (string, error) {
	ownerID, err := l.TryLock(ctx, key, ttl)
	if err == nil {
		return ownerID, nil
	}
	if !errors.Is(err, distlock.ErrLockNotAcquired) {
		return "", err
	}
	if timeout <= 0 {
		return "", distlock.ErrLockTimeout
	}
	deadline := l.nowFn().Add(timeout)
	for {
		wait := l.retryInterval
		if remaining := deadline.Sub(l.nowFn()); remaining <= 0 {
			// deadline 封口：不再投递新尝试（redisx#178 语义）。
			return "", distlock.ErrLockTimeout
		} else if wait > remaining {
			wait = remaining
		}
		select {
		case <-ctx.Done():
			return "", distlock.ErrLockTimeout
		case <-time.After(wait):
		}
		ownerID, err := l.TryLock(ctx, key, ttl)
		if err == nil {
			return ownerID, nil
		}
		if !errors.Is(err, distlock.ErrLockNotAcquired) {
			return "", err
		}
	}
}

// Unlock 实现 [distlock.Locker.Unlock]：ownerID 必须匹配当前有效租约。
// 锁不存在 / 已过期（他人可接管）/ 已易主 ⇒ ErrLockNotHeld（调用方不得
// 继续假装持有）；匹配 ⇒ 删除并返回 nil。
func (l *Locker) Unlock(_ context.Context, key, ownerID string) error {
	if ownerID == "" {
		return distlock.ErrLockNotHeld
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.nowFn()
	le, ok := l.leases[key]
	if !ok || le.expired(now) || le.ownerID != ownerID {
		// 过期租约顺手回收（他人接管的前置）。
		if ok && le.expired(now) {
			delete(l.leases, key)
		}
		return distlock.ErrLockNotHeld
	}
	delete(l.leases, key)
	return nil
}
