//go:build unix

// group_unix.go —— POSIX 进程组落地：Setpgid 建组 + 按 -pid 给整组发信号。
package procx

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// unixGroup 用进程组（pgid）表达「一棵树」。
type unixGroup struct{ cmd *exec.Cmd }

// newGroupCmd 建组装配：Setpgid 让子进程成为新组的组长，于是它的所有
// 后代都落在同一个 pgid 下，`kill(-pid, sig)` 一次送达整棵树。
//
// 取消/超时与 Run 形态统一走 [terminateTree]（跨组逃逸后代清扫 + TERM →
// grace 轮询 → KILL），宽限由调用方从 RunRequest.Grace 传入（缺省
// killGrace）；WaitDelay = grace + 1s 与 Run 的 newCmd 同口径，给逃逸清扫
// 与 KILL 档留出收口窗口后再强关管道。
func newGroupCmd(cctx context.Context, dir string, argv, env []string, grace time.Duration) (*exec.Cmd, processGroup) {
	//nolint:gosec // G204：本包职责即执行外部命令，argv 调用方装配（无 shell、直传 exec，注入面在 RunRequest 文档声明）
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	g := &unixGroup{cmd: cmd}
	// CommandContext 缺省在 ctx done 时直接 SIGKILL leader，会抢在宽限前面——
	// 用 cmd.Cancel 接管为 escapee-aware 的整树终止（与 Run 的 newCmd 同一
	// 内核 terminateTree：TERM 整组 + 跨组逃逸后代 → grace 轮询 → KILL）。
	cmd.Cancel = func() error {
		terminateTree(cmd, grace)
		return nil
	}
	cmd.WaitDelay = grace + time.Second
	return cmd, g
}

// attach unix 侧无需动作：Setpgid 在 Start 时就已生效。
func (g *unixGroup) attach() error { return nil }

func (g *unixGroup) kill(mode killMode) error {
	if g.cmd.Process == nil {
		return errGroupGone
	}
	sig := syscall.SIGTERM
	switch mode {
	case killGraceful:
		// 默认即 SIGTERM（礼）
	case killForceful:
		sig = syscall.SIGKILL
	}
	err := syscall.Kill(-g.cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return errGroupGone
	}
	return err
}

// close unix 侧无平台资源需要释放。
func (g *unixGroup) close() {}
