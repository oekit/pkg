// Package procfs 提供 /proc 采集面的读取与解析原语：Linux PSI 压力文件
// (/proc/pressure/{cpu,memory,io})、进程 stat/status（/proc/<pid>/{stat,status}），
// 以及通用的 `label k=v ...` 行与 `key: value` 行解析。
// 生命周期: Experimental——新增子包（0 消费方），API 面待宿主接入反馈后定型，先不承诺兼容。
//
// 设计口径：
//   - 解析面（ParsePressure / ParseProcStat / ParseProcStatus / ParseKeyValueLines）
//     与平台无关、纯 stdlib、无 cgo；读取面在 _linux.go 与 _other.go 分文件，
//     非 Linux 构建不炸（返回 [ErrUnsupported]）。
//   - 缺席不伪装：文件缺失（老内核 / CONFIG_PSI=n）返回可 errors.Is 的
//     [ErrUnsupported] 或底层 os 错误；字段缺行用显式 ok 位（如
//     [ProcStatus.ThreadsOK]）表达，绝不用零值冒充真实读数。
//   - 脏值显式报错（非数字、负值、NaN/Inf、字段不足、重复键），不静默丢弃。
package procfs

import "errors"

// ErrUnsupported 表示当前平台/内核不提供该采集面（如非 Linux 上的 /proc 读取、
// 老内核或缺 CONFIG_PSI 时的 /proc/pressure/*）。
var ErrUnsupported = errors.New("procfs: unsupported")
