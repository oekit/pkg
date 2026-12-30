package encoding

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"io"

	"github.com/oekit/pkg/internal/nilcheck"
)

// ===== 增量哈希读面（#740）=====

// HashingReader 是「边读边算摘要」的读面包装：读过的字节实时喂进
// 哈希器，[HashingReader.Sum] 随时取当前摘要。
//
// 补这一面的根因：不可重绕的流（网络响应、管道、上传体）算摘要
// 此前只有两条路——① 先落盘再读一遍（多一遍 I/O + 落盘空间），
// ② 全量读进内存再算（大文件直接爆内存）。[Sha256Tee] 是写侧的
// 对偶（写出去时顺带算），本类型是**读侧**的对偶。
//
// 判据：
//   - [HashingReader.Read] 的 err/EOF **原样透传**（读侧的失败语义
//     不许被包装成别的错误——调用方靠它区分「读完」与「读坏了」）；
//   - 喂给哈希器的字节与读到的一致（多写/少写都会让摘要失真）；
//   - [HashingReader.Sum] **幂等**（重复取同值，摘要只读不重算）。
//
// 底层 [io.Reader] 的其它能力（如 Closer）**由调用方自理**——本类型
// 不持有也不关闭底层 reader（关闭权归持有方，避免双关）。
type HashingReader struct {
	r io.Reader
	h hash.Hash
}

// NewHashingReader 建立「边读边算」的读面包装：r 为底层读源，
// h 为摘要算法（通常 crypto/sha256.New()）。
//
// r 或 h 为 nil（含 typed-nil，如 (*bytes.Reader)(nil)，#973）⇒ 构造期
// panic（fail-fast，仓规总则①）——nil 读源/哈希器会让每次 Read 都崩在
// 一个与调用点无关的位置。
func NewHashingReader(r io.Reader, h hash.Hash) *HashingReader {
	if nilcheck.IsNilInterface(r) {
		panic("encoding: NewHashingReader 的 r 不能为 nil（fail-fast，仓规总则①）")
	}
	if nilcheck.IsNilInterface(h) {
		panic("encoding: NewHashingReader 的 h 不能为 nil（fail-fast，仓规总则①）")
	}
	return &HashingReader{r: r, h: h}
}

// Read 从底层读源读数据并同步喂进哈希器，返回值与底层语义一致
// （n、err 原样透传）。
//
// 读到数据但同时带 err（如 n>0 且 err==io.EOF）时，**先喂哈希再返回**
// ——否则最后一段字节不进摘要，算出的校验和与实际内容不符（静默错账）。
func (hr *HashingReader) Read(p []byte) (int, error) {
	n, err := hr.r.Read(p)
	if n > 0 {
		// hash.Hash 的 Write 按契约恒返回 (len(p), nil)，不吞错误。
		_, _ = hr.h.Write(p[:n])
	}
	return n, err
}

// Sum 返回当前摘要的十六进制文本（与 [Sha256Hex] 同编码形态）。
//
// **幂等**：重复取同值（摘要只读不重算）——调用方可以在读完后
// 多处取摘要（如写进日志 + 写进 manifest），不必缓存第一次的结果。
func (hr *HashingReader) Sum() string {
	return hex.EncodeToString(hr.h.Sum(nil))
}

// ===== Base64URL 带填充变体的字节对（#744）=====

// Base64URLEncodeBytes 返回字节切片的 Base64 URL 安全编码（**带填充**
// 变体，base64.URLEncoding，末尾补 '='）。
//
// ⚠️ 带填充；无填充请用 [Base64RawURLEncodeBytes]。
// 与同族其余字节入口同构（[Base64EncodeBytes] / [Base64RawEncodeBytes] /
// [Base64RawURLEncodeBytes]）——四字母表 × 填充/无填充 = 八入口齐备，
// 本函数补齐带填充 URL 字母表这一格（此前是唯一缺口）。
func Base64URLEncodeBytes(b []byte) string {
	return base64.URLEncoding.EncodeToString(b)
}

// Base64URLDecodeBytes 解码 Base64 URL 安全编码为原始字节（**带填充**
// 变体，base64.URLEncoding）。
//
// ⚠️ 带填充；无填充请用 [Base64RawURLDecodeBytes]。
func Base64URLDecodeBytes(s string) ([]byte, error) {
	return base64.URLEncoding.DecodeString(s)
}

// NewHashingSHA256Reader 是 [NewHashingReader] 的 SHA-256 便捷形态：
// 摘要算法固定为 SHA-256（最常见的形态），免去调用方每次 new 算法。
func NewHashingSHA256Reader(r io.Reader) *HashingReader {
	return NewHashingReader(r, sha256.New())
}
