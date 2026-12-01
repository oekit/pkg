// Package besteffort 提供「弃子限时」执行原语：到点向调用方返回超时，
// fn 在后台 goroutine 继续至自然完成。
//
// 生命周期: Experimental——首个生产消费方（distlock 释放纪律）刚落地，API 面
// 未经过第二轮消费方打磨；晋升见 api-lifecycle.yaml 理由段。
//
// # 为什么存在（redisx#296 基准裁决）
//
// go-redis v9 在 Options.ContextTimeoutEnabled=false（默认）时，调用方
// ctx 的 deadline **打不断在途 socket 读**——WithTimeout(100ms) 对黑洞
// 连接实际阻塞整段 ReadTimeout（实测 100ms 声明 → 5.0s 返回）。此类
// 「context 感知只是装饰」的调用面（redis 解锁、慢盘 IO）用裸 WithTimeout
// 做限时是虚构的：本包以弃子模式给调用方**真实**的墙钟上界。
//
// # 契约
//
//   - 到点返回 ErrTimeout（errors.Is 可判定，含 op 名），fn 继续跑；
//   - 取消不是失败（矩阵裁决口径）：caller ctx 在到点前取消/到期 → 返回
//     ctx.Err()（context.Canceled / context.DeadlineExceeded，
//     contextx.IsCancellation 判真），与到点的 *TimeoutError（判 false）
//     **单义可辨**——取消走静默收场，到点才走失败/降级路径；
//   - 结果偏向：fn 的结果与取消/到点同刻就绪时返回真实结果（async.Handle
//     的矩阵惯例——结果已就位时放弃等待，不该虚构出失败）；
//   - fn 收到的 ctx 与 caller 取消状态解耦（WithoutCancel：取值保留、
//     取消不传播——fn 是「继续执行」语义，不该被 caller 的放弃殃及），
//     fn 自身的上界由底层约束（socket ReadTimeout / 语句超时）兜底。
//     嵌套语义由此定死：fn 内部再嵌本包 Do 时，内层收到的仍是
//     WithoutCancel 链（Done()==nil），内层 Do 的取消分支**永不可达**——
//     「弃子套弃子」只剩内层 timer 上界，没有取消结局；
//   - fn 的 goroutine 在到点后**不可回收**：占用 1 goroutine + 底层资源
//     至自然完成（go-redis 黑洞形态实测 ≈ ReadTimeout；弃子不泄漏——
//     ReadTimeout 必到——但短时限高频调用会把堆积窗口放大到 ReadTimeout
//     量级，调用方自行评估）。弃子后无人接收（本 API 无 join 面）：fn 的
//     结果（含 error 与 panic 收编）在弃子后丢弃，**调用方须保证底层资源
//     活过弃子窗口**——弃子窗口必须短于后端 ReadTimeout 与进程关停时的
//     资源关闭序（bootstrap 先关后端再等弃子窗口结束，会把在途 fn 腰斩
//     成真泄漏）。fn 内 panic 就地收编为 error 返回（不会打死进程）。
//   - fn 内部不要再依赖 caller ctx 的取消（那会立刻自弃）；需要读取消
//     态做协作退出时用 ctx.Err() 判 Done 不成立（本包已解耦）。
//
// 典型消费方：分布式锁释放（调用方 ctx 已取消时 DEL 仍要发出去——取消
// 的 ctx 会让后端在发命令前就返回 Canceled，锁变孤儿阻塞到 TTL）。
package besteffort

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oekit/pkg/contextx"
	pkgerrors "github.com/oekit/pkg/errors"
)

// ErrTimeout 是「弃子限时到点」的哨兵：errors.Is(err, ErrTimeout) 判定。
// 底层操作此后仍在后台继续（不回滚、不撤销）。
var ErrTimeout = errors.New("besteffort: deadline reached, operation abandoned in background")

// TimeoutError 携带 op 名的到点错误（errors.Is 兼容 ErrTimeout）。
type TimeoutError struct {
	Op string
}

func (e *TimeoutError) Error() string { return fmt.Sprintf("besteffort: %s: %v", e.Op, ErrTimeout) }
func (e *TimeoutError) Unwrap() error { return ErrTimeout }

// outcome 是 fn 的完成信号（弃子后无人接收，缓冲 1 防 goroutine 悬挂）。
type outcome struct {
	err error
}

// preferResult 是「结果与取消/到点同刻就绪时偏向结果」的非阻塞补看
// （concurrency/async Handle.Wait/WaitUpTo 的矩阵惯例）：select 已命中
// 取消/到点分支，但 fn 的结果可能恰在同时落位——先补看一眼，抢到真实
// 结果就返回结果（结果已就位时放弃等待不该虚构出失败），抢不到才落回
// 原结局。select 语义保证判定确定：有通信可进行时只在可进行的通信间
// 择一，default 仅在无通信可进行时兜底——结果在位必命中，不靠运气。
func preferResult(done <-chan outcome, orElse func() error) error {
	select {
	case out := <-done:
		return out.err
	default:
	}
	return orElse()
}

// Do 以弃子限时执行 fn。三种结局：
//
//  1. fn 在 timeout 内完成 → 返回 fn 的 error（含 panic 收编）；
//  2. 到点 → 返回 *TimeoutError，fn 后台继续；
//  3. ctx 在到点前取消/到期 → 返回 ctx.Err()，fn 后台继续（调用方放弃
//     不改变「操作要发出去」的语义——这正是弃子模式的存在理由）。
//
// 结局 2/3 在 fn 结果同刻就绪时偏向结果（见 preferResult），不虚构失败；
// 取消与到点单义可辨：errors.Is(err, context.Canceled / context.
// DeadlineExceeded) 判取消，errors.Is(err, ErrTimeout) 判到点，两者互斥
// （contextx.IsCancellation 只对前者判真）。
//
// timeout <= 0 视为编程错误 panic（构造期 fail-fast 仓规；「不限时」不是
// 本包的语义，直接同步调 fn 即可）。
func Do(ctx context.Context, timeout time.Duration, op string, fn func(ctx context.Context) error) error {
	if timeout <= 0 {
		panic(fmt.Sprintf("besteffort: %s: timeout 必须 > 0（不限时请直接调用 fn，弃子模式无此语义）", op))
	}
	ctx = contextx.OrBackground(ctx)

	done := make(chan outcome, 1) // 弃子后无人接收，缓冲防 goroutine 悬挂

	go func() {
		defer func() {
			if r := recover(); r != nil {
				// panic 收编单源（#381，errors.Recovered）：panic 值是 error
				// 时身份不丢（errors.Is/As 穿透 PanicError 直达原始错误），
				// 栈与类型信息由 PanicError 携带；op 前缀经 Wrapf 追加——
				// 与 cache/internal/singleflight 收编点同口径，不再用 %v
				// 把 panic 值拍平成纯文本。
				done <- outcome{err: pkgerrors.Wrapf(pkgerrors.Recovered(r), "besteffort: %s: fn panic", op)}
			}
		}()
		// fn 的 ctx：取值保留、取消/到期不传播（WithoutCancel）——fn 是
		// 「继续执行」语义。
		done <- outcome{err: fn(context.WithoutCancel(ctx))}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case out := <-done:
		return out.err
	case <-ctx.Done():
		// 取消不是失败：返回 ctx.Err()（Canceled/DeadlineExceeded），不是
		// TimeoutError——取消与到点必须单义可辨（矩阵裁决口径）。
		return preferResult(done, ctx.Err)
	case <-timer.C:
		return preferResult(done, func() error { return &TimeoutError{Op: op} })
	}
}
