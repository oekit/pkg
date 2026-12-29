package resumable

import "testing"

// #966 回归钉：NewManager 的 fail-fast 守卫必须拦 typed-nil store。
func TestNewManager_TypedNilStorePanics(t *testing.T) {
	sessions := NewMemSessionStore()
	chunks := NewMemChunkStore()
	cases := []struct {
		name     string
		sessions SessionStore
		chunks   ChunkStore
	}{
		{"无类型 nil sessions", nil, chunks},
		{"无类型 nil chunks", sessions, nil},
		{"typed-nil *MemSessionStore", (*MemSessionStore)(nil), chunks},
		{"typed-nil *MemChunkStore", sessions, (*MemChunkStore)(nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewManager(%s) 未 panic（构造期 fail-fast 守卫漏判）", tc.name)
				}
			}()
			NewManager(tc.sessions, tc.chunks)
		})
	}
}
