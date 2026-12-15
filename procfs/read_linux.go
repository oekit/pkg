//go:build linux

package procfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// ReadPressure 读取 /proc/pressure/<resource> 并解析。
//
// resource 仅接受 cpu / memory / io（白名单，拒绝路径穿越）。
// 文件缺失（老内核 / CONFIG_PSI=n）返回可 errors.Is(err, ErrUnsupported) 的错误；
// 其它读写错误原样包装上抛。
func ReadPressure(resource string) (Pressure, error) {
	switch resource {
	case "cpu", "memory", "io":
	default:
		return Pressure{}, fmt.Errorf("procfs: unknown pressure resource %q (want cpu/memory/io)", resource)
	}
	data, err := os.ReadFile("/proc/pressure/" + resource)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Pressure{}, fmt.Errorf("%w: pressure resource %q: %w", ErrUnsupported, resource, err)
		}
		return Pressure{}, fmt.Errorf("procfs: read /proc/pressure/%s: %w", resource, err)
	}
	return ParsePressure(string(data))
}

// ReadProcStat 读取 /proc/<pid>/stat 并解析。
//
// 进程退出竞态（文件消失）返回可 errors.Is(err, fs.ErrNotExist) 的错误，
// 调用方按「缺省不阻塞其余字段」自行处置。
func ReadProcStat(pid int) (Stat, error) {
	if pid <= 0 {
		return Stat{}, fmt.Errorf("procfs: invalid pid %d", pid)
	}
	path := fmt.Sprintf("/proc/%d/stat", pid)
	data, err := os.ReadFile(path)
	if err != nil {
		return Stat{}, fmt.Errorf("procfs: read %s: %w", path, err)
	}
	st, err := ParseProcStat(string(data))
	if err != nil {
		return Stat{}, err
	}
	if st.PID != pid {
		return Stat{}, fmt.Errorf("procfs: %s: pid mismatch (got %d)", path, st.PID)
	}
	return st, nil
}

// ReadProcStatus 读取 /proc/<pid>/status 并解析。
//
// 进程退出竞态（文件消失）返回可 errors.Is(err, fs.ErrNotExist) 的错误。
func ReadProcStatus(pid int) (ProcStatus, error) {
	if pid <= 0 {
		return ProcStatus{}, fmt.Errorf("procfs: invalid pid %d", pid)
	}
	path := fmt.Sprintf("/proc/%d/status", pid)
	data, err := os.ReadFile(path)
	if err != nil {
		return ProcStatus{}, fmt.Errorf("procfs: read %s: %w", path, err)
	}
	return ParseProcStatus(string(data))
}
