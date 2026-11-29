// Package timex 提供常用的时间操作工具函数。
//
// 包含时间戳转换、日期格式化、时区处理、时间段边界
// （BeginningOfX/EndOfX：分/时/日/周/月/季/年）等功能。
//
// # Clock 统一时钟抽象（测试债 foundation）
//
// Clock 接口 + SystemClock 真实实现（clock.go）：时间源与计时原语统一抽象，
// 与 stdlib 计时原语逐字同形（Timer.C 字段 + Stop/Reset、Ticker.C/Stop），
// time.After/NewTimer/NewTicker 调用点可机械替换；测试侧注入
// timex/clocktest.FakeClock 确定性驱动（全矩阵两套互不兼容 FakeClock 的
// 收敛基座）。
//
// # 包内依赖纪律（成文，原为无出处的口头约束）
//
// timex 顶层包**零包内依赖**（不 import 本仓其他包，保持叶子工具形态）：
// SleepContext 的 nil ctx 兜底因此是 contextx.OrBackground 的同口径内联
// 而非引用——改动 OrBackground 语义时此处需人工同步。cron 子包不受本纪律
// 约束（已依赖 pkg/errors）；clocktest 子包反向 import 本包（Clock 接口），
// 同样不受本纪律约束。
// 生命周期: Stable——同一 minor 线内只允许 additive 变更（新增导出符号 / 新增方法且给零值默认实现 / 新增错误值）；跨 minor 的破坏性变更须先降级并公告（判定规则与流程见 docs/api-compat.md，逐包理由见 api-lifecycle.yaml）。
package timex
