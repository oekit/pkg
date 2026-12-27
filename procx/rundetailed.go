package procx

import (
	"context"
	stderrors "errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/oekit/pkg/contextx"
	"github.com/oekit/pkg/gosafe"
	"github.com/oekit/pkg/stringx"

	"github.com/oekit/pkg/errors"
)

// maxChildStdout RunDetailed 执行族的 stdout/stderr 采集上限（异常命令刷屏
// 防内存放大；stream-json 事件量大，比可配的 WithOutputLimit 缺省口径放宽）。
const maxChildStdout = 8 << 20 // 8MB

// killGrace RunDetailed 执行族超时/取消后 TERM 整组到 SIGKILL 的宽限期。
// 与 Run 形态的 defaultGrace（5s）是两套口径：本族服务 agent CLI（要求
// 快速止损），Run 服务通用托管（给清理留足时间）。
const killGrace = 3 * time.Second

// RunDetailed 执行族的 sentinel 错误：调用方可 errors.Is 分类（超时/被取消）。
var (
	// ErrTimeout 运行超过 RunRequest.Timeout 被终止。
	ErrTimeout = errors.New("执行超时")
	// ErrCanceled 运行被调用方 context 取消。
	ErrCanceled = errors.New("执行被取消")
)

// defaultTimeout RunDetailed 单次执行缺省超时。
const defaultTimeout = 10 * time.Minute

