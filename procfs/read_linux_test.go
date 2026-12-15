//go:build linux

package procfs

import (
	"errors"
	"io/fs"
	"os"
	"testing"
)

func TestReadProcStatSelf(t *testing.T) {
	st, err := ReadProcStat(os.Getpid())
	if err != nil {
		t.Fatalf("ReadProcStat(self): %v", err)
	}
	if st.PID != os.Getpid() || st.Comm == "" || len(st.State) != 1 || st.NumThreads < 1 {
		t.Fatalf("unexpected self stat: %+v", st)
	}
}

func TestReadProcStatusSelf(t *testing.T) {
	st, err := ReadProcStatus(os.Getpid())
	if err != nil {
		t.Fatalf("ReadProcStatus(self): %v", err)
	}
	if !st.ThreadsOK {
		t.Fatalf("self status must expose Threads line")
	}
}

func TestReadProcMissingPID(t *testing.T) {
	if _, err := ReadProcStat(0); err == nil {
		t.Fatalf("pid 0 must be rejected")
	}
	// 取一个几乎肯定不存在的 pid：错误须可 errors.Is(fs.ErrNotExist)，不伪装零值。
	_, err := ReadProcStat(1 << 30)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing pid want fs.ErrNotExist, got %v", err)
	}
}

func TestReadPressure(t *testing.T) {
	if _, err := ReadPressure("../meminfo"); err == nil {
		t.Fatalf("resource whitelist must reject path traversal")
	}
	p, err := ReadPressure("cpu")
	if err != nil {
		// CI 容器/老内核无 PSI 文件：显式 unsupported（不是静默零值）。
		if errors.Is(err, ErrUnsupported) {
			return
		}
		t.Fatalf("ReadPressure(cpu): %v", err)
	}
	if p.Some.AvgTotal < 0 {
		t.Fatalf("unexpected pressure: %+v", p)
	}
}
