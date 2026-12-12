package seqgate

import (
	"errors"
	"sync"
	"testing"
)

// 本文件的用例整体随迁自 goagent-kernel 的 checkpoint 包（kernel#664 C 组，
// 收编于 2026-12-12）。收编只做**泛化**（编排键 RunID → 键；快照 → (键, 序号)）。
//
// ⚠️ **判定语义已按 kernel#724（P0）修正**：随迁时逐字照搬的那一版有两个后果
// ——① 回滚会连已落库地板一起清掉（陈旧慢写畅通无阻＝恢复点静默回退）；
// ② 已落库的序号永不离场（在途集无界增长）。修正后**地板语义逐条对齐**
// （下面既有用例的判定结论一条未变），另加 Commit 路径与两处修正的专项用例。
//
// 收编方仍保留自己的编排层用例（checkpoint 包的语义用例），那一边守的是
// 「编排语义不回归」；本边守的是「机制本体不回归」。

// accept 断言一次 Accept 成功（失败即 Fatal）。
func accept(t *testing.T, g *Gate, key string, seq uint64) {
	t.Helper()
	if err := g.Accept(key, seq); err != nil {
		t.Fatalf("Accept(%d) 应通过: %v", seq, err)
	}
}

// TestTwoInflightBothFailThenBothRetriesSucceed 两个在途提交同时失败时的原始触发：
// 5 已落库，6/7 并发在途且都落库失败，回滚后地板必须回到 5，6 与 7 都能重试。
func TestTwoInflightBothFailThenBothRetriesSucceed(t *testing.T) {
	g := NewGate()
	const key = "k1"

	accept(t, g, key, 5) // 已成功落库的地板
	accept(t, g, key, 6) // 在途 1
	accept(t, g, key, 7) // 在途 2

	// 先回滚后接受的 7，再回滚 6（原始描述的顺序）。
	if !g.Release(key, 7) {
		t.Fatal("Release(7) 应认领当前最大值")
	}
	if !g.Release(key, 6) {
		t.Fatal("Release(6) 应认领回滚后的当前最大值")
	}
	if got := g.Last(key); got != 5 {
		t.Fatalf("两次在途都失败后地板应回到 5，实得 %d——回到 0 会让陈旧写通行，停在 6 会让重试永久被拒", got)
	}

	// 两次重试都必须成功。
	accept(t, g, key, 6)
	accept(t, g, key, 7)
}

// TestTwoInflightReleasesInAcceptOrder 回滚顺序与接受顺序相反也要成立：
// 并发失败的回调完成顺序不由实现决定，判据不能只钉一种顺序。
func TestTwoInflightReleasesInAcceptOrder(t *testing.T) {
	g := NewGate()
	const key = "k1"

	accept(t, g, key, 5)
	accept(t, g, key, 6)
	accept(t, g, key, 7)

	// 先回滚 6（已被 7 取代，返回 false 表示当前最大值未变，但它的在途格
	// 必须被移除——否则 7 回滚时会以 6 为地板）。
	g.Release(key, 6)
	if !g.Release(key, 7) {
		t.Fatal("Release(7) 应认领当前最大值")
	}
	if got := g.Last(key); got != 5 {
		t.Fatalf("任意回滚顺序都应退回到已落库地板 5，实得 %d", got)
	}

	accept(t, g, key, 6)
	accept(t, g, key, 7)
}

// TestMultiInflightRollbackKeepsStaleWritesRejected 回滚到多格之后的地板仍
// 必须挡陈旧写：多格支持不能把「恢复点静默回退」重新打开。
func TestMultiInflightRollbackKeepsStaleWritesRejected(t *testing.T) {
	g := NewGate()
	const key = "k1"

	accept(t, g, key, 5)
	accept(t, g, key, 6)
	accept(t, g, key, 8)
	g.Release(key, 8)
	g.Release(key, 6)

	if got := g.Last(key); got != 5 {
		t.Fatalf("地板应为 5，实得 %d", got)
	}
	if err := g.Accept(key, 3); !errors.Is(err, ErrStaleSeq) {
		t.Fatalf("地板 5 之下的 seq=3 必须仍被拒，实得 %v", err)
	}
}

