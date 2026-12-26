package procfs

import (
	"fmt"
	"strings"
)

// KVLine 是 `label key=value key=value ...` 形态的一行解析结果
// （PSI 文件就是该形态：`some avg10=0.00 avg60=0.00 avg300=0.00 total=0.00`；
// 字段名是 total，与 pressure.go 同口径，avg_total 历史别名会被 ParsePressure 拒绝）。
type KVLine struct {
	Label  string
	Fields map[string]string
}

// ParseKeyValueLines 解析 `label k=v k=v ...` 形态的整段文本。
//
// 空行跳过；每行必须有 label 与至少一个 k=v；键必须非空、同一行内不得重复；
// 值允许为空串。行内出现任一畸形即返回带行号的错误，不静默跳过。
func ParseKeyValueLines(raw string) ([]KVLine, error) {
	var out []KVLine
	for i, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" {
			continue
		}
		tokens := strings.Fields(line)
		if len(tokens) < 2 {
			return nil, fmt.Errorf("procfs: line %d: want `label k=v ...`, got %q", i+1, line)
		}
		kv := make(map[string]string, len(tokens)-1)
		for _, tok := range tokens[1:] {
			k, v, ok := strings.Cut(tok, "=")
			if !ok || k == "" {
				return nil, fmt.Errorf("procfs: line %d: malformed field %q", i+1, tok)
			}
			if _, dup := kv[k]; dup {
				return nil, fmt.Errorf("procfs: line %d: duplicate key %q", i+1, k)
			}
			kv[k] = v
		}
		out = append(out, KVLine{Label: tokens[0], Fields: kv})
	}
	return out, nil
}
