package locallock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oekit/pkg/contextx"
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

// fallbackOwnerPrefix 是 crypto/rand 不可用时的进程级前缀：pid + 进程启动
// 时刻（区分同机不同进程 / 同进程重启），进程内互异由 fallbackOwnerSeq 保证。
var fallbackOwnerPrefix = strconv.FormatInt(int64(os.Getpid()), 16) + "-" +
	strconv.FormatInt(time.Now().UnixNano(), 16) + "-"

// fallbackOwnerSeq 是回退凭据的原子单调计数（进程内必然互异）。
var fallbackOwnerSeq atomic.Uint64

// fallbackOwnerID 是 crypto/rand 失败时的持有人凭据回退（#913）：进程级前缀 +
// 进程内原子单调计数拼接，同一进程内每次调用互异。旧实现取
// hex(time.Now().String())[:32]，恰是时间字符串前 16 字节（年-月-日 时:分，
// 分钟分辨率）——同一分钟内所有回退凭据逐字节相同，Unlock 只做字符串相等
// 比较 ⇒ 跨 key 互解，注释声称的「单进程内互异」不成立。凭据唯一性是 Unlock
// 「只有持有人能释放」的根基，回退路径不得依赖时钟分辨率。
func fallbackOwnerID() string {
	return fallbackOwnerPrefix + strconv.FormatUint(fallbackOwnerSeq.Add(1), 16)
}

// randomOwnerID 生成 128-bit 随机持有人凭据（hex）。凭据唯一性是 Unlock
// 「只有持有人能释放」校验的根基；crypto/rand 失败时回退 fallbackOwnerID
// （进程内严格互异，不再降级为分钟级时间戳）。
func randomOwnerID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败在正常系统上不发生（受限容器 / seccomp）；回退
		// 凭据仍满足「单进程内互异」（见 fallbackOwnerID，#913）。
		return fallbackOwnerID()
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
//
// ctx 已取消/超时（ctx.Err() != nil）时不获锁，返回 ctx.Err()（#853，与
// Redis/etcd 后端把 ctx 交给存储调用后不获锁的语义一致）；nil ctx 按
// context.Background 归一（contextx.OrBackground）。
func (l *Locker) TryLock(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errors.Newf("locallock: ttl must be positive, got %v", ttl)
	}
	ctx = contextx.OrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return "", err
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
//
// ctx 接收面归一：nil ctx 按 context.Background 处理（contextx.OrBackground，
// #858——竞争路径此前直接 <-ctx.Done() 对 nil 接口 panic）；ctx 已取消时不
// 进入首次抢锁（#853）。
func (l *Locker) Lock(ctx context.Context, key string, ttl, timeout time.Duration) (string, error) {
	ctx = contextx.OrBackground(ctx)
	if ctx.Err() != nil {
		return "", distlock.ErrLockTimeout
	}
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
		remaining := deadline.Sub(l.nowFn())
		if remaining <= 0 {
			// deadline 封口：不再投递新尝试（redisx#178 语义）。
			return "", distlock.ErrLockTimeout
		}
		wait := l.retryInterval
		if wait > remaining {
			wait = remaining
		}
		select {
		case <-ctx.Done():
			return "", distlock.ErrLockTimeout
		case <-time.After(wait):
		}
		// 睡醒后复查 deadline（#876）：wait 被钳到 remaining 时恰在 deadline
		// 上睡醒，不复查会直接投递一次到点后的 TryLock——「到点后不再投递
		// 新尝试」的严格上界被突破。
		if deadline.Sub(l.nowFn()) <= 0 || ctx.Err() != nil {
			return "", distlock.ErrLockTimeout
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
// 继续假装持有）；匹配 ⇒ 删除并返回 nil。nil ctx 与其它入口同口径接受
// （本操作不消费 ctx，归一后不使用）。
func (l *Locker) Unlock(ctx context.Context, key, ownerID string) error {
	_ = contextx.OrBackground(ctx)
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