// TestReleaseUnknownInflightIsNoop 未在途的序号回滚不得改动任何状态
// （重复 Release 是正常形态：交还闸不是错误路径）。
func TestReleaseUnknownInflightIsNoop(t *testing.T) {
	g := NewGate()
	const key = "k1"
	accept(t, g, key, 5)

	if g.Release(key, 4) {
		t.Fatal("从未 Accept 的序号不得被 Release 认领")
	}
	if !g.Release(key, 5) {
		t.Fatal("在途序号应可回滚")
	}
	if g.Release(key, 5) {
		t.Fatal("重复 Release 应为 no-op（不得二次回滚）")
	}
	if got := g.Last(key); got != 0 {
		t.Fatalf("重复 Release 后应保持无记录，实得 %d", got)
	}
}

// TestReleaseRestoresPreviousHighWaterMark 钉住 Release 的回滚语义。
//
// 背景：Release 早先走 delete(last, key)，只为了让同序号可重试。但 last 只存
// 最大值，删记录等于把**上一个已成功落库的序号**一起抹掉——闸的地板从 5 跌回
// 「无记录」，seq=3 的陈旧慢写便畅通无阻，恢复点静默回退，正是本闸存在的
// 理由被自己打开。本测试走完整条路径，不直接调内部字段。
func TestReleaseRestoresPreviousHighWaterMark(t *testing.T) {
	g := NewGate()
	const key = "k1"

	// 首个写入成功落库：地板 = 5。
	if err := g.Accept(key, 5); err != nil {
		t.Fatalf("首个写入应通过: %v", err)
	}
	// 第二个写入接受后落库失败 → 必须回滚。
	if err := g.Accept(key, 7); err != nil {
		t.Fatalf("更大的序号应通过: %v", err)
	}
	if !g.Release(key, 7) {
		t.Fatalf("Release 应认领 seq=7（last 恰为 7）")
	}

	if got := g.Last(key); got != 5 {
		t.Fatalf("回滚后地板应是上一个已落库的 5，实得 %d——回滚成删记录会让地板跌到 0", got)
	}

	// 关键断言：陈旧的 seq=3 必须仍被拒。
	if err := g.Accept(key, 3); err == nil {
		t.Fatalf("seq=3 不该通过：seq=5 已成功落库，回滚不该把它变回可写（恢复点静默回退）")
	}

	// 同序号重试仍应放行——Release 的本职不能被前值保留破坏。
	if err := g.Accept(key, 7); err != nil {
		t.Fatalf("seq=7 重试应放行: %v", err)
	}
}

// TestReleaseWithoutHistoryClearsGate 覆盖「本就没有前值」时退化成删除的分支。
func TestReleaseWithoutHistoryClearsGate(t *testing.T) {
	g := NewGate()
	const key = "fresh"

	if err := g.Accept(key, 1); err != nil {
		t.Fatalf("首个写入应通过: %v", err)
	}
	if !g.Release(key, 1) {
		t.Fatalf("Release 应认领 seq=1")
	}
	if got := g.Last(key); got != 0 {
		t.Fatalf("无前值时回滚应退回「无记录」（0），实得 %d", got)
	}
	// 无前值场景下同序号本就可重试——确认闸确实松开。
	if err := g.Accept(key, 1); err != nil {
		t.Fatalf("无前值时同序号应可重试: %v", err)
	}
}

// TestReleaseIgnoresSupersededSeq 确认并发场景下不误退：期间已有更新的写入落地时，
// Release 必须不动任何状态（否则会把新写的闸退回去，给陈旧写开口子）。
func TestReleaseIgnoresSupersededSeq(t *testing.T) {
	g := NewGate()
	const key = "k1"

	if err := g.Accept(key, 3); err != nil {
		t.Fatalf("seq=3 应通过: %v", err)
	}
	if err := g.Accept(key, 9); err != nil {
		t.Fatalf("seq=9 应通过: %v", err)
	}
	// seq=3 的慢写此刻落库失败，但它早已被 9 取代。
	if g.Release(key, 3) {
		t.Fatalf("last=9 ≠ 3，Release 不该认领")
	}
	if got := g.Last(key); got != 9 {
		t.Fatalf("Release 未认领时状态不应变，实得 %d", got)
	}
}

