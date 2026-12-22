// Package kv 提供后端中立的 KV 门面（pkg#806，中立面自 redisx/kv 迁入）：
// 同一套 (value, found, err) 三态契约，本地内存后端与 Redis 后端二选一
// ——单机部署不再被强制拉起 Redis，分布式部署换回 Redis 后端时业务代码
// 零改动。
//
// # 定居模式（与 distlock / cache 同形）
//
//   - 本包：中立契约（[Store]）+ 进程内后端（[LocalStore]）+ 契约测试
//     套件（kvtest），仅标准库依赖；
//   - github.com/oekit/redisx/kv：Redis 后端适配器（实现本包 [Store]，
//     委托 redisx 三态助手），对齐 redisx/cache = pkg/cache 适配器的
//     先例。
//
// # 双后端语义对齐
//
// kvtest 契约套件逐条钉住（双后端必须同过）：
//
//   - key miss 归一为 (value=="", found=false, err=nil)；真实故障原样上抛；
//   - SetString 的 ttl<=0 = 永久键（不过期），要过期显式传正值；
//   - TTL 按 key 计：整 key 过期 ⇒ 散列字段一起消失；对过期后的 key 再
//     HSet = 全新 key；
//   - string 与 hash 互斥（redis WRONGTYPE 语义，[ErrWrongType]）；
//   - Del / HDel 返回实际删除条数；删除不存在的 key 不是错误；DEL 命中
//     已过期 key 计 0（惰性过期口径）；
//   - Expire ttl<=0 ⇒ 立即删除返回 true。
//
// # LocalStore 生命周期
//
// [LocalStore.Close] 遵循仓内组件生命周期硬规则：`Close(ctx) error` +
// sync.Once 幂等。Close 停止后台清扫、清空全部条目并关闭实例；关闭后的
// Store 操作一律返回 [ErrClosed]（不静默继续以内存态运行），需要继续使用
// 请重新构造实例。
//
// # 与 pkg/cache 的分工
//
// cache 是「算出来的值 + 刷新函数」的缓存面（CacheAside/SingleFlight/
// 命中率统计）；本包是「朴素键值存储」面（散列、删除计数、Expire 直控）。
// 缓存场景优先用 cache；需要散列结构与显式存储语义时用本包。
//
// 生命周期: Experimental
package kv
