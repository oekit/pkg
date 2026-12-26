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
// 取消/超时与 Run 形态共用同一装配内核 [armTreeTermination]（跨组逃逸后代
// 清扫 + TERM → grace 轮询 → KILL），宽限由调用方从 RunRequest.Grace 传入
// （缺省 killGrace）。
func newGroupCmd(cctx context.Context, dir string, argv, env []string, grace time.Duration) (*exec.Cmd, processGroup) {
	//nolint:gosec // G204：本包职责即执行外部命令，argv 调用方装配（无 shell、直传 exec，注入面在 RunRequest 文档声明）
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = env
	armTreeTermination(cmd, grace)

	g := &unixGroup{cmd: cmd}
	return cmd, g
}

// attach unix 侧无需动作：Setpgid 在 Start 时就已生效。
func (g *unixGroup) attach() error { return nil }

func (g *unixGroup) kill(mode killMode) error {
	if g.cmd.Process == nil {
		return errGroupGone
	}
	switch mode {
	case killGraceful:
		// 默认即 SIGTERM（礼）
		err := syscall.Kill(-g.cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return errGroupGone
		}
		return err
	default: // killForceful
		// 直接 SIGKILL 整组并保留 ESRCH → errGroupGone 判定（#851）：
		// processGroup.kill 的契约是「目标已不在时返回 errGroupGone」，与
		// killGraceful / windows 两档同口径。不能复用 sweepGroup——那侧把
		// ESRCH 当「收场完成」吞成 nil，是 reap 路径的口径。
		err := syscall.Kill(-g.cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return errGroupGone
		}
		return err
	}
}

// close unix 侧无平台资源需要释放。
func (g *unixGroup) close() {}