// TestSeedInvalidatesStaleRollbackTarget 确认 Seed 抬高基线后作废旧的前值：
// 重启场景下内存里的历史本就不可信，退回它等于退回一个陈旧地板。
func TestSeedInvalidatesStaleRollbackTarget(t *testing.T) {
	g := NewGate()
	const key = "k1"

	if err := g.Accept(key, 2); err != nil { // prev=0, last=2
		t.Fatalf("seq=2 应通过: %v", err)
	}
	if err := g.Accept(key, 4); err != nil { // prev=2, last=4
		t.Fatalf("seq=4 应通过: %v", err)
	}
	g.Seed(key, 10) // 基线抬到 10，旧前值 2 作废

	// last 已是 10，seq=4 不再是当前最大值，Release 不该认领。
	if g.Release(key, 4) {
		t.Fatalf("Seed 抬高基线后 last=10，Release(4) 不该认领")
	}
	if got := g.Last(key); got != 10 {
		t.Fatalf("Seed 抬高基线后地板应为 10，实得 %d", got)
	}
	if err := g.Accept(key, 3); err == nil {
		t.Fatalf("Seed 基线 10 之下，seq=3 必须被拒")
	}
}

// TestSeedRestoresBaselineAcrossRestart 重启后用已持久化的事实灌基线，
// 上一进程的陈旧写入必须重新被拒——这正是本闸要防的「恢复点静默回退」。
//
// 头两步刻意断言**失效**行为：空闸会畅通写入陈旧数据。
// 这是本包已声明的局限（见 Gate 文档「与收编源的行为一致性」节），必须钉住，
// 否则有人日后把闸改成持久化时不会知道这里曾经是靠 Seed 补上的。
func TestSeedRestoresBaselineAcrossRestart(t *testing.T) {
	// 上一进程写到 seq=9
	g := NewGate()
	if err := g.Accept("k", 9); err != nil {
		t.Fatal(err)
	}

	// 重启：新进程，闸是空的 —— 陈旧数据畅通写入（已声明的局限）
	g2 := NewGate()
	if err := g2.Accept("k", 5); err != nil {
		t.Fatalf("空闸本就该接受（无基线可拒）；若将来闸改为持久化，这条会红，"+
			"说明 Seed 已不再必需: %v", err)
	}

	// 用存储层读回的持久化事实灌基线
	g2.Seed("k", 9)
	if err := g2.Accept("k", 4); err == nil {
		t.Fatal("Seed 之后陈旧数据必须被拒")
	}
	if err := g2.Accept("k", 10); err != nil {
		t.Fatalf("Seed 之后更新的写入应放行: %v", err)
	}
}

// TestSeedIgnoresDegenerateInput 空键与零序号不得污染基线。
func TestSeedIgnoresDegenerateInput(t *testing.T) {
	g := NewGate()
	g.Seed("", 9)
	g.Seed("k", 0)
	if g.Last("") != 0 || g.Last("k") != 0 {
		t.Fatalf("退化输入不得写入基线: %q=%d k=%d", "", g.Last(""), g.Last("k"))
	}
	// 退化 Seed 之后仍可正常接受首个写入
	if err := g.Accept("k", 1); err != nil {
		t.Fatalf("应正常接受首个写入: %v", err)
	}
}

// TestSeedDoesNotLowerBaseline Seed 不得把基线退回去——重复 Seed 同一份事实
// 应幂等，用更小的 seq 也不该削弱已建立的基线。
func TestSeedDoesNotLowerBaseline(t *testing.T) {
	g := NewGate()
	g.Seed("k", 9)
	g.Seed("k", 3) // 陈旧或错误的读回结果
	g.Seed("k", 9) // 重复灌同一份，幂等
	if g.Last("k") != 9 {
		t.Fatalf("基线不应被降低，实得 %d", g.Last("k"))
	}
	if err := g.Accept("k", 8); err == nil {
		t.Fatal("基线 9 之下仍应被拒")
	}
}

// TestSeedAcrossKeysIndependent 不同键各自独立基线。
func TestSeedAcrossKeysIndependent(t *testing.T) {
	g := NewGate()
	g.Seed("k-a", 20)
	if g.Last("k-b") != 0 {
		t.Fatal("未 Seed 的键不应有基线")
	}
	if err := g.Accept("k-b", 1); err != nil {
		t.Fatalf("k-b 应独立接受首个写入: %v", err)
	}
}

