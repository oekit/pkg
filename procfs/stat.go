package procfs

import (
	"fmt"
	"strconv"
	"strings"
)

// Stat 是 /proc/<pid>/stat 的常用字段子集（字段序号按 proc(5)）。
//
// comm 可含空格与括号 ⇒ 按最后一个 ')' 切分；字段不足或脏值报错，
// 不用零值伪装缺席。
type Stat struct {
	PID        int    // field 1
	Comm       string // field 2
	State      string // field 3（单字符：R/S/D/Z/T/...）
	PPID       int    // field 4
	PGRP       int    // field 5
	Session    int    // field 6
	UTime      uint64 // field 14（clock ticks）
	STime      uint64 // field 15（clock ticks）
	NumThreads int    // field 20
	StartTime  uint64 // field 22（clock ticks since boot）
	VSize      uint64 // field 23（bytes）
	RSS        int64  // field 24（pages）
}

// ParseProcStat 解析 /proc/<pid>/stat 的整行文本。
//
// comm 按最后一个 ')' 切分（comm 自身可含空格与括号）；其后字段按 proc(5)
// 编号读取到 rss（第 24 个字段）为止，缺字段或脏值返回带字段名的错误。
func ParseProcStat(raw string) (Stat, error) {
	line := strings.TrimSpace(raw)
	open := strings.IndexByte(line, '(')
	closeIdx := strings.LastIndexByte(line, ')')
	if open <= 0 || closeIdx < open {
		return Stat{}, fmt.Errorf("procfs: stat: malformed comm (want `pid (comm) state ...`)")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line[:open]))
	if err != nil || pid <= 0 {
		return Stat{}, fmt.Errorf("procfs: stat: invalid pid %q", line[:open])
	}
	st := Stat{PID: pid, Comm: line[open+1 : closeIdx]}
	rest := strings.Fields(line[closeIdx+1:])
	if len(rest) < 22 {
		return Stat{}, fmt.Errorf("procfs: stat: need at least 22 fields after comm, got %d", len(rest))
	}
	st.State = rest[0]
	if len(st.State) != 1 {
		return Stat{}, fmt.Errorf("procfs: stat: invalid state %q", st.State)
	}
	if st.PPID, err = atoiField(rest[1], "ppid"); err != nil {
		return Stat{}, err
	}
	if st.PGRP, err = atoiField(rest[2], "pgrp"); err != nil {
		return Stat{}, err
	}
	if st.Session, err = atoiField(rest[3], "session"); err != nil {
		return Stat{}, err
	}
	if st.UTime, err = uintField(rest[11], "utime"); err != nil {
		return Stat{}, err
	}
	if st.STime, err = uintField(rest[12], "stime"); err != nil {
		return Stat{}, err
	}
	if st.NumThreads, err = atoiField(rest[17], "num_threads"); err != nil {
		return Stat{}, err
	}
	if st.NumThreads <= 0 {
		return Stat{}, fmt.Errorf("procfs: stat: invalid num_threads %d", st.NumThreads)
	}
	if st.StartTime, err = uintField(rest[19], "starttime"); err != nil {
		return Stat{}, err
	}
	if st.VSize, err = uintField(rest[20], "vsize"); err != nil {
		return Stat{}, err
	}
	if st.RSS, err = int64Field(rest[21], "rss"); err != nil {
		return Stat{}, err
	}
	return st, nil
}

func atoiField(raw, name string) (int, error) {
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("procfs: stat: field %s=%q: %w", name, raw, err)
	}
	return v, nil
}

func int64Field(raw, name string) (int64, error) {
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("procfs: stat: field %s=%q: %w", name, raw, err)
	}
	return v, nil
}

func uintField(raw, name string) (uint64, error) {
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("procfs: stat: field %s=%q: %w", name, raw, err)
	}
	return v, nil
}
