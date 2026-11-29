package config

// 标量落位机制包：DurationType 类型同一性判定 + SetFromString 字符串解析
// 写入（core#129 全矩阵共享原语）。
//
// 历史注记（2026-11-30 死面裁剪，pkg#629）：本包曾有完整的「yaml → env →
// 缺省 → 校验汇总」静态加载管线（Load/Redact/LoadOption + 自研 YAML 子集
// 解析器），与 core/config 构成配置双轨。全矩阵 grep 证实 Load/Redact
// 零调用方（仅 core/config 消费本包两个标量机制点），管线整面删除——
// 配置加载单源在 core/config（LoadBootstrap/LoadFile/Unmarshal + Snapshot
// 热更快照），本包缩为标量落位机制。Experimental 定级下删除（零调用方
// ⇒ 零迁移成本）。

import (
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/oekit/pkg/errors"
)

var (
	// DurationType 是 time.Duration 的 reflect.Type。Duration 与普通 int64
	// 同 kind，识别「这个字段是不是时长字段」须按类型同一性判定——全矩阵
	// 配置引擎共享同一份判定（core#129 单源；SetFromString 内部同用它把
	// 时长字符串走 time.ParseDuration 文法落位；core/config 的 tags.go/
	// envnaming.go 按它分流）。
	DurationType = reflect.TypeFor[time.Duration]()
)

// SetFromString 按目标字段类型把字符串解析后写入 fv（「字符串按 reflect.Kind
// 解析落位」的全矩阵共享原语，core#129 单源——此前 oekit/core/config 的
// setScalarFromString 与本包内部实现平行维护、错误口径各自演化）。
//
// 支持面：string（原文写入，**不裁剪**——口令/token 的首尾空白是合法内容，
// 裁剪与否由调用方按自己的契约决定）、bool、各宽度 int/uint/float、
// time.Duration（按类型同一性识别，走 time.ParseDuration 文法）、以及切片
// （逗号切分、逐元素去首尾空白后按元素类型递归解析）。其余类型报错，
// 不做静默猜测。
//
// 错误文案是本包的中文口径（「布尔值非法 %q」等）；调用方可按需再包一层
// 自己的前缀（core 侧即如此接线）。
func SetFromString(raw string, fv reflect.Value) error {
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
		return nil
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.Wrapf(err, "布尔值非法 %q", raw)
		}
		fv.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if fv.Type() == DurationType {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return errors.Wrapf(err, "时长非法 %q（如 30s/5m）", raw)
			}
			fv.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return errors.Wrapf(err, "整数非法 %q", raw)
		}
		fv.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return errors.Wrapf(err, "无符号整数非法 %q", raw)
		}
		fv.SetUint(n)
		return nil
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, fv.Type().Bits())
		if err != nil {
			return errors.Wrapf(err, "浮点数非法 %q", raw)
		}
		fv.SetFloat(f)
		return nil
	case reflect.Slice:
		raw = strings.TrimSpace(raw)
		if raw == "" {
			fv.Set(reflect.MakeSlice(fv.Type(), 0, 0))
			return nil
		}
		parts := strings.Split(raw, ",")
		out := reflect.MakeSlice(fv.Type(), 0, len(parts))
		for _, p := range parts {
			elem := reflect.New(fv.Type().Elem()).Elem()
			if err := SetFromString(strings.TrimSpace(p), elem); err != nil {
				return err
			}
			out = reflect.Append(out, elem)
		}
		fv.Set(out)
		return nil
	}
	return errors.Newf("类型 %s 不能从字符串解析", fv.Type())
}
