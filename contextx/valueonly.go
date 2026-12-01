package contextx

import (
	"context"
	"time"
)

// valueOnly 只透传 Value 的轻量 ctx 包装：Done 恒为 nil（对其接收将永久
// 阻塞，select 语义上等于"永不取消"）、Err 恒为 nil、无 deadline。
type valueOnly struct {
	ctx context.Context
}

func (v valueOnly) Deadline() (time.Time, bool) {
	return time.Time{}, false
}

func (v valueOnly) Done() <-chan struct{} {
	return nil
}

func (v valueOnly) Err() error {
	return nil
}

func (v valueOnly) Value(key any) any {
	return v.ctx.Value(key)
}

// ValueOnlyFrom 返回只保留取值能力的 context.Context：Value 透传 parent，
// 剥离 Done/Err/Deadline——parent 的取消与超时不影响返回的 ctx。
// 适合把请求 ctx 携带的值交给后台任务（配合 async.GoSafe 等），
// 同时切断内部取消的传播。parent 须非 nil（与标准库行为一致）。
//
// Deprecated: 与 stdlib context.WithoutCancel（Go 1.21+）语义逐项等价
// （Value 透传、Done/Err/Deadline 全剥离、nil parent panic）——本符号是
// stdlib 缺位年代的历史复刻，全矩阵生产面已零调用方（pkg/distlock 与
// concurrency/singleflight 均采 WithoutCancel 单源）。新代码一律用
// context.WithoutCancel，存量调用方机械替换即可；退役登记见
// api-lifecycle.yaml symbols 段（2026-12-01 基础族审计：语义重复+宣传
// 失真双重问题）。
func ValueOnlyFrom(parent context.Context) context.Context {
	if parent == nil {
		// 立即 panic（与标准库 context.WithValue 的 nil parent 口径一致）：
		// 不校验的话，nil 会在**后面**某次 Value 调用里炸（nil 接口解引用），
		// 堆栈离「传错了」的原因很远。
		panic("contextx: ValueOnlyFrom(parent) 的 parent 不能为 nil")
	}
	return valueOnly{ctx: parent}
}
