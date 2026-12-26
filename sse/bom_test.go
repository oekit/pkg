package sse

import (
	"io"
	"strings"
	"testing"
)

// TestFrameReaderStripsLeadingBOM（#866）：流开头的 UTF-8 BOM 按规范剥离，
// 首事件不得静默丢失；多帧连续读取与 ParseFrame 同口径。
func TestFrameReaderStripsLeadingBOM(t *testing.T) {
	const stream = "\ufeffdata: hello\n\ndata: world\n\n"
	fr := NewFrameReader(strings.NewReader(stream))
	f1, err := fr.ReadFrame()
	if err != nil {
		t.Fatalf("首帧读取失败（BOM 未剥离 ⇒ 首事件静默丢失）: %v", err)
	}
	if !f1.HasData || f1.Data != "hello" {
		t.Fatalf("首帧 = %+v, want HasData Data=hello", f1)
	}
	f2, err := fr.ReadFrame()
	if err != nil {
		t.Fatalf("次帧读取失败: %v", err)
	}
	if !f2.HasData || f2.Data != "world" {
		t.Fatalf("次帧 = %+v, want HasData Data=world", f2)
	}
	if _, eofErr := fr.ReadFrame(); eofErr != io.EOF {
		t.Fatalf("流末尾应 io.EOF, got %v", eofErr)
	}

	// ParseFrame 同样剥 BOM。
	f, err := ParseFrame(strings.NewReader(stream))
	if err != nil || !f.HasData || f.Data != "hello" {
		t.Fatalf("ParseFrame(BOM 流) = (%+v, %v), want Data=hello", f, err)
	}

	// 无 BOM 控制组：行为不变。
	f, err = ParseFrame(strings.NewReader("data: plain\n\n"))
	if err != nil || f.Data != "plain" {
		t.Fatalf("无 BOM 控制组 = (%+v, %v), want Data=plain", f, err)
	}
	// 不以 BOM 开头但首字节是 0xEF 的内容不得被误吞（回放不丢字节）。
	f, err = ParseFrame(strings.NewReader("data: \xefx\n\n"))
	if err != nil || !strings.HasPrefix(f.Data, "\xefx") {
		t.Fatalf("非 BOM 前缀被误吞: (%+v, %v)", f, err)
	}
}

// TestFrameReaderBOMBoundaryCR（#866）：BOM 后接 CR 行终止符时，回放缓冲与
// CRLF 探针（UnreadByte）协同正确，不丢字节。
func TestFrameReaderBOMBoundaryCR(t *testing.T) {
	fr := NewFrameReader(strings.NewReader("\ufeffdata: a\rdata: b\r\r"))
	f, err := fr.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !f.HasData || f.Data != "a\nb" {
		t.Fatalf("帧 = %+v, want Data=a\\nb", f)
	}
}
