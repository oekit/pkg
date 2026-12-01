package distlock

import (
	"context"
	"log/slog"
	"time"

	"github.com/oekit/pkg/besteffort"

	"github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/internal/logkv"
)

// distlockLogger 取当前默认 slog logger（带 component 标签）。必须在调用
// 时取，不能是包级 var（包级 var 在 init 阶段求值，早于 main 里的
// slog.SetDefault——cache 包同款教训）。pkg 零内部依赖，不用 logx 门面。
func distlockLogger() *slog.Logger {
	return slog.Default().With("component", "distlock")
}

// WithLock 是便捷包装：加锁 → 执行 fn → 自动释放锁（etcdx#123 的单源实现，
// redisx/etcdx 两仓的 WithLock wave 2 改为薄委托本函数）。
//
// 使用 Lock（带超时重试）获取锁；获取失败（含 ErrLockTimeout）直接返回
// 错误、fn 不执行。释放走 [ReleaseUncancelable]：**持锁期 caller ctx 取消
// 不吞释放动作**（WithoutCancel 语义与历史背景见包文档）。释放失败只记
// 日志不覆盖 fn 的返回值——分布式锁释放失败可能导致孤儿锁直到 TTL 过期，
// 记录日志便于运维定位，但业务结果不该被释放故障顶掉（租约/TTL 到期是
// 后端安全网）。
//
// 弃子纪律的配套要求（besteffort.Do 无 join 面，释放命令弃子后在后台
// 继续跑）：bootstrap 关停序应晚于弃子窗口——先等 [ReleaseTimeout] 量级
// 的弃子窗口走完，再关后端资源，在途释放才不会被腰斩成真孤儿锁。
func WithLock(ctx context.Context, locker Locker, key string, ttl, timeout time.Duration, fn func() error) error {
	ownerID, err := locker.Lock(ctx, key, ttl, timeout)
	if err != nil {
		return errors.Wrapf(err, "lock %s", key)
	}
	defer func() {
		// 返回值刻意丢弃（ReleaseUncancelable 内部已记 Warn）：释放失败不
		// 覆盖 fn 的结果——孤儿锁由 TTL/租约到期兜底，业务结果优先。
		_ = ReleaseUncancelable(ctx, locker, key, ownerID)
	}()
	return fn()
}

// ReleaseTimeout 是释放动作的缺省上界（#428）：WithoutCancel 之上再叠
// 3s 超时，防 etcd/redis 半开连接下 Unlock 永久挂起。导出供各后端
// （redisx/etcdx distlock）对齐同一纪律——此前 3s 常量在 redisx 与本包
// 各持一份、etcdx 直调 Unlock 则完全没有上界（2026-12-01 数据族审计
// 条目 6：同接口换后端「defer unlock(ctx) 是否安全」答案不一致）。
const ReleaseTimeout = 3 * time.Second

// releaseTimeout 保留可注入形态（测试注入更短上界用），缺省同
// ReleaseTimeout；包内 var 而非 const 正为此让路。
var releaseTimeout = ReleaseTimeout

// ReleaseUncancelable 用与 caller ctx 取消状态解耦的 context 释放锁并记录
// 失败（WithLock 与后端包自组 WithLock 共用的释放纪律单源）。
//
// 为什么要 WithoutCancel：fn 执行期间 ctx 到期（timeout 参数存在的意义）时，
// 取消的 ctx 会让后端在发解锁命令前就返回 context.Canceled，DEL/租约撤销
// 永不执行——锁变孤儿，其他实例阻塞到 TTL 过期。解耦由 besteffort.Do
// 承担：fn 收到的 ctx 即 WithoutCancel 形态（取值如鉴权信息原样保留、只
// 剥离取消信号，Go 1.21+），fn 直接消费入参即可，不要再自组二次包装
// （WithoutCancel(WithoutCancel(ctx)) 是形骸化）。
//
// ⚠️ 上界与不可取消不互斥（#428）：WithoutCancel 只剥取消信号，**deadline
// 一并剥掉了**——裸 WithoutCancel 的 Unlock 永不超时。上界由弃子限时
// besteffort.Do 承担（redisx#296：裸 WithTimeout 对 go-redis 默认配置是
// 虚构的——caller deadline 打不断在途 socket 读，实测 3s 声明阻塞到
// ReadTimeout 整数倍；弃子到点向调用方返回真实超时，释放命令后台继续），
// errors.Is(err, besteffort.ErrTimeout) 判定到点。
//
// 释放失败记 Warn（component=distlock）并返回错误；调用方（WithLock）只记
// 日志不覆盖 fn 结果，需要区分处理的场景可直接消费返回值。
func ReleaseUncancelable(ctx context.Context, locker Locker, key, ownerID string) error {
	// redisx#296 基准裁决：go-redis 默认（ContextTimeoutEnabled=false）丢弃
	// caller deadline——裸 WithTimeout 上界对黑洞连接是虚构的（实测 3s 声明
	// 突破到 ReadTimeout 整数倍）。限时改弃子模式（besteffort.Do）：到点向
	// 调用方返回真实超时，释放命令在后台继续至自然完成（socket ReadTimeout
	// 兜底）；释放失败照旧「只记日志、租约/TTL 到期兜底」。
	err := besteffort.Do(ctx, releaseTimeout, "distlock.release", func(fnCtx context.Context) error {
		// fnCtx 即 besteffort.Do 传入的 WithoutCancel(ctx)（取值保留、取消
		// 不传播）——直接消费，不再自组二次包装。
		return locker.Unlock(fnCtx, key, ownerID)
	})
	if err != nil {
		distlockLogger().Warn("distlock unlock failed", "key", key, "owner", ownerID, logkv.ErrKey, err)
	}
	return err
}
