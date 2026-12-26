package procx

import (
	"bytes"
	"os/exec"
	"testing"
	"time"
)

// TestWaitOrKillBoundedWhenGrandchildHoldsPipe（#862）：祖先退出/被收刀后
// 孙进程仍握住 stdio 管道写端时，WaitOrKill 必须在有限时间内返回（WaitDelay
// 强关管道），不得按孙进程剩余寿命阻塞。
func TestWaitOrKillBoundedWhenGrandchildHoldsPipe(t *testing.T) {
	cmd := exec.Command("sh", "-c", "echo started; sleep 5 &")
	var out bytes.Buffer
	cmd.Stdout = &out // 非 *os.File ⇒ exec 建管道 + 拷贝 goroutine
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := WaitOrKill(cmd, 300*time.Millisecond)
	elapsed := time.Since(start)
	t.Logf("probe=300ms；WaitOrKill 耗时=%v；err=%v；stdout=%q", elapsed, err, out.String())
	if elapsed > time.Second {
		t.Fatalf("限时收尸失效：probe=300ms 但阻塞 %v —— 孙进程握 stdio 管道时阻塞无上界", elapsed)
	}
	// Godoc 契约：返回后子进程必然已被回收。
	if err := cmd.Wait(); err == nil {
		t.Fatal("WaitOrKill 返回后二次 Wait 应报错（已回收）")
	}
}

// TestWaitOrKillZeroProbeBoundedWhenGrandchildHoldsPipe probe==0 分支同样
// 受 WaitDelay 上界保护。
func TestWaitOrKillZeroProbeBoundedWhenGrandchildHoldsPipe(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 5 &")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = WaitOrKill(cmd, 0)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("probe==0 收尸无界：阻塞 %v", elapsed)
	}
}