// TestStaleSeqIsClassifiable 拒绝原因必须可程序化判定（errors.Is）——
// 调用方要按「陈旧写」与「其它故障」分流，文案不是协议。
func TestStaleSeqIsClassifiable(t *testing.T) {
	g := NewGate()
	accept(t, g, "k", 5)
	err := g.Accept("k", 5)
	if !errors.Is(err, ErrStaleSeq) {
		t.Fatalf("同序号重入必须可 errors.Is 判为 ErrStaleSeq，实得 %v", err)
	}
	// 判定不串：别的错误不能被判成陈旧。
	if errors.Is(err, errors.New("别的")) {
		t.Fatal("errors.Is 不应把任意错误判成陈旧")
	}
}

// TestZeroSeqBypassesMonotonic 零序号视为「未初始化」，不参与单调判定。
func TestZeroSeqBypassesMonotonic(t *testing.T) {
	g := NewGate()
	if err := g.Accept("k", 0); err != nil {
		t.Fatalf("零序号应直接通过: %v", err)
	}
	if got := g.Last("k"); got != 0 {
		t.Fatalf("零序号不应抬高地板，实得 %d", got)
	}
	accept(t, g, "k", 3)
	// 零序号仍不参与判定。
	if err := g.Accept("k", 0); err != nil {
		t.Fatalf("零序号应直接通过: %v", err)
	}
}

// ── kernel#724 的两处修正（专项用例）────────────────────────────────

// TestSeedFloorSurvivesFailedCommit 钉住修正①：Seed 建立的**已落库地板**
// 不得因一次失败提交的回滚而消失。
//
// 缺陷形态（收编时照搬的那一版）：Seed 只写地板、不落在途集里 ⇒
// Release 在「在途集归空」时把地板一并删掉 ⇒ 重启回灌后的第一次落库抖动
// 就把闸清零 ⇒ seq=3 的陈旧慢写畅通无阻——恢复点静默回退，正是本闸要防的事。
func TestSeedFloorSurvivesFailedCommit(t *testing.T) {
	g := NewGate()
	const key = "k1"

	g.Seed(key, 5) // 重启回灌：已持久化的基线 = 5
	if err := g.Accept(key, 6); err != nil {
		t.Fatalf("Accept(6) 应通过: %v", err)
	}
	if !g.Release(key, 6) {
		t.Fatal("Release(6) 应认领当前最大值")
	}
	if got := g.Last(key); got != 5 {
		t.Fatalf("失败提交回滚后地板应保持已落库的 5，实得 %d——跌到 0 会让陈旧慢写畅通", got)
	}
	if got := g.Committed(key); got != 5 {
		t.Fatalf("已落库地板不得因回滚而消失，实得 %d", got)
	}
	// 关键断言：陈旧的 seq=3 必须仍被拒。
	if err := g.Accept(key, 3); !errors.Is(err, ErrStaleSeq) {
		t.Fatalf("地板 5 之下的 seq=3 必须仍被拒，实得 %v", err)
	}
	// 同序号重试仍应放行——回滚的本职不能被地板保留破坏。
	if err := g.Accept(key, 6); err != nil {
		t.Fatalf("seq=6 重试应放行: %v", err)
	}
}

// TestCommitLeavesInflightAndAnchorsFloor 钉住修正②：已落库的序号必须能
// 从在途集摘除（它是「在途」这一定义的出口），且摘除后地板不跌。
func TestCommitLeavesInflightAndAnchorsFloor(t *testing.T) {
	g := NewGate()
	const key = "k1"

	if err := g.Accept(key, 1); err != nil {
		t.Fatalf("Accept(1) 应通过: %v", err)
	}
	if n := g.Pending(key); n != 1 {
		t.Fatalf("Accept 后在途数应为 1，实得 %d", n)
	}
	if !g.Commit(key, 1) {
		t.Fatal("Commit(1) 应认领在途序号")
	}
	if n := g.Pending(key); n != 0 {
		t.Fatalf("已落库的序号必须离场，在途数应为 0，实得 %d（长 run 下在途集无界增长）", n)
	}
	if got := g.Committed(key); got != 1 {
		t.Fatalf("已落库地板应为 1，实得 %d", got)
	}
	if got := g.Last(key); got != 1 {
		t.Fatalf("Commit 后地板应是已落库的 1，实得 %d", got)
	}
	// 已落库的序号不可重写。
	if err := g.Accept(key, 1); !errors.Is(err, ErrStaleSeq) {
		t.Fatalf("已落库的 seq=1 必须仍被拒，实得 %v", err)
	}
}

