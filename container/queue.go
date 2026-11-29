package container

import (
	"context"
	"sync"
)

// Queue 无界阻塞 FIFO 队列（并发安全）：多生产者/多消费者，
// Take 阻塞直至有元素或队列关闭。Close 后 Put 直接 panic（与
// 向已关闭 channel 发送的语义一致）。
type Queue[T any] struct {
	mu        sync.Mutex
	notEmpty  *sync.Cond
	items     []T
	head      int
	closed    bool
	closeOnce sync.Once // Close 防重入（仓规「Close + sync.Once」守卫落在组件自身方法体）
}

// NewQueue 创建空队列。
func NewQueue[T any]() *Queue[T] {
	q := &Queue[T]{}
	q.notEmpty = sync.NewCond(&q.mu)
	return q
}

// Put 入队；队列已关闭时 panic（编程错误，与 channel 语义一致）。
func (q *Queue[T]) Put(v T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		panic("container: put on closed queue")
	}
	q.items = append(q.items, v)
	q.notEmpty.Signal()
}

// Take 出队一个元素，阻塞直至有元素或队列关闭；
// 队列关闭且已取空返回零值与 false。
func (q *Queue[T]) Take() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == q.head && !q.closed {
		q.notEmpty.Wait()
	}
	return q.popLocked()
}

// TryTake 尝试出队，不阻塞；无元素或已关闭返回零值与 false。
//
// 关闭语义（[#258]）：**关闭即不再有数据**——已关闭时即使还有余量也返回
// false，不再出队。此前实现无条件 popLocked，与本文档相反：调用方按
// 「关闭即空」写收尾逻辑，会在 Close 后多拿到一条元素（重复处理最后一条，
// 或 defer Close 之后仍把这条数据当有效值投递出去）。
//
// 与 Take 的分工是刻意的：Take 是阻塞消费者的排空语义——关闭后仍会取完
// 余量才返回 false（见 Close 文档），TestQueue_ConcurrentNoLoss 这类
// 「先 Close 再让消费者收尾」的用法依赖它；TryTake 是非阻塞轮询语义，
// 关闭位优先于余量。
func (q *Queue[T]) TryTake() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		var zero T
		return zero, false
	}
	return q.popLocked()
}

// Len 返回当前积压元素数。
func (q *Queue[T]) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items) - q.head
}

// Close 关闭队列：唤醒全部阻塞的 Take（取完余量后返回 false）；幂等。
// 关闭后 Put 会 panic。
//
// 关闭后两个取出入口的口径（[#258]）：Take 继续排空余量，取空后返回
// false；TryTake 一律立即返回 false，不再出队（关闭即不再有数据）。
// 两份文档此前的表述互相矛盾，这里统一写死。
//
// 签名即仓规「Close(ctx) error」单入口（2026-11-28 治理波 B1 契约燃尽）：
// 重复调用收编进组件自身 sync.Once（closed 置位后的重入本就是「锁内
// 空转」，行为等价）；ctx 暂不参与有界化——关闭即唤醒全部阻塞 Take、
// 不等待排空完成，错误恒 nil。
func (q *Queue[T]) Close(_ context.Context) error {
	q.closeOnce.Do(func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.closed = true
		q.notEmpty.Broadcast()
	})
	return nil
}

// popLocked 出队一个元素（调用方持有锁）；空返回零值与 false。
// 头指针过半时收缩底层数组，避免长期运行下切片无限增长。
func (q *Queue[T]) popLocked() (T, bool) {
	var zero T
	if len(q.items) == q.head {
		return zero, false
	}
	v := q.items[q.head]
	q.items[q.head] = zero // 释放引用，防大对象滞留
	q.head++
	if q.head == len(q.items) {
		q.items = q.items[:0]
		q.head = 0
	} else if q.head > len(q.items)/2 {
		moved := copy(q.items, q.items[q.head:])
		// 搬移后旧尾部槽位仍持有已出队元素的引用（#474）：append 到 [:0]
		// 路径靠缩短 len 隐藏尾部、不清内容，旧引用滞留正是行 99 注释要防
		// 的场景——压缩即补尾清零（同包 Slice.Delete/RemoveIf/Clear 纪律），
		// 再缩到 moved 与原 append 语义一致。
		clear(q.items[moved:])
		q.items = q.items[:moved]
		q.head = 0
	}
	return v, true
}
