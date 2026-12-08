package procx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// spawnScript 在临时目录写一个 sh 脚本并 Start（WaitOrKill 的测试夹具；
// 与本包既有测试同款——脚本型子进程，POSIX）。
func spawnScript(t *testing.T, body string) *exec.Cmd {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "child")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// TestWaitOrKillReturnsRealStatusForExitedChild 限时内自然退出的子进程，
// 返回 Wait() 的真死因（exit 0 ⇒ nil），且进程已被回收。
func TestWaitOrKillReturnsRealStatusForExitedChild(t *testing.T) {
	cmd := spawnScript(t, "exit 0")
	// exit0 在微秒级完成，1s 的探活窗是三个数量级余量——超时收刀路径
	// 不可能被触达（触达即说明机器冻结 1s，那测试框架自身早已超时）。
	if err := WaitOrKill(cmd, time.Second); err != nil {
		t.Fatalf("自然退出的 exit0 应返回 nil（真死因），实得 %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatalf("WaitOrKill 返回后子进程应已被回收（二次 Wait 必须报错）")
	}
}

// TestWaitOrKillNonZeroRealStatus 限时内自然退出的非零退出码必须原样带回
// （不是「被收刀」的信号终止形态）。
func TestWaitOrKillNonZeroRealStatus(t *testing.T) {
	cmd := spawnScript(t, "exit 3")
	err := WaitOrKill(cmd, time.Second)
	ee, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("exit 3 应返回 *exec.ExitError，实得 %T: %v", err, err)
	}
	if ee.ExitCode() != 3 {
		t.Fatalf("自然退出的退出码应为 3，实得 %d", ee.ExitCode())
	}
}

// TestWaitOrKillTimesOutAndKills 超时仍活着的子进程被收刀并回收：
// 返回信号终止形态（ExitCode == -1），耗时 ≈ probe（给两个数量级余量），
// 且进程已被回收（二次 Wait 报错）。
func TestWaitOrKillTimesOutAndKills(t *testing.T) {
	cmd := spawnScript(t, "sleep 60")
	start := time.Now()
	err := WaitOrKill(cmd, 50*time.Millisecond)
	elapsed := time.Since(start)

	ee, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("被收刀的子进程应返回 *exec.ExitError，实得 %T: %v", err, err)
	}
	if ee.ExitCode() != -1 {
		t.Fatalf("收刀路径应是信号终止（ExitCode == -1），实得 %d", ee.ExitCode())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("收刀应在 probe 量级完成（实得 %v）——Wait 阻塞超过了收刀", elapsed)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatalf("WaitOrKill 返回后子进程应已被回收（二次 Wait 必须报错）")
	}
}

// TestWaitOrKillZeroProbeKillsImmediately probe == 0 = 无探活窗：
// 立即收刀再取（即便子进程本来马上会退出——这是显式的无条件收场语义）。
func TestWaitOrKillZeroProbeKillsImmediately(t *testing.T) {
	cmd := spawnScript(t, "sleep 60")
	err := WaitOrKill(cmd, 0)
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != -1 {
		t.Fatalf("probe==0 应立即收刀（信号终止），实得 %T: %v", err, err)
	}
}

// TestWaitOrKillRejectsNegativeProbe 负探活窗按仓规在入口 fail-fast。
func TestWaitOrKillRejectsNegativeProbe(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("负探活窗应 panic（构造期非法值 fail-fast），实得正常返回")
		}
	}()
	cmd := spawnScript(t, "exit 0")
	_ = WaitOrKill(cmd, -time.Second)
}

// TestWaitOrKillRejectsUnstartedCmd 未 Start 的 cmd 没有 Process——
// 「收尸一个没出生的进程」是调用方 bug，入口 fail-fast。
func TestWaitOrKillRejectsUnstartedCmd(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("未 Start 的 cmd 应 panic，实得正常返回")
		}
	}()
	_ = WaitOrKill(exec.Command("sleep", "60"), time.Second)
}
