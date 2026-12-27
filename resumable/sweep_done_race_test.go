package resumable

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// sweepDoneRaceStore 在 Abandon 进入前插入钩子：制造「Sweep 的 List 已读到
// 过期的 Uploading 快照 → 会话被并发 Complete 推进到 Done → Sweep 才调
// Abandon」的确定性交错。
type sweepDoneRaceStore struct {
	*MemSessionStore
	beforeAbandon func()
}

func (s *sweepDoneRaceStore) Abandon(ctx context.Context, id string) error {
	if s.beforeAbandon != nil {
		s.beforeAbandon()
	}
	return s.MemSessionStore.Abandon(ctx, id)
}

// TestSweepDoesNotDeleteConcurrentlyDoneSession 回归（#937）：Uploading 快照
// 之后会话被并发 Complete 推进到 Done（Abandon 返回 ErrSessionDone），
// Sweep 不得再按旧快照做破坏性清理——删除刚完成的会话记录会让 Complete
// 的幂等重试从 nil 变成 ErrSessionNotFound，并错误上报一次清扫失败。
func TestSweepDoesNotDeleteConcurrentlyDoneSession(t *testing.T) {
	ctx := context.Background()
	mem := NewMemSessionStore()
	chunks := NewMemChunkStore()
	store := &sweepDoneRaceStore{MemSessionStore: mem}
	m := NewManager(store, chunks)

	s := initSession(t, m) // 10 字节 / 4 字节片 ⇒ 3 片（4/4/2）
	fillAll(t, m, s.ID)
	// 把 UpdatedAt 拨老，让 Sweep 的 List 看到「过期 Uploading」快照。
	mem.mu.Lock()
	mem.sessions[s.ID].sess.UpdatedAt = time.Now().Add(-48 * time.Hour)
	mem.mu.Unlock()

	store.beforeAbandon = func() {
		// 并发 Complete 在 Sweep 的 Abandon 之前把会话推到 Done。
		if err := m.Complete(ctx, s.ID, func(_ context.Context, _ *Session, r io.Reader) error {
			_, err := io.Copy(io.Discard, r)
			return err
		}); err != nil {
			t.Errorf("并发 Complete: %v", err)
		}
	}

	n, err := m.Sweep(ctx, 24*time.Hour)
	if err != nil {
		t.Fatalf("Sweep err = %v，want nil（刚完成的会话不是清扫失败）", err)
	}
	if n != 0 {
		t.Fatalf("Sweep 清掉 %d 个会话，want 0（刚完成、不再过期的会话不该被扫）", n)
	}
	got, gerr := m.sessions.Get(ctx, s.ID)
	if gerr != nil {
		t.Fatalf("刚完成的会话记录被 Sweep 删除: %v", gerr)
	}
	if got.Status != StatusDone {
		t.Fatalf("会话状态 = %v，want done", got.Status)
	}
	// Complete 的 Done 幂等契约必须仍成立：重试仍是 nil（而非 ErrSessionNotFound）。
	if err := m.Complete(ctx, s.ID, func(_ context.Context, _ *Session, _ io.Reader) error {
		t.Error("Done 态重试不应再进 merge")
		return nil
	}); err != nil {
		t.Fatalf("Done 态 Complete 重试 = %v，want nil", err)
	}
	if _, serr := chunks.Stat(ctx, s.ID, 0); !errors.Is(serr, ErrChunkNotFound) {
		t.Fatalf("完成后分片应由 Complete 清理，got %v", serr)
	}
}
