package procfs

import (
	"fmt"
	"math"
	"strconv"
)

// PressureValues 是一条 PSI 行的三个均值（10/60/300 秒，单位为百分比数值）
// 加累计阻塞时间（微秒）。
type PressureValues struct {
	Avg10    float64 // 最近 10 秒均值（%）
	Avg60    float64 // 最近 60 秒均值（%）
	Avg300   float64 // 最近 300 秒均值（%）
	AvgTotal float64 // 累计阻塞时间（微秒）
}

// Pressure 是一个 PSI 资源的解析结果。
//
// Full 为 nil 表示内核未提供 `full` 行（如 cpu 资源只有 some 行）；
// 调用方读 Full 前须判 nil——缺失不是零值。
type Pressure struct {
	Some PressureValues
	Full *PressureValues
}

// ParsePressure 解析 /proc/pressure/<resource> 文本。
//
// 语义：
//   - `some` 行必须存在；`full` 行可选（缺失时 Full=nil）；
//   - 每条行必须含 avg10 / avg60 / avg300 / total 四个键且为有限非负 float；
//   - 未知 label、重复 label、缺键、脏值一律报错（不静默当 0）。
func ParsePressure(raw string) (Pressure, error) {
	lines, err := ParseKeyValueLines(raw)
	if err != nil {
		return Pressure{}, err
	}
	var (
		out     Pressure
		hasSome bool
		hasFull bool
	)
	for _, ln := range lines {
		vals, err := parsePressureValues(ln)
		if err != nil {
			return Pressure{}, fmt.Errorf("procfs: pressure %q: %w", ln.Label, err)
		}
		switch ln.Label {
		case "some":
			if hasSome {
				return Pressure{}, fmt.Errorf("procfs: pressure: duplicate \"some\" line")
			}
			out.Some, hasSome = vals, true
		case "full":
			if hasFull {
				return Pressure{}, fmt.Errorf("procfs: pressure: duplicate \"full\" line")
			}
			v := vals
			out.Full, hasFull = &v, true
		default:
			return Pressure{}, fmt.Errorf("procfs: pressure: unknown label %q", ln.Label)
		}
	}
	if !hasSome {
		return Pressure{}, fmt.Errorf("procfs: pressure: missing \"some\" line")
	}
	return out, nil
}

func parsePressureValues(ln KVLine) (PressureValues, error) {
	require := func(keys ...string) (float64, error) {
		var (
			key string
			raw string
			ok  bool
		)
		for _, k := range keys {
			if raw, ok = ln.Fields[k]; ok {
				key = k
				break
			}
		}
		if !ok {
			return 0, fmt.Errorf("missing field %q", keys[0])
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return 0, fmt.Errorf("field %q=%q: %w", key, raw, err)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return 0, fmt.Errorf("field %q=%q: want finite non-negative float", key, raw)
		}
		return f, nil
	}
	var pv PressureValues
	var err error
	if pv.Avg10, err = require("avg10"); err != nil {
		return PressureValues{}, err
	}
	if pv.Avg60, err = require("avg60"); err != nil {
		return PressureValues{}, err
	}
	if pv.Avg300, err = require("avg300"); err != nil {
		return PressureValues{}, err
	}
	// 字段名是 total（proc(5) / kernel psi.c 的真实内核口径）。
	if pv.AvgTotal, err = require("total"); err != nil {
		return PressureValues{}, err
	}
	return pv, nil
}
