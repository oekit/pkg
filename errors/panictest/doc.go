// Package panictest 是 PanicError 载体的共享契约测试套件。
//
// 矩阵内存在三个 panic→error 收编载体：pkg/errors.PanicError（规范载体，
// errors.Recovered / errors.RecoverTo 产出）、core/chain.PanicError
// （chain.Recovery / chain.Timeout 产出）与 concurrency/async.PanicError
// （RunSafe* / NewPanicError 产出）。三者类型不同、Stack 字段形态不同
// （[]byte / string）、Error() 文案的扩展不同，但对调用方可观测的语义必须
// 一致：error 接口、文案含 panic 值文本、errors.As 可判定、panic 值身份、
// 非空栈、nil / typed-nil 安全，以及 panic 值本身是 error 时身份可穿透。
//
// 本包把这些语义固化为 [Run]：各仓在自己的 _test.go 里注入捕获/构造/取值
// 闭包（见 [Checks]），任一侧漂移立即单仓红。套件只依赖标准库——不 import
// 任何载体包，因此可被三仓同时消费而不产生依赖方向问题。
//
// 先例：pkg/singleflighttest、pkg/cache/cachetest。
//
// 生命周期: Experimental——测试件接口面随载体收编演进而长，不背兼容承诺
// （与 cache/cachetest 同口径）；定级理由见 api-lifecycle.yaml。
package panictest
