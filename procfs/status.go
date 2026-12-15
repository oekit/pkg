package procfs

import (
	"fmt"
	"strconv"
	"strings"
)

// ProcStatus 是 /proc/<pid>/status 的最小解析面。
//
// Fields 保留全部 `Key: value` 行（通过 [ProcStatus.Lookup] 读取）；
// Threads / FDSize 是具名字段，缺行时对应 OK 位为 false，**零值不冒充缺席**。
type ProcStatus struct {
	Threads   int
	ThreadsOK bool
	FDSize    int
	FDSizeOK  bool

	fields map[string]string
}

// Lookup 返回 `Key: value` 行的原始值（已去首尾空白）；第二返回值为是否存在。
func (s ProcStatus) Lookup(key string) (string, bool) {
	v, ok := s.fields[key]
	return v, ok
}

// ParseProcStatus 解析 /proc/<pid>/status 文本。
//
// 空行跳过；每个非空行必须是 `Key: value`（按首个冒号切分，值里可再含冒号）。
// 重复键或畸形行返回错误；Threads / FDSize 行存在但值非正整数同样报错
// （脏值不静默成 0）；行缺失不是错误，对应 OK 位为 false。
func ParseProcStatus(raw string) (ProcStatus, error) {
	fields := make(map[string]string)
	for i, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			return ProcStatus{}, fmt.Errorf("procfs: status line %d: want `Key: value`, got %q", i+1, line)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return ProcStatus{}, fmt.Errorf("procfs: status line %d: empty key", i+1)
		}
		if _, dup := fields[key]; dup {
			return ProcStatus{}, fmt.Errorf("procfs: status line %d: duplicate key %q", i+1, key)
		}
		fields[key] = strings.TrimSpace(val)
	}
	st := ProcStatus{fields: fields}
	if raw, ok := fields["Threads"]; ok {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return ProcStatus{}, fmt.Errorf("procfs: status: invalid Threads %q", raw)
		}
		st.Threads, st.ThreadsOK = n, true
	}
	if raw, ok := fields["FDSize"]; ok {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return ProcStatus{}, fmt.Errorf("procfs: status: invalid FDSize %q", raw)
		}
		st.FDSize, st.FDSizeOK = n, true
	}
	return st, nil
}
