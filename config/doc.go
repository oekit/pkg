// Package config 提供标量落位机制：DurationType（time.Duration 类型同一性
// 判定）与 SetFromString（字符串按 reflect.Kind 解析写入 reflect.Value）。
// 全矩阵配置引擎共享这两个原语（core#129 单源），消费方 oekit/core/config。
//
// 历史注记（2026-11-30 死面裁剪，pkg#629）：本包曾有完整的「yaml → env →
// 缺省 → 校验汇总」静态加载管线（Load/Redact/LoadOption + 自研 YAML 子集
// 解析器，#329 引入），与 core/config 构成配置双轨。全矩阵 grep 证实
// Load/Redact 零调用方，管线整面删除——配置加载单源在 core/config
// （LoadBootstrap/LoadFile/Unmarshal + Snapshot 热更快照），本包缩为标量
// 落位机制包。Experimental 定级下删除（零调用方 ⇒ 零迁移成本）。
//
// 典型用法（消费方视角，core/config 即如此接线）：
//
//	if fv.Type() == config.DurationType {
//	    // 时长字段分流（Duration 与 int64 同 kind，只能按类型判定）
//	}
//	if err := config.SetFromString("30s", fv); err != nil {
//	    // 解析失败按调用方契约包装
//	}
//
// SetFromString 支持面：string（原文写入不裁剪）、bool、各宽度 int/uint/
// float、time.Duration（走 time.ParseDuration 文法）、切片（逗号切分逐元素
// 递归解析）；其余类型报错不做静默猜测。
//
// 生命周期: Experimental——本包仍会改、删、拆，不承诺任何兼容，升级风险自负；定级理由见 api-lifecycle.yaml，分级规则见 docs/api-compat.md。
package config
