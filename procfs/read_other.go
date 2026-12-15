//go:build !linux

package procfs

import "fmt"

// ReadPressure 在非 Linux 平台不可用，始终返回 [ErrUnsupported]。
func ReadPressure(resource string) (Pressure, error) {
	return Pressure{}, fmt.Errorf("%w: /proc/pressure is Linux-only", ErrUnsupported)
}

// ReadProcStat 在非 Linux 平台不可用，始终返回 [ErrUnsupported]。
func ReadProcStat(pid int) (Stat, error) {
	return Stat{}, fmt.Errorf("%w: /proc is Linux-only", ErrUnsupported)
}

// ReadProcStatus 在非 Linux 平台不可用，始终返回 [ErrUnsupported]。
func ReadProcStatus(pid int) (ProcStatus, error) {
	return ProcStatus{}, fmt.Errorf("%w: /proc is Linux-only", ErrUnsupported)
}
