// Package locallock 提供 [github.com/oekit/pkg/distlock.Locker] 的单进程
// 内存实现（#378）：单机部署不必为互斥拉起 Redis/etcd——租约语义（TTL
// 到点即失效、持有人凭据 Unlock）与分布式后端同形，业务在「单机本地」与
// 「分布式」之间切换时 [distlock.WithLock] 编排层零改动。
//
// 与分布式后端的有意差异（godoc 明示，不做静默假装）：
//
//   - 没有 watchdog 自动续期：单进程内临界区由调用方自律，TTL 是死线保护
//     而非租约维持；需要续期请显式重新 Lock；
//   - 没有 graceful degradation：内存后端不依赖外部设施，不存在「后端挂了」；
//   - 崩溃即全部锁消失（进程内状态），与单机场景的故障半径一致。
//
// 正确性底线与分布式后端同一条：只有持有人能释放（ownerID 凭据校验），
// TTL 过期后他人可接管（陈旧持有者 Unlock 得 ErrLockNotHeld）。
//
// 生命周期: Experimental
package locallock
