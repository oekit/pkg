// Package seqgate 提供「按键单调序号闸 + 在途精确回滚」原语：按逻辑键挡下
// 序号不递增的写入，并允许把「已接受但未落库」的序号精确回滚，使同序号可重试。
//
// 生命周期: Experimental（新立包，API 面未经过第二轮消费方打磨；晋升见
// api-lifecycle.yaml 理由段）。
//
// # 为什么存在（收编自 goagent-kernel#664 的 C 组）
//
// 真实故障模式不是「有人故意写旧数据」，而是**并发落库乱序**：多个环节并发推进，
// 第 N+1 步先落库、第 N 步的慢写随后到达，把新状态覆盖成旧状态。
// 结果是恢复点静默回退——不报错，只在下一次崩溃时让已完成的步骤重跑。
// 这个 bug 极难定位，且**纯靠存储层的幂等实现挡不住**（两次写都是合法的）。
//
// # 契约
//
//   - 按**键**独立计数（键口径为字符串：非字符串标识由调用方归一）；
//   - Accept 只保证「不倒退」，**不保证「已落库」**——落库成败由调用方的存储层决定；
//     正规顺序是 Accept → 存储 → 成功则 Commit / 失败则 Release；
//   - 地板是**已落库地板**与**在途序号**的较大者：回滚只会让地板回落到已落库地板，
//     **永不跌破**——跌破就是恢复点静默回退，正是本闸要防的那件事；
//   - 回滚是**精确**的：只撤销那一个在途序号，地板回落到剩余在途值与已落库地板的
//     较大者（而不是清零——清零会让陈旧慢写畅通无阻）；
//   - Commit 是「已落库」的**唯一出口**：它把该序号从在途集摘除并把它抬成已落库地板；
//     **不调 Commit ⇒ 在途集只增不减**（长 run 下无界增长）；
//   - 闸是**进程内**的：进程重启后它是空的，调用方须用 Seed 灌入已持久化的基线，
//     不灌等于放弃这道闸（这是「闸被重置后没人告知」，不是「闸没生效」）。
//
// # 与收编源的关系
//
// 本包收编自 goagent-kernel 的 checkpoint.SeqGate（kernel#664，2026-12-12）。
// 收编只做两件事：**把编排键（RunID）泛化为键**、**把快照结构泛化为 (键, 序号)**。
//
// ⚠️ **判定语义已按 kernel#724（P0）修正**——收编时逐字照搬的那一版有两个后果：
//
//	① **回滚会连已落库地板一起清掉**：Seed 建立的基线不在在途集里，Release 在
//	   在途集归空时把地板删掉 ⇒ 重启回灌后的第一次落库抖动就让陈旧慢写畅通无阻
//	   （恢复点静默回退）；
//	② **已落库的序号永不离场**：接口面没有「已落库 ⇒ 可从在途集摘除」的出口
//	   ⇒ 在途集在长 run 下无界增长。
//
// 修正办法是**把「已落库地板」与「在途集」拆成两格**（committed / inflight），
// 并新增 Commit 作为「已落库」的出口。收编方的既有用例整体随迁且**判定结论不变**
// （地板语义逐条对齐），随迁方另加 Commit 路径的用例。
package seqgate

import (
	stderrors "errors"
	"sync"
)

// ErrStaleSeq 序号未严格递增，被闸拒绝。
//
// 调用方据此丢弃该次写入并重试或放弃。errors.Is 可判定。
var ErrStaleSeq = stderrors.New("seqgate: 序号未严格递增")

// Gate 按键的单调序号闸。
//
// 零值不可用，请用 NewGate。
type Gate struct {
	mu sync.Mutex
	// last 该键当前的**地板**：= max(已落库地板, 在途最大序号)。
	// 它是闸的判定依据——Accept 要求序号**严格大于**它。
	last map[string]uint64
	// committed 每个键**已落库**的序号（由 Seed 或 Commit 建立）。
	//
	// 为什么它必须与在途集**分作两格**：在途集装的是「已接受、调用方尚未宣布
	// 成败」的序号，而已落库地板是**已确认持久化**的事实。回滚**只该动在途集**——
	// 动到已落库地板就是「恢复点静默回退」，正是本闸要防的那件事。
	//
	// 它**永不因回滚而消失**：这是本次语义修正的核心（kernel#724 的 ①）。
	committed map[string]uint64
	// inflight 每个键**已 Accept 但尚未 Commit/Release** 的序号（严格升序）。
	//
	// 为什么不是单格 prev：Accept → 存储 → 失败 Release 是本包文档公开的
	// 正规用法，而存储层要求并发安全（多个环节可同时落库）。两次在途提交
	// 同时失败时，单格 prev 在第一次回滚后就丢掉更早的地板，第二次回滚要么
	// 把 last 停在「前一个在途值」上（它同样没落库成功），要么把地板跌到 0。
	// 前者的后果是该序号的重试被 ErrStaleSeq **永久拒**——不是恢复点回退，
	// 是整个流程卡死；后者会让陈旧慢写重新获得通行权。
	//
	// 记录的是「已接受、调用方尚未宣布成功或失败」的序号，故地板 = max(其中最大值,
	// 已落库地板)。Release 只移除对应格（回滚顺序任意），Commit 也只移除对应格
	// （并把它抬成已落库地板）。
	inflight map[string][]uint64
}

