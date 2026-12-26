package resumable

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

type countingReader struct {
	r     io.Reader
	calls int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.calls++
	return c.r.Read(p)
}

// TestPutChunkWantPlusOneOverflow（#869）：want == MaxInt64 时 want+1 不得
// 溢出回绕成负——探测读面必须真的读底层 reader（而非 N<=0 直接 EOF 把任何
// 输入写成 0 字节）；偏短由 Stat 对账报 ErrChunkSize 且报出真实字节数。
func TestPutChunkWantPlusOneOverflow(t *testing.T) {
	ctx := context.Background()
	m := NewManager(NewMemSessionStore(), NewMemChunkStore())
	s, hit, err := m.Init(ctx, InitReq{
		Owner:     "u1",
		Hash:      "h1",
		Size:      math.MaxInt64,
		ChunkSize: math.MaxInt64, // numChunks=1 ≤ 上限，Init 放行
	}, nil)
	if err != nil || hit {
		t.Fatalf("Init: s=%v hit=%v err=%v", s, hit, err)
	}
	cr := &countingReader{r: strings.NewReader("12345678")}
	err = m.PutChunk(ctx, s.ID, 0, cr, math.MaxInt64)
	if cr.calls == 0 {
		t.Fatalf("底层 reader 未被读取（LimitReader N 溢出回绕）: err=%v", err)
	}
	if !errors.Is(err, ErrChunkSize) {
		t.Fatalf("8 字节偏短应报 ErrChunkSize, got %v", err)
	}
	if !strings.Contains(err.Error(), "写 8 字节") {
		t.Fatalf("错误文案应报实际写入 8 字节: %v", err)
	}
}
