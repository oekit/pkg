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
//     正规顺序是 Accept → 存储 → 失败时 Release 回滚；
//   - 回滚是**精确**的：只撤销那一个在途序号，地板回落到剩余在途值
//     （最后一次成功落库的序号），而不是清零——清零会让陈旧慢写畅通无阻；
//   - 闸是**进程内**的：进程重启后它是空的，调用方须用 Seed 灌入已持久化的基线，
//     不灌等于放弃这道闸（这是「闸被重置后没人告知」，不是「闸没生效」）。
//
// # 与收编源的行为一致性
//
// 本包收编自 goagent-kernel 的 checkpoint.SeqGate（kernel#664，2026-12-12）。
// 收编只做两件事：**把编排键（RunID）泛化为键**、**把快照结构泛化为 (键, 序号)**；
// 判定语义逐字不变——收编方的既有用例整体随迁（见 seqgate_test.go），
// 其编排层用例留在收编方一侧继续守「编排语义不回归」。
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
	mu   sync.Mutex
	last map[string]uint64
	// inflight 每个键**已 Accept 但尚未 Release** 的序号（严格升序，
	// 末元素恒等于 last）。
	//
	// 为什么不是单格 prev：Accept → 存储 → 失败 Release 是本包文档公开的
	// 正规用法，而存储层要求并发安全（多个环节可同时落库）。两次在途提交
	// 同时失败时，单格 prev 在第一次回滚后就丢掉更早的地板，第二次回滚要么
	// 把 last 停在「前一个在途值」上（它同样没落库成功），要么把地板跌到 0。
	// 前者的后果是该序号的重试被 ErrStaleSeq **永久拒**——不是恢复点回退，
	// 是整个流程卡死；后者会让陈旧慢写重新获得通行权。
	//
	// 记录的是「已接受、调用方尚未宣布失败」的序号，故地板 = 其中最大值 =
	// 末元素。Release 只移除对应格（回滚顺序任意），last 回落到剩余末元素；
	// 全部移除即删掉该键的记录（本来就没有地板）。
	inflight map[string][]uint64
}

// NewGate 构造单调闸。
func NewGate() *Gate {
	return &Gate{last: make(map[string]uint64), inflight: make(map[string][]uint64)}
}

// Seed 用**已持久化的**事实初始化序号基线。调用方重启后必须调用一次。
//
// seq <= 0 视为无基线（直接忽略），避免用「零快照」把闸误设成已有记录。
// 幂等：以同一份事实重复 Seed 结果相同；用更小的 seq 也不会降低已建立的基线。
func (g *Gate) Seed(key string, seq uint64) {
	if key == "" || seq == 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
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
// 因此正确顺序是 Accept → 存储，**且存储失败时必须调 Release 回滚**：
//
//	if err := gate.Accept(key, seq); err != nil {
//	    return err
//	}
//	if err := store.Save(ctx, payload); err != nil {
//	    gate.Release(key, seq) // 不回滚的话闸会跑到实际存储前面，
//	    return err              // 同序号重试将被判为陈旧而永远写不进去
//	}
//
// 不回滚的真实后果不是「多花一个序号」，而是**这条流程从此卡死**：闸认为
// seq=N 已落库，实际没有；重试 N 被拒、跳过 N 又留下一条永远补不回来的空洞。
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

// Last 返回该键已接受的最大序号；无记录返回 0。
func (g *Gate) Last(key string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last[key]
}

// Release 回滚一次已接受但**未成功落库**的序号，使同序号可以重试。
//
// 返回 true 表示 seq 是当前最大值且地板已回落到剩下的最大在途值（全无则删记录）；
// 返回 false 表示该序号**不是当前最大值**（已被更高序号取代），或从未 Accept /
// 已被重复回滚。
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
// 这里退回到剩余的**最大在途值**（即最后一次 Accept 而调用方尚未宣布失败的
// 序号），而不是把记录删掉：删记录会把上一个已成功落库的序号一起抹掉，闸的
// 地板从 5 跌到「无」，于是 seq=3 的陈旧慢写畅通无阻——恢复点静默回退，
// 正是本闸要防的那件事。只有在没有剩余在途值时（本来就没有地板）才删记录。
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
		delete(g.last, key) // 本就无地板，退回「无记录」
		return wasMax
	}
	g.inflight[key] = pending
	if wasMax {
		// 剩余元素严格小于 seq，故末元素就是回落后仍成立的最大在途值。
		g.last[key] = pending[len(pending)-1]
	}
	return wasMax
}