// NewGate 构造单调闸。
func NewGate() *Gate {
	return &Gate{last: make(map[string]uint64), committed: make(map[string]uint64),
		inflight: make(map[string][]uint64)}
}

// Seed 用**已持久化的**事实初始化序号基线。调用方重启后必须调用一次。
//
// seq <= 0 视为无基线（直接忽略），避免用「零快照」把闸误设成已有记录。
// 幂等：以同一份事实重复 Seed 结果相同；用更小的 seq 也不会降低已建立的基线。
//
// Seed 建立的基线是**已落库地板**：它**不受回滚影响**——重启回灌之后第一次
// 落库抖动（Accept → 存储失败 → Release）不得把基线清掉（kernel#724 的 ①）。
func (g *Gate) Seed(key string, seq uint64) {
	if key == "" || seq == 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// 已落库地板只升不降：用更小的 seq 不削弱已建立的基线。
	if cur, ok := g.committed[key]; !ok || cur < seq {
		g.committed[key] = seq
	}
	if cur, ok := g.last[key]; !ok || cur < seq {
		g.last[key] = seq
		// 基线被持久化事实抬高后，旧的在途格不再是合法回滚目标（重启场景下
		// 内存里的历史本就不可信），整批作废，免得日后 Release 退回到一个陈旧地板。
		delete(g.inflight, key)
	}
}