// TestReleaseAfterCommitFallsBackToCommittedFloor Commit 之后再失败一次时，
// 地板必须回落到**已落库地板**，而不是跌到 0。
func TestReleaseAfterCommitFallsBackToCommittedFloor(t *testing.T) {
	g := NewGate()
	const key = "k1"

	if err := g.Accept(key, 1); err != nil {
		t.Fatalf("Accept(1) 应通过: %v", err)
	}
	g.Commit(key, 1) // 1 号已落库
	if err := g.Accept(key, 2); err != nil {
		t.Fatalf("Accept(2) 应通过: %v", err)
	}
	if !g.Release(key, 2) {
		t.Fatal("Release(2) 应认领当前最大值")
	}
	if got := g.Last(key); got != 1 {
		t.Fatalf("地板应回落到已落库的 1，实得 %d——跌到 0 会让陈旧慢写畅通", got)
	}
	// 2 号可重试（回滚的本职）。
	if err := g.Accept(key, 2); err != nil {
		t.Fatalf("seq=2 重试应放行: %v", err)
	}
}

// TestCommitUnknownOrRepeatedSeqIsNoop 未在途 / 重复 Commit 必须是 no-op
// （交还闸不是错误路径，且不得改动任何状态）。
func TestCommitUnknownOrRepeatedSeqIsNoop(t *testing.T) {
	g := NewGate()
	const key = "k1"

	if err := g.Accept(key, 5); err != nil {
		t.Fatalf("Accept(5) 应通过: %v", err)
	}
	if g.Commit(key, 4) {
		t.Fatal("从未 Accept 的序号不得被 Commit 认领")
	}
	if !g.Commit(key, 5) {
		t.Fatal("在途序号应可 Commit")
	}
	if g.Commit(key, 5) {
		t.Fatal("重复 Commit 应为 no-op")
	}
	if got := g.Last(key); got != 5 {
		t.Fatalf("重复 Commit 后状态不应变，实得 %d", got)
	}
	if got := g.Committed(key); got != 5 {
		t.Fatalf("已落库地板应为 5，实得 %d", got)
	}
}

// TestPendingTracksInflight 在途计数必须随 Accept/Commit/Release 精确变化。
func TestPendingTracksInflight(t *testing.T) {
	g := NewGate()
	const key = "k1"

	accept(t, g, key, 1)
	accept(t, g, key, 2)
	if n := g.Pending(key); n != 2 {
		t.Fatalf("在途数应为 2，实得 %d", n)
	}
	g.Commit(key, 2)
	if n := g.Pending(key); n != 1 {
		t.Fatalf("Commit 后在途数应为 1，实得 %d", n)
	}
	g.Release(key, 1)
	if n := g.Pending(key); n != 0 {
		t.Fatalf("全部离场后在途数应为 0，实得 %d", n)
	}
}

// TestConcurrentAcceptRelease 并发形态：多个环节同时 Accept/Release，
// 闸不得出现数据竞争，且地板不得被回滚到「无」（陈旧写畅通）。
// 本用例在 -race 下才有意义（CI 跑 -race）。
func TestConcurrentAcceptRelease(t *testing.T) {
	g := NewGate()
	const key = "k"

	accept(t, g, key, 1)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(base uint64) {
			defer wg.Done()
			seq := base * 10
			for j := uint64(1); j <= 5; j++ {
				if err := g.Accept(key, seq+j); err == nil {
					g.Release(key, seq+j)
				}
			}
		}(uint64(i + 2))
	}
	wg.Wait()

	// 地板必须是某个已接受过的序号（不得因并发回滚跌成 0 —— 那会让陈旧写通行）。
	if got := g.Last(key); got == 0 {
		t.Fatalf("并发回滚后地板不得跌成 0（会让陈旧写畅通）")
	}
}
