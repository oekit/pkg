// waitorkill.go —— 限时收尸原语：非阻塞探活 + 超时收刀 + 真死因取回。
//
// # 为什么要有这一件
//
// exec.Cmd 的 Wait() 是「取状态并回收」的**唯一**正确入口（调两次会报错），
// 但它对未退出的子进程是**无超时阻塞**。要「限时收尸」只有一条路：
// goroutine 里 Wait + select 限时——这份样板每个自己管理子进程生命周期的
// 后端都要抄一遍，且有两个易漂移点：goroutine panic 会杀宿主（必须
// [gosafe.Go] 兜底）、超时后必须收刀**再**取（否则 Wait 永远等它退出，
// 「等状态有期限」变成「等退出没期限」）。本件把两个坑一次钉死。
//
// # 为什么不用 Process.Signal(0) 探活
//
// 那样要多一次系统调用，且跨平台语义不一致（windows 上没有 signal 0）。
// 「goroutine Wait + 限时 select」在所有平台行为一致：限时内拿到就是
// 真死因；超时就说明它还活着。
//
// # 调用方契约
//
//   - cmd 必须已 Start（未启动的 cmd 没有 Process——「收尸一个没出生的
//     进程」是调用方 bug，按仓规在入口 fail-fast）；
//   - 本件返回后子进程**必然已被回收**，调用方不得再调 cmd.Wait()；
//   - 超时收刀路径返回的是**本件 Kill 之后的收尾状态**（errno 同 stdlib：
//     被信号终止 = ExitError 且 ExitCode() == -1）——「自然死因」与
//     「我们收的刀」的区分是调用方的语义责任：需要区分时，请用较长的
//     probe 先给自然退出留窗口。
package procx

import (
	"fmt"
	"os/exec"
	"time"

	"github.com/oekit/pkg/gosafe"
)

// WaitOrKill 限时收尸一个子进程：probe 内自然退出 ⇒ 返回 Wait() 的真死因；
// 超时仍活着 ⇒ Kill 收刀，再取收尾状态并回收。
//
//   - probe < 0：panic（仓规：构造期非法值 fail-fast——选项构造点报错，
//     不等到应用点才炸，与 [WithGrace] 同款）；
//   - probe == 0：合法，语义为「无探活窗」——立即 Kill 再取
//     （要无条件收场时用）；
//   - probe > 0：先给自然退出留 probe 的窗口，超时才收刀。
//
// 并发：本件串行使用（一次 WaitOrKill 对应一次收尸）；Wait 的 goroutine
// 经 [gosafe.Go] 兜底，panic 不杀宿主。
func WaitOrKill(cmd *exec.Cmd, probe time.Duration) error {
	if probe < 0 {
		panic(fmt.Sprintf("procx: WaitOrKill: 负探活窗 %v", probe))
	}
	if cmd.Process == nil {
		panic("procx: WaitOrKill: cmd 尚未 Start（没有可收尸的 Process）")
	}
	type outcome struct{ err error }
	ch := make(chan outcome, 1)
	gosafe.Go(func() {
		ch <- outcome{err: cmd.Wait()}
	})
	if probe == 0 {
		// 无探活窗：立即收刀再取（收刀错误无可采取的动作，状态由 Wait 给出）。
		cmd.Process.Kill() //nolint:errcheck // 收刀错误无可采取动作（状态由收尾 Wait 给出）
		return (<-ch).err
	}
	timer := time.NewTimer(probe)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.err
	case <-timer.C:
		// 还活着：收刀，让 goroutine 里的 Wait 尽快返回并回收；
		// 收刀错误无可采取的动作（状态由收尾 Wait 给出），忽略。
		cmd.Process.Kill() //nolint:errcheck // 收刀错误无可采取动作（状态由收尾 Wait 给出）
		return (<-ch).err
	}
}