// Accept 校验并记录序号。
//
// 首个序号（seq > 0 且无历史）恒通过；此后要求 seq **严格大于**该键的历史最大值。
// 返回 ErrStaleSeq 时**不记录**，调用方应丢弃该次写入。
//
// seq == 0 视为「未初始化序号」，不参与单调判定，直接通过。
//
// # 调用顺序（重要）
//
// Accept 只保证「不倒退」，它**不保证「已落库」**——落库成败由存储层决定。
// 因此正确顺序是 Accept → 存储，**成功则 Commit、失败则 Release**：
//
//	if err := gate.Accept(key, seq); err != nil {
//	    return err
//	}
//	if err := store.Save(ctx, payload); err != nil {
//	    gate.Release(key, seq) // 不回滚的话闸会跑到实际存储前面，
//	    return err              // 同序号重试将被判为陈旧而永远写不进去
//	}
//	gate.Commit(key, seq)     // 已落库 ⇒ 从在途集摘除（否则在途集无界增长）
//
// 不回滚的真实后果不是「多花一个序号」，而是**这条流程从此卡死**：闸认为
// seq=N 已落库，实际没有；重试 N 被拒、跳过 N 又留下一条永远补不回来的空洞。
//
// ⚠️ **不调 Commit 的后果**：在途集只增不减（长 run 下无界增长），且地板会停在
// 最后一个未 Commit 的序号上——**安全但漏**（陈旧写仍被挡住）。Commit 是把
// 「已落库」这一事实告诉闸的唯一出口。
func (g *Gate) Accept(key string, seq uint64) error {
	if seq == 0 {
		return nil // 未初始化序号，不参与单调判定
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if prev, ok := g.last[key]; ok && seq <= prev {
		return ErrStaleSeq
	}
	// 记下本次在途序号供 Release 精确回滚。严格升序由上面的判定保证：
	// seq > last == 末尾元素，故 append 后仍升序。
	g.inflight[key] = append(g.inflight[key], seq)
	g.last[key] = seq
	return nil
}

// Commit 宣布该序号**已成功落库**：把它从在途集摘除，并把它抬成该键的已落库地板。
//
// 返回 true 表示 seq 确实在途、已被认领；返回 false 表示 seq 不在途
// （从未 Accept / 已被 Release / 已被重复 Commit）。
//
// # 为什么必须有这个出口（kernel#724 的 ②）
//
// 收编时的那一版没有它：Accept 记录的序号**永远留在在途集里**——接口面没有
// 「已落库 ⇒ 可从在途集摘除」的出口 ⇒ 长 run 下在途集无界增长（确定性内存增长），
// 且「在途」这一语义本身失真（在途集里混着早已落库的序号）。
//
// # 语义
//
//   - 已落库地板只升不降：Commit 不会让任何更早的已落库地板失效；
//   - 摘除后地板**不跌**：若被摘除的正是当前最大值，地板回落到剩余在途值与
//     已落库地板的较大者（已落库地板在场 ⇒ 至少是它）——地板永远不跌破已落库地板；
//   - Commit 与 Release 互斥：Commit 之后该序号不再在途，Release 它是 no-op。
func (g *Gate) Commit(key string, seq uint64) bool {
	if seq == 0 {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pending, ok := g.inflight[key]
	if !ok {
		return false
	}
	idx := -1
	for i, v := range pending {
		if v == seq {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false // 未在途（未知 / 已回滚 / 重复提交）
	}
	pending = append(pending[:idx], pending[idx+1:]...)
	if cur, ok := g.committed[key]; !ok || cur < seq {
		g.committed[key] = seq
	}
	if len(pending) == 0 {
		delete(g.inflight, key)
	} else {
		g.inflight[key] = pending
	}
	g.recomputeFloor(key, pending)
	return true
}

// Release 回滚一次已接受但**未成功落库**的序号，使同序号可以重试。
//
// 返回 true 表示 seq 是当前最大值且地板已回落到剩下的最大在途值与已落库地板
// 的较大者；返回 false 表示该序号**不是当前最大值**（已被更高序号取代），
// 或从未 Accept / 已被重复回滚。
//
// # 任意回滚顺序都成立
//
// 在途序号按键记**多格**（升序切片），Release 只移除 seq 对应那一格；
// 它是否当前最大值只决定返回值与 last 是否回落。高于 seq 的在途格不受影响，
// 低于 seq 的在途格也不会被误当新地板——所以两次并发失败无论先回滚谁，
// 最终地板都回到「最后一次成功落库的序号」，两次重试都能通过。
//
// 被取代的 seq 回滚时虽然返回 false（当前最大值未变），它的在途格**仍会被移除**：
// 调用方说它没落库成功，日后更高序号也失败回滚时就不能把地板停在它上面
// ——那正是单格 prev 把流程卡死的形态。重复回滚同一序号是正常形态，no-op。
//
// # 回滚到已落库地板，不是清零
//
// 这里退回到剩余的**最大在途值**与**已落库地板**的较大者，而不是把记录删掉：
// 删记录会把上一个已成功落库的序号一起抹掉，闸的地板从 5 跌到「无」，
// 于是 seq=3 的陈旧慢写畅通无阻——恢复点静默回退，正是本闸要防的那件事。
// **已落库地板永不因回滚而消失**（kernel#724 的 ①：Seed 建立的基线曾经在
// 「在途集归空」时被一并删掉，于是重启回灌后的第一次落库抖动就打开了窗口）。
func (g *Gate) Release(key string, seq uint64) bool {
	if seq == 0 {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pending, ok := g.inflight[key]
	if !ok {
		return false
	}
	idx := -1
	for i, v := range pending {
		if v == seq {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false // 未在途（未知 / 重复回滚）
	}
	wasMax := g.last[key] == seq
	pending = append(pending[:idx], pending[idx+1:]...)
	if len(pending) == 0 {
		delete(g.inflight, key)
	} else {
		g.inflight[key] = pending
	}
	g.recomputeFloor(key, pending)
	return wasMax
}

// recomputeFloor 依「已落库地板 + 剩余在途值」重算地板。
//
// 地板 = max(committed[key], 在途最大序号)；两者皆无 ⇒ 删掉该键的记录
// （真的「无记录」，而不是「有记录但地板为 0」）。
func (g *Gate) recomputeFloor(key string, pending []uint64) {
	floor := g.committed[key]
	if len(pending) > 0 && pending[len(pending)-1] > floor {
		floor = pending[len(pending)-1]
	}
	if floor == 0 {
		delete(g.last, key)
		return
	}
	g.last[key] = floor
}

// Last 返回该键当前的**地板**（已接受的最大序号，回滚后回落到已落库地板或在途值）。
// 无记录返回 0。
func (g *Gate) Last(key string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last[key]
}

// Committed 返回该键的**已落库地板**（由 Seed 或 Commit 建立）。
//
// 它是地板的下界：回滚永远不会把它清掉。无记录返回 0。
func (g *Gate) Committed(key string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.committed[key]
}

// Pending 返回该键当前**在途**的序号个数（已 Accept 但尚未 Commit/Release）。
//
// 正常用法下它应当随流程回到 0——不回到 0 说明调用方漏了 Commit（kernel#724 的 ②）。
func (g *Gate) Pending(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.inflight[key])
}