// execCLI 进程组执行外部命令（照抄 Argus adapter_cli 生产范式，自
// oagentkit/runtime procx 下沉单源，pkg#284 决策 + 跨 org procx 双源收敛）：
// Setpgid 建组 → ctx 取消/超时走与 Run 同源的 escapee-aware 整树终止
// （terminateTree：TERM 整组 + 跨组逃逸后代 → grace 轮询 → KILL，
// cmd.Cancel；unix）/ Job Object 整树终止（windows）→ Wait 返回后兜底
// KILL 整组清残留孙进程。grace 由 RunRequest.Grace 归一（0 = killGrace）。
// maxStdout stdout 采集上限（0 = maxChildStdout 缺省）。
// 分工：newGroupCmd 建组与杀组纪律 / startAndWait 启动写 stdin 并收割 /
// classifyWait 错误语义 / noteTruncated 截断留痕。
func execCLI(ctx context.Context, dir string, argv []string, env []string,
	timeout, grace time.Duration, onLine func(string), maxStdout int, stdin []byte) (RunResult, error) {

	if len(argv) == 0 {
		return RunResult{ExitCode: -1}, fmt.Errorf("procx: 命令为空")
	}
	// argv[0] 只允许是可执行名：以 "-" 开头会被 exec 层之下的参数解析当选项
	// （argument injection）；来自装配配置的越界即配置错误，fail-fast
	if strings.HasPrefix(argv[0], "-") {
		return RunResult{ExitCode: -1}, fmt.Errorf("procx: 非法可执行名 %q", argv[0])
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd, group := newGroupCmd(cctx, dir, argv, env, grace)

	outLimit := maxStdout
	if outLimit <= 0 {
		outLimit = maxChildStdout
	}
	outBuf, errBuf := &cappedBuffer{limit: outLimit}, &cappedBuffer{limit: maxChildStdout}
	var lineW *lineWriter
	var lineCb func(string)
	if onLine == nil {
		cmd.Stdout = outBuf
	} else {
		lineCb = guardOnLine(onLine) // 回调 panic 库层收编（runtime#70）
		lineW = &lineWriter{buf: outBuf, onLine: lineCb}
		cmd.Stdout = lineW
	}
	cmd.Stderr = errBuf

	waitErr, err := startAndWait(cmd, stdin, group, argv[0])
	if err != nil {
		return RunResult{ExitCode: -1}, err
	}
	// 行缓冲收尾（放在错误判断之前）：失败路径的流尾事件同样要 flush——
	// mimo 的 error JSON / kimi 的最后一行可能无尾换行，claude 的 result
	// 事件到达后进程仍可能非零退出，"result 优先"策略依赖这里救回结果。
	// flush 也走同一个 panic 守卫（runtime#70）——它在调用方 goroutine 上，
	// 但纪律只有一份：外部回调缺陷一律收编，不靠调用方自觉 recover。
	if lineCb != nil && len(lineW.partial) > 0 && !lineW.overflow {
		lineCb(string(lineW.partial))
		lineW.partial = nil
	}

	// 截断留痕在**所有**返回路径之前统一盖上（runtime#38）：此前只有成功路径
	// 过 noteTruncated，非零退出/超时/取消路径裸返 out —— 失败现场被裁剪到
	// maxStdout 却没有任何标记，排障时把「截断导致看不到结论」误读成
	// 「命令没输出结论」。截断**事实**同步透出（procx#92）：cappedBuffer
	// truncated 是唯一事实源，尾部人读留痕与结构化布尔同源于它——文案只是
	// 排障面，不再是机器契约。
	res := RunResult{
		Stdout:          noteTruncated(string(outBuf.buf), outBuf.truncated, outLimit, "stdout"),
		Stderr:          noteTruncated(string(errBuf.buf), errBuf.truncated, maxChildStdout, "stderr"),
		StdoutTruncated: outBuf.truncated,
		StderrTruncated: errBuf.truncated,
	}
	if waitErr != nil {
		// ErrWaitDelay：leader 已成功退出，但遗留的后台孙进程仍握 stdout 写端，
		// WaitDelay 到点强关管道所致（os/exec 语义：Cancel 未被调用 + 退出成功时
		// 才返回）。组已被 startAndWait 兜底 SIGKILL 清理——这是一次成功执行，
		// 不是失败（npm 类包装器守护化后台进程曾把成功跑整体误判为失败；
		// 第六轮审计）。成功特判的**完整条件**见 waitDelayIsBenign。
		if waitDelayIsBenign(ctx, cctx, waitErr) {
			res.ExitCode = 0
			return res, nil
		}
		res.ExitCode = exitStatus(waitErr)
		return res, classifyWait(ctx, cctx, argv[0], waitErr, errBuf, timeout)
	}
	res.ExitCode = 0
	return res, nil
}

// waitDelayIsBenign 报告 ErrWaitDelay 是否属于「成功执行 + 孙进程握管道」的
// 良性形态（runtime#35）。
//
// 三个条件缺一不可：
//   - waitErr 是 exec.ErrWaitDelay（否则本次失败与 WaitDelay 无关）；
//   - ctx.Err() == nil：调用方没取消（自己取消的 deadline 也归 ErrCanceled，
//     那是一次被中止的执行，不是成功）；
//   - cctx.Err() == nil：**本地 Timeout 没到**。这一条此前缺失，而它恰是
//     ErrWaitDelay 最可能出现的时刻——leader 恰在本地超时点以 0 退出、孙进程
//     仍握管道时，`ctx`（调用方 ctx）确实是干净的，只有 `cctx`（WithTimeout
//     派生）已 DeadlineExceeded。只看 ctx ⇒ 被超时终止的执行被上报为
//     「exit 0 成功」，ErrTimeout 语义整条丢失，调用方以为命令跑完了。
//
// 为什么单独成函数：这个判据的正确性取决于「两个 ctx 分别代表谁」，而
// 端到端的竞态窗口（超时点与 leader 退出点重合）无法用真实进程稳定复现——
// 把判据抽出来才能用构造的 ctx 逐条钉死，e2e 用例只管良性路径仍绿。
func waitDelayIsBenign(ctx, cctx context.Context, waitErr error) bool {
	return stderrors.Is(waitErr, exec.ErrWaitDelay) && ctx.Err() == nil && cctx.Err() == nil
}

// startAndWait 启动 + 托管进程树 + 异步喂 stdin + 收割（含失败兜底清树）。
// 返回的 err 仅启动/托管期失败（未跑到 Wait）；waitErr 为 Wait 结果。
func startAndWait(cmd *exec.Cmd, stdin []byte, group processGroup, name string) (waitErr error, err error) {
	// StdinPipe 必须在 Start 之前建（os/exec 守卫：进程启动后 StdinPipe 报错，
	// 后建等于把 payload 丢进 /dev/null——子进程实际读到空 stdin）
	var stdinPipe io.WriteCloser
	if stdin != nil {
		pipe, perr := cmd.StdinPipe()
		if perr != nil {
			return nil, fmt.Errorf("procx: stdin 管道建立失败: %w", perr)
		}
		stdinPipe = pipe
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("procx: 启动 %s 失败: %w", name, err)
	}
	// 托管紧跟 Start：windows 要拿到 pid 才能把进程放进 Job（早于 Start 没有
	// pid），而 unix 的 Setpgid 已在 Start 时生效，故这里对 unix 是空操作。
	// 托管失败一律致命——不托管就兑现不了「整树收场」，故先杀再 Wait 回收，
	// 不让一个不受管的进程树跑在后台。
	if aerr := group.attach(); aerr != nil {
		// 托管失败一律致命。先走平台 kill（unix 整组 SIGKILL / windows
		// Job），再以 cmd.Process.Kill 兜底——windows attach 失败时 Job
		// 尚未建立，仅靠 group.kill 可能不触及直接子进程，Wait 会永久挂起
		// （进程仍活着）。直接进程强杀兜底保证 Wait 必然可回收。
		_ = group.kill(killForceful)
		if cmd.Process != nil {
			if kerr := cmd.Process.Kill(); kerr != nil && aerr == nil {
				aerr = kerr
			}
		}
		_ = cmd.Wait()
		return nil, aerr
	}
	// 先于 Wait 注册：无论 Wait 成功还是失败，平台资源（windows 的 Job 句柄）
	// 与可能残留的孙进程都必须收口。
	defer group.close()
	if stdinPipe != nil {
		// 异步写：子进程不读 stdin 且长寿时，同步 Write 会满管道阻塞到超时才进
		// Wait，错误分类被拖死。进程退出/被杀后 Write 得 EPIPE 自然收口。
		// 安全 goroutine 单源 pkg/gosafe.Go（同仓底座原语；此前包内私写第二份
		// 「最小 GoSafe」且立论「pkg 没有 logger 面」已失真——gosafe 用 stdlib slog，
		// 同 module 零依赖红线内。timertask 同构问题已按此路径收编）。
		gosafe.Go(func() {
			_, _ = stdinPipe.Write(stdin)
			_ = stdinPipe.Close()
		})
	}
	waitErr = cmd.Wait()
	if waitErr != nil {
		// 兜底清树：leader 已死，这里清的是 TERM 宽限后仍未退出的孙进程
		_ = group.kill(killForceful)
	}
	return waitErr, nil
}

// classifyWait 把 Wait 错误翻译成调用方可 errors.Is 的语义（取消/超时/失败+stderr 尾巴）。
func classifyWait(ctx, cctx context.Context, name string, waitErr error, errBuf *cappedBuffer, timeout time.Duration) error {
	tail := tailSnippet(string(errBuf.buf), 400)
	switch {
	// 本地 Timeout 先判（runtime#63）：调用方恰在本地超时落定之后才 cancel
	// 时，ctx.Err() 与本地 deadline 同时非 nil，真实超时必须报 ErrTimeout——
	// 旧判据 ctx.Err() 优先把这条边界整条吞成 ErrCanceled，调用方按
	// ErrTimeout 重试 / 按 ErrCanceled 放弃的分派走错分支。
	// 两个 ctx 同为 DeadlineExceeded 时谁是肇事发判据见 localDeadlineFired。
	case stderrors.Is(cctx.Err(), context.DeadlineExceeded) && localDeadlineFired(ctx, cctx):
		return fmt.Errorf("procx: %s %w（%s）", name, ErrTimeout, timeout)
	case ctx.Err() != nil: // 调用方主动取消（含调用方自己的 deadline）
		return fmt.Errorf("procx: %s %w: %w", name, ErrCanceled, ctx.Err())
	default:
		return fmt.Errorf("procx: %s 执行失败: %w: %s", name, waitErr, strings.TrimSpace(tail))
	}
}

// localDeadlineFired 报告 cctx 的 DeadlineExceeded 是否出自**本地 Timeout**
// （本地预算耗尽）而非调用方自己的 deadline 经 parent 传播（runtime#63）。
//
// 两者在 cctx.Err() 上同形（都是 DeadlineExceeded），但语义相反：调用方的
// deadline 更早时，WithDeadline 退化为对 parent 的 cancel 拷贝（cctx.Deadline()
// 与 parent 相等），那是一次被调用方中止的执行，归 ErrCanceled（沿用既有
// 语义）；本地 deadline 是两者中较早、真正到点的那一个时才是 ErrTimeout。
// 判据：parent 无 deadline，或 parent deadline 晚于 cctx deadline（本地的
// 先到点）。两者相等（调用方刻意传入同一时刻）时取保守侧——按调用方自己的
// deadline 计，归 ErrCanceled。
func localDeadlineFired(ctx, cctx context.Context) bool {
	parentDeadline, ok := ctx.Deadline()
	cctxDeadline, _ := cctx.Deadline()
	return !ok || parentDeadline.After(cctxDeadline)
}

// tailSnippet 取字符串尾部至多 limit 字节，起点回退到 rune 边界。
//
// 判据单源 stringx.TruncTailBytes（#720 收编：与下游 runtime 的 TruncateTail
// 三副本归一）。回退只会让尾巴更短（最多少一个 rune），不会越过 limit。
func tailSnippet(s string, limit int) string {
	out, _ := stringx.TruncTailBytes(s, limit)
	return out
}

// noteTruncated 超限截断时在对应流尾部留痕（调用方可见「有内容被丢」）。
// stream 是实际被截断的流名（"stdout"/"stderr"，runtime#122）：stderr 复用了
// 同一函数后文案曾把流名写死成 stdout，排障者被指向错误的采集配置。
func noteTruncated(out string, truncated bool, limit int, stream string) string {
	if !truncated {
		return out
	}
	return out + fmt.Sprintf("\n…（%s 超过 %d 字节上限，已截断）", stream, limit)
}

// Executor 执行面的可换缝：本地进程组执行（缺省）与远程执行（沙箱服务等）
// 共享同一请求/结果形状。**本包只认协议，不认实现**（pkg 零第三方依赖红线）
// ——远程实现由宿主提供（如 OpenSandbox 沙箱执行器），本包不引任何客户端。
//
// 实现契约（与本地执行同源，缺一即在消费侧语义分叉）：
//
//   - 超时/被取消分别返回 ErrTimeout/ErrCanceled（errors.Is 可判）；
//   - 非零退出返回 error（含 stderr 尾巴）且 RunResult.ExitCode 一并携带；
//   - 截断事实走 StdoutTruncated/StderrTruncated 布尔（不靠文案）；
//   - OnLine 逐行补发一次（顺序不乱）：调用方的流式解析判据挂在它上面；
//     回调 panic 须自行收编（与 lineWriter 同纪律——不得反噬宿主进程）。
//     远程执行面的补发时点不保证「读取中」（常见为执行结束后按序补发），
//     流式**体验**可降级，逐行一次的**判据**不许缺。
type Executor interface {
	// Exec 执行一次外部命令。req 已由 RunDetailed 归一（Timeout 缺省已补、
	// Env 已按 ChildEnv 白名单解析为实值 K=V）。
	Exec(ctx context.Context, req RunRequest) (RunResult, error)
}

// RunRequest 独立进程执行请求（RunDetailed 执行族）：只要进程组托管纪律的
// 调用方使用（acpx 各 CLI agent 适配器经 acpx.runCLI 复用同一纪律）。
type RunRequest struct {
	// Argv 可执行 + 参数（argv 直传，无 shell、无注入面）。
	Argv []string
	// Dir 工作目录（空 = 继承当前进程）。
	Dir string
	// Env 子进程环境白名单（按名从当前进程透传；含 "=" 按 KEY=VALUE 字面），
	// 叠加在 [ChildEnv] 基础集之上——绝不全量继承。工具自身的配置目录键
	// （如 CLAUDE_CONFIG_DIR）在调用点按名显式声明。
	Env []string
	// Timeout 单次执行超时（0 = 10 分钟缺省；负数非法，RunDetailed 返回
	// error，fail-fast——与 Grace 的负数口径一致）。
	Timeout time.Duration
	// Grace 取消/超时后的优雅终止宽限（0 = killGrace 3 秒缺省）。与 Run 形态
	// WithGrace 同口径：宽限内每 10ms 探活，树死干净立即收手；到期仍有幸存者
	// SIGKILL 整树（unix 含跨组逃逸后代）；windows 无优雅档，宽限只兜
	// WaitDelay 管道收口。负数非法（RunDetailed 返回 error，fail-fast）。
	Grace time.Duration
	// OnLine 可选 stdout 按行回调（nil = 只缓冲；回调在读取 goroutine 中执行，
	// 不得阻塞；单行超 maxLineLen 会被丢弃）。回调 panic 由库层收编（runtime#70）：
	// 本次执行后续行不再回调、stdout 全文仍采集兜底，宿主进程不受影响——
	// 「不得 panic」不再是宿主进程的生死线，但仍是纪律（panic 后行回调丢失）。
	OnLine func(string)
	// MaxStdout stdout 采集上限（0 = 8MB 缺省；负数非法，RunDetailed 返回
	// error，fail-fast——与 Grace / Timeout 的负数口径一致）。
	MaxStdout int
	// Stdin 可选：启动后写入子进程 stdin 并关闭（hookx 等交互式协议用）。
	// 子进程不读 stdin 提前退出时写入失败静默容忍（printf 类命令无害）。
	Stdin []byte
	// Executor 可换执行面（nil = 本地进程组执行，缺省；契约见 Executor）。
	// 沙箱/远程执行面由宿主注入——本包零第三方依赖，只认协议不认实现。
	Executor Executor
}

// RunResult 结构化执行结果（procx#92）：截断事实与 stdout/stderr 尾部的
// noteTruncated 人读留痕同源于 cappedBuffer truncated——文案保留作排障面，
// 但**不再是机器契约**：fail-closed 守门（tools#94 形态）一律判定布尔字段，
// 不尾缀匹配文案（文案改动即静默失效；CLI 输出恰以该短语收尾即误判）。
type RunResult struct {
	// Stdout / Stderr 采集全文（超限被裁剪 + 尾部人读截断留痕）。
	Stdout string
	Stderr string
	// ExitCode 退出码（启动/托管期失败为 -1）。
	ExitCode int
	// StdoutTruncated / StderrTruncated 截断事实：本次执行对应流超过采集上限、
	// 有内容被丢弃（即使在错误返回路径上也是结构化透出的，对齐 runtime#38
	// 「任何路径都留痕」的结构化版本）。
	StdoutTruncated bool
	StderrTruncated bool
}

// Truncated 汇总截断事实：stdout 或 stderr 任一发生截断即 true。只关心
// 「有没有内容被丢」的 fail-closed 守门用这个，不必逐流判。
func (r RunResult) Truncated() bool {
	return r.StdoutTruncated || r.StderrTruncated
}

// RunDetailed 以进程组纪律执行外部命令，返回结构化 RunResult（含截断事实，
// procx#92）。执行纪律：Setpgid 建组 → 超时/取消 TERM 整组并清扫跨组逃逸
// 后代（与 Run 同一 terminateTree 内核）→ Grace 宽限（缺省 killGrace 3s）
// 后 SIGKILL 整树；错误语义——超时/取消可经 errors.Is(err, ErrTimeout/
// ErrCanceled) 程序化区分，非零退出返回 error（含 stderr 尾巴）且 ExitCode
// 一并携带。
// 环境恒走 [ChildEnv] 白名单（req.Env 为叠加放行项）——待执行目录里的命令可
// 执行任意代码，全量环境等于泄漏宿主凭证；与 Run 形态「缺省继承」的威胁模型
// 区别见包文档。stdout 按行拆分经 [lineWriter]（OnLine 回调 panic 库层收编）。
func RunDetailed(ctx context.Context, req RunRequest) (RunResult, error) {
	// nil ctx 兜底单源（#529/#554）：下游 WithTimeout/CommandContext 对 nil ctx
	// 会 panic；入口归一为 Background，Executor 面收到的 ctx 也恒非 nil。
	ctx = contextx.OrBackground(ctx)
	if req.Grace < 0 {
		return RunResult{ExitCode: -1}, fmt.Errorf("procx: Grace 不能为负数: %v", req.Grace)
	}
	// Timeout 与 Grace 同口径 fail-fast（#917）：负数几乎必然是笔误（如把
	// -time.Second 传进来），此前 timeout <= 0 一律归一为 10 分钟缺省 ⇒
	// 期望「立即失败」的调用反而拿到完整 10 分钟预算把命令跑成功。0 仍是
	// 「取 10 分钟缺省」，负值在派发前拒绝（Executor 面也看不到这次请求）。
	if req.Timeout < 0 {
		return RunResult{ExitCode: -1}, fmt.Errorf("procx: Timeout 不能为负数: %v", req.Timeout)
	}
	// MaxStdout 与 Grace / Timeout 同口径 fail-fast（#929）：负数几乎必然是
	// 笔误（如按「预算 − 开销」算穿成负值、或把 -1 当「不限制」），此前
	// outLimit <= 0 一律归一为 8MB 缺省 ⇒ 非法配置被静默当成缺省档截断，
	// 排障只看到「正常截断」看不到「配置非法」。0 仍是「取 8MB 缺省」，
	// 负值在派发前拒绝（Executor 面也看不到这次请求）。
	if req.MaxStdout < 0 {
		return RunResult{ExitCode: -1}, fmt.Errorf("procx: MaxStdout 不能为负数: %d", req.MaxStdout)
	}
	timeout := req.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	req.Timeout = timeout
	grace := req.Grace
	if grace == 0 {
		grace = killGrace
	}
	req.Grace = grace
	env := ChildEnv(req.Env)
	if req.Executor != nil {
		req.Env = env
		return req.Executor.Exec(ctx, req)
	}
	return execCLI(ctx, req.Dir, req.Argv, env, timeout, grace, req.OnLine, req.MaxStdout, req.Stdin)
}

// newCappedBuffer 测试与 execCLI 共用的限容缓冲构造（limit<=0 → maxChildStdout
// 缺省，runtime 语义；与 Run 形态「limit<=0 = 不限容」的口径在调用点显式区分）。
func newCappedBuffer(limit int) *cappedBuffer {
	if limit <= 0 {
		limit = maxChildStdout
	}
	return &cappedBuffer{limit: limit}
}

// exitStatus 从 Wait 错误提取退出码。
func exitStatus(err error) int {
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}
