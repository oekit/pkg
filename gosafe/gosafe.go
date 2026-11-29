// Package gosafe 提供最小安全 goroutine 运行器：panic 被 recover 记日志、
// 不带上抛，进程不因后台任务炸掉。
//
// 为什么 pkg 要自带一个（而不复用 concurrency/async.GoSafe 富单源）：
// pkg 是全矩阵零内部依赖的底座，不能反向引 concurrency。2026-11-30 深挖
// 审计前的现状是「pkg/cache 与 timertask 各持一份逐字同构的 ~10 行最小
// 实现」——依赖约束逼出的复制。本包把「最小形态」收编为 pkg 公开原语，
// 同约束的仓引本包即可（timertask 已 require pkg，引它零新增依赖边）；
// 富需求（panic handler 链、任务标签）仍归 concurrency/async。
//
// 出口固定 slog.Default().Error：包级 var 陷阱（init 早于 main 的
// SetDefault）是矩阵已文档化的教训——调用时取，不缓存。
//
// 生命周期: Experimental——可随时改、删、拆，不承诺任何兼容；升级风险自负（判定规则与流程见 docs/api-compat.md，逐包理由见 api-lifecycle.yaml）。
package gosafe

import (
	"log/slog"
	"runtime/debug"
)

// Go 以安全方式运行 fn：fn 的 panic 被 recover 并记 Error 日志（含 panic
// 值与完整栈），goroutine 正常退出。本函数不等待 fn 完成、不返回错误——
// 「后台任务失败要感知」的调用方应在 fn 内部自行上报。
func Go(fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Default().Error("goroutine panic recovered",
					"panic", r, "stack", string(debug.Stack()))
			}
		}()
		fn()
	}()
}
