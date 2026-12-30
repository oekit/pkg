package sse

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/oekit/pkg/internal/nilcheck"
)

// Frame 是客户端侧解析出的一帧 SSE 消息——应答器侧 [Event] 的消费侧对偶。
//
// 字段取值口径（规范层与本库层分层如下，**不要混为一谈**）：
//
//   - ID/HasID：id: 帧的游标值。HasID 为 false 表示本帧没有**可用的**
//     id: 帧（ID 无意义，取零值）。判据分两层：
//     · 规范层（WHATWG SSE）：只规定「id 值**含 U+0000 则整字段忽略**」
//     ——规范**不要求 id 是数字**；
//     · 本库层（自家口径，**不是**规范要求）：id 还必须能解析成十进制无
//     符号整数，否则同样整字段忽略（空串/UUID 等非数字/溢出）——不推进
//     游标、不报错（流里一个畸形字段不该掐断整条连接）。
//     由此的如实声明：面对用 UUID 等**非数字 id** 的服务端，本库解析出的
//     帧 HasID 恒为 false ⇒ [ClientCursor] 无游标可比，「按 id 去重」对
//     这类服务端退化为**全收**（方向安全：宁可重复消费、不静默丢事件）。
//     空 id: 帧（WHATWG 会把 last event id 重置为空串）本库**不支持该
//     重置语义**——按本库口径判非法游标、整字段忽略，游标不动。
//   - Type：event: 帧的事件类型；空表示本帧没有 event: 帧（消费方按规范
//     视作 "message"）。
//   - HasData/Data：data: 帧的内容，多行 data 按 "\n" 连接（末尾换行已去）。
//     HasData 区分「没有 data 帧」与「data 帧值为空串」两种形态——规范下
//     前者不派发事件、后者派发空数据事件，消费方据此判定。
//   - Comment：注释帧（以 ':' 开头的行，如心跳保活帧）文本，多行按 "\n"
//     连接；非注释帧为空串。规范要求客户端**忽略**注释行，本类型把它带出来
//     是为了让消费方能观测心跳到达，而不必自己再扫一遍字节流。
//
// 显式 id: 0 会被解析成 HasID=true 且 ID=0——但 0 是「无游标」哨兵、不是
// 合法事件 ID（#564），消费侧按非法游标跳过（见 [ClientCursor.Advance]）。
type Frame struct {
	// ID 是 id: 帧的游标值（十进制无符号——**本库口径**，非 WHATWG 要求）。
	// 仅当 HasID 为 true 时有意义。
	ID uint64
	// HasID 标记本帧是否带 id: 帧。
	HasID bool
	// Type 是 event: 帧的事件类型；空表示本帧没有 event: 帧。
	Type string
	// HasData 标记本帧是否带 data: 帧。
	HasData bool
	// Data 是 data: 各行的内容（多行按 "\n" 连接，末尾换行已去）。
	Data string
	// Comment 是注释帧文本；非注释帧为空串。
	Comment string
}

// FrameReader 客户端侧帧读取器：持有读缓冲，跨帧连续读取不丢字节。
//
// 用法（消费端骨架——注释只透传观测、**绝不 continue 丢帧**：注释与
// data 同块是规范合法形态，按注释跳过会把同帧的事件一起丢掉）：
//
//	fr := sse.NewFrameReader(resp.Body)
//	cursor := sse.NewClientCursor(lastEventID)
//	for {
//	    f, err := fr.ReadFrame()
//	    if err == io.EOF {
//	        break
//	    }
//	    if err != nil {
//	        return err
//	    }
//	    if f.Comment != "" {
//	        observe(f.Comment) // 心跳注释帧：透传观测，不跳过同帧的 data
//	    }
//	    if !f.HasData {
//	        continue // 无 data 帧（id-only / event-only / 纯注释）：按规范不派发事件
//	    }
//	    if !cursor.Advance(f) {
//	        continue // 已在游标之内 ⇒ 跳过
//	    }
//	    handle(f)
//	}
//
// 单行长度有上限（缺省 [DefaultMaxLineBytes] = 1 MiB，可经
// [WithMaxLineBytes] 调整）：超限 [ReadFrame]/[ParseFrame] 返回
// [ErrLineTooLong]，网络直连的解析面不接受无界行长导致的无界内存。
type FrameReader struct {
	src        byteSource
	maxLine    int
	bomChecked bool // 流开头 UTF-8 BOM 只剥离一次（#866）
}

// DefaultMaxLineBytes 单行字节上限缺省值：1 MiB。
//
// 取值理由（按仓规「跨区间取值须声明理由」）：网络直连的解析面读的是
// **不可信字节流**，行缓冲无上限即可被对端撑爆内存。1 MiB 与仓内既有
// 行级水位同口径（procx 的 maxLineLen、bufiox 的 tailMaxLineSize 均为
// 1<<20），SSE 的 id/event/data 单行远低于此——正常流量不感知。
// 上游单行可能更大（长文本增量、base64 附件等）时用 [WithMaxLineBytes]
// 显式上调（#833）。
const DefaultMaxLineBytes = 1 << 20 // 1 MiB

// FrameReaderOption FrameReader 的构造选项（仓规禁裸 Option）。
type FrameReaderOption func(*FrameReader)

// WithMaxLineBytes 覆盖单行字节上限（缺省 [DefaultMaxLineBytes]）。
// n 必须为正数，否则构造期 panic fail-fast（仓规总则①）。
func WithMaxLineBytes(n int) FrameReaderOption {
	return func(fr *FrameReader) {
		if n <= 0 {
			panic("sse: WithMaxLineBytes 上限必须为正数（fail-fast，仓规总则①）")
		}
		fr.maxLine = n
	}
}

// NewFrameReader 建立帧读取器（单行上限为 [DefaultMaxLineBytes]）。
// r 为 nil（含 typed-nil，如 (*bytes.Reader)(nil)，#973）时 panic（构造期
// fail-fast，仓规总则①——与 [ReplaySince] 的 nil replay 同口径）。
func NewFrameReader(r io.Reader) *FrameReader {
	return NewFrameReaderWithOptions(r)
}

// NewFrameReaderWithOptions 建立帧读取器并应用选项（如 [WithMaxLineBytes]
// 上调单行上限，#833）。r 为 nil（含 typed-nil，#973）时 panic（构造期
// fail-fast）。
func NewFrameReaderWithOptions(r io.Reader, opts ...FrameReaderOption) *FrameReader {
	if nilcheck.IsNilInterface(r) {
		panic("sse: NewFrameReader 缺 io.Reader（fail-fast，仓规总则①）")
	}
	fr := &FrameReader{src: bufio.NewReader(r), maxLine: DefaultMaxLineBytes}
	for _, opt := range opts {
		if opt != nil {
			opt(fr)
		}
	}
	return fr
}

// ParseFrame 从 r 读一帧 SSE 消息。
//
// 一次性便利入口：逐字节读取、**不预读**（不会吃掉帧之后的字节），因此在
// 同一 reader 上连续调用也不会丢数据；但逐字节读没有缓冲，长连接场景请用
// [FrameReader]（带缓冲，快）。
//
// 语义与 [FrameReader.ReadFrame] 完全一致。
func ParseFrame(r io.Reader) (Frame, error) {
	if nilcheck.IsNilInterface(r) {
		panic("sse: ParseFrame 缺 io.Reader（fail-fast，仓规总则①）")
	}
	// 流开头的 UTF-8 BOM 按 WHATWG SSE 规范剥离（#866）：不剥则首行字段名
	// 粘上 "\ufeff" 落 default 被忽略，整条首事件静默丢失。
	return parseFrame(stripUTF8BOM(&singleByteReader{r: r}), DefaultMaxLineBytes)
}

// ReadFrame 读一帧。
//
// 帧边界：以空行分隔（SSE 规范的事件分帧符）。空块（既无 data、无 id、
// 无 event、无注释）按规范忽略并继续读下一块。流末尾没有空行收尾的残块
// 按规范丢弃并返回 io.EOF（WHATWG SSE：EOF 时待处理数据一律丢弃）。
// 流开头的 UTF-8 BOM（EF BB BF）在首次读取时按规范剥离（#866）。
func (fr *FrameReader) ReadFrame() (Frame, error) {
	maxLine := fr.maxLine
	if maxLine <= 0 {
		maxLine = DefaultMaxLineBytes
	}
	if !fr.bomChecked {
		// 流开头 UTF-8 BOM（EF BB BF）只剥离一次（#866）；非 BOM 前缀字节
		// 由 stripUTF8BOM 原样回放，不丢数据。
		fr.bomChecked = true
		fr.src = stripUTF8BOM(fr.src)
	}
	return parseFrame(fr.src, maxLine)
}

// parseFrame 是 [FrameReader.ReadFrame] 与 [ParseFrame] 的共同内核。
func parseFrame(src byteSource, maxLine int) (Frame, error) {
	for {
		var (
			frame        Frame
			dataLines    []string
			commentLines []string
		)
		for {
			line, err := readLine(src, maxLine)
			if err != nil {
				if errors.Is(err, io.EOF) {
					// 流末尾：按规范丢弃未分帧的残块。
					return Frame{}, io.EOF
				}
				return Frame{}, err
			}
			if line == "" {
				// 空行 = 事件分帧符 ⇒ 本块结束。
				if len(dataLines) == 0 && len(commentLines) == 0 && !frame.HasID && frame.Type == "" {
					break // 空块：忽略，继续读下一块
				}
				if len(dataLines) > 0 {
					frame.HasData = true
					frame.Data = strings.Join(dataLines, "\n")
				}
				if len(commentLines) > 0 {
					frame.Comment = strings.Join(commentLines, "\n")
				}
				return frame, nil
			}
			if strings.HasPrefix(line, ":") {
				// 注释行：规范要求客户端忽略，本类型带出来供消费方观测心跳。
				commentLines = append(commentLines, strings.TrimPrefix(line[1:], " "))
				continue
			}
			name, value := line, ""
			if i := strings.IndexByte(line, ':'); i >= 0 {
				name, value = line[:i], line[i+1:]
				value = strings.TrimPrefix(value, " ")
			}
			switch name {
			case "event":
				frame.Type = value
			case "data":
				dataLines = append(dataLines, value)
			case "id":
				if strings.ContainsRune(value, 0) {
					break // 含 U+0000：WHATWG 规范规定的整字段忽略
				}
				id, perr := strconv.ParseUint(value, 10, 64)
				if perr != nil {
					// 本库口径（非规范要求）：非十进制无符号——空串/UUID 等
					// 非数字/溢出，整字段忽略（不报错、不推进游标）。
					break
				}
				frame.ID, frame.HasID = id, true
			default:
				// 未知字段（retry 等）：忽略
			}
		}
	}
}

// ErrLineTooLong 单行超过上限（缺省 [DefaultMaxLineBytes] 1 MiB，可经
// [WithMaxLineBytes] 调整）：解析面立即报错中止，不继续无界缓冲。
// 文案含 "line too long" 语义（便于对端/日志侧检索），errors.Is 可判。
var ErrLineTooLong = errors.New("sse: line too long（单行超过上限，拒绝无界缓冲）")

// readLine 读一行：按 SSE 规范的三种行终止符（CRLF / LF / CR）切分，返回
// 不含终止符的行内容。
//
// 行尾无终止符时（流末尾残行）返回内容与 nil error；下一次调用返回
// io.EOF。
//
// 行长超过 maxLine 时返回 [ErrLineTooLong]（缓冲在上限处停止增长，
// 不随对端输入无界扩张）。
func readLine(src byteSource, maxLine int) (string, error) {
	if maxLine <= 0 {
		maxLine = DefaultMaxLineBytes
	}
	var buf []byte
	for {
		c, err := src.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && len(buf) > 0 {
				return string(buf), nil
			}
			return "", err
		}
		switch c {
		case '\n':
			return string(buf), nil
		case '\r':
			// CRLF 是一整个终止符；裸 CR 也是终止符。读一个字节判定：
			// 是 LF 就吃掉，不是 LF 就放回（它属于下一行）。
			next, nerr := src.ReadByte()
			if nerr == nil && next != '\n' {
				if uerr := src.UnreadByte(); uerr != nil {
					return "", uerr
				}
			}
			return string(buf), nil
		default:
			if len(buf) >= maxLine {
				return "", fmt.Errorf("%w（上限 %d 字节）", ErrLineTooLong, maxLine)
			}
			buf = append(buf, c)
		}
	}
}

// byteSource 逐字节源：ReadByte 取下一个字节，UnreadByte 把刚取的字节
// 放回（最多回退一个）。bufio.Reader 与 [singleByteReader] 都满足它。
type byteSource interface {
	ReadByte() (byte, error)
	UnreadByte() error
}

// stripUTF8BOM 剥离流开头的 UTF-8 BOM（0xEF 0xBB 0xBF，#866）：读至多 3
// 字节判定，命中则吞掉；非 BOM 前缀原样回放（[prefixSource]），不丢字节。
// 流长度不足 3 字节时已读字节同样回放。
func stripUTF8BOM(src byteSource) byteSource {
	var b [3]byte
	n := 0
	for n < 3 {
		c, err := src.ReadByte()
		if err != nil {
			break
		}
		b[n] = c
		n++
	}
	if n == 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return src
	}
	if n == 0 {
		return src
	}
	return &prefixSource{prefix: append([]byte(nil), b[:n]...), src: src}
}

// prefixSource 把一段未消费字节回放到 byteSource 前面（BOM 探测未命中时
// 的回放缓冲）。UnreadByte 语义与底层源一致：刚读到的字节可放回一个。
type prefixSource struct {
	prefix  []byte
	src     byteSource
	last    byte
	valid   bool // last 可被 UnreadByte 放回
	fromSrc bool // last 来自 src（否则来自 prefix）
}

func (p *prefixSource) ReadByte() (byte, error) {
	if len(p.prefix) > 0 {
		c := p.prefix[0]
		p.prefix = p.prefix[1:]
		p.last, p.valid, p.fromSrc = c, true, false
		return c, nil
	}
	c, err := p.src.ReadByte()
	if err != nil {
		p.valid = false
		return 0, err
	}
	p.last, p.valid, p.fromSrc = c, true, true
	return c, nil
}

func (p *prefixSource) UnreadByte() error {
	if !p.valid {
		return errDoubleUnread
	}
	p.valid = false
	if p.fromSrc {
		return p.src.UnreadByte()
	}
	p.prefix = append([]byte{p.last}, p.prefix...)
	return nil
}

// errDoubleUnread 是内部不变量错误：连续两次 UnreadByte 不被支持。
var errDoubleUnread = errors.New("sse: 连续 UnreadByte 不受支持")

// singleByteReader 把 io.Reader 包成逐字节读取器。
//
// 为什么需要它：[ParseFrame] 承诺「不预读」（在同一个 reader 上连续调用
// 不丢帧之间的字节），而 bufio.Reader 一次会读满缓冲——预读到的字节会随
// 缓冲一起被丢掉。长连接场景走 [FrameReader]（有缓冲、快），一次性读取
// 走本类型（逐字节、精确）。
type singleByteReader struct {
	r    io.Reader
	buf  [1]byte
	last byte
	pend bool
}

// ReadByte 取下一个字节。
func (s *singleByteReader) ReadByte() (byte, error) {
	if s.pend {
		s.pend = false
		return s.last, nil
	}
	if _, err := io.ReadFull(s.r, s.buf[:]); err != nil {
		return 0, err
	}
	s.last = s.buf[0]
	return s.last, nil
}

// UnreadByte 把刚取的字节放回（最多一个）。
func (s *singleByteReader) UnreadByte() error {
	if s.pend {
		return errDoubleUnread
	}
	s.pend = true
	return nil
}

// ClientCursor 客户端侧消费游标：记录已消费的最大事件 ID——应答器侧
// [Cursor] 的消费侧对偶。
//
// [Cursor.Accept] 回答的是「这一帧要不要写出去」（应答器侧），本类型回答
// 的是「这一帧要不要消费」（消费侧）。两者判据同源：**ID 严格大于游标才算
// 新事件**。
//
// 消费侧去重的常见写法是「见过的 ID 塞进 map」——那是无界内存（长连接下
// 只增不减）。本类型把同一判据塌缩成一次整数比较，**内存有界 O(1)**：
// 去重状态只有一个最大 ID。
//
// ClientCursor 不是并发安全的：每个消费端持有自己的副本，只在消费端单
// goroutine 内推进（与应答器侧 [Cursor] 同口径——那边也明写「不是并发
// 安全的」）。并发 Advance 与读 [ClientCursor.Last] 无同步，在 -race 下
// 判红。
type ClientCursor struct {
	last uint64
}

// NewClientCursor 以游标值建立消费游标（通常来自 Last-Event-ID，0 = 无游标）。
func NewClientCursor(after uint64) ClientCursor { return ClientCursor{last: after} }

// Last 已消费的最大事件 ID：断线重连时可作为 Last-Event-ID 回传。
func (c *ClientCursor) Last() uint64 { return c.last }

// Advance 判定该帧是否应被消费，并推进游标：
//
//   - 帧没有 id: 帧（HasID=false）⇒ 无法按游标去重，返回 true（消费），
//     游标不变（没有 id 就没有新的游标信息）；
//   - 帧带 id: 0 ⇒ 0 是「无游标」哨兵、不是合法事件 ID（#564），按非法
//     游标跳过（返回 false），游标不变——与应答器侧 [Cursor.Accept] 恒拒绝
//     ID=0 同口径；
//   - id <= 游标 ⇒ 已消费过（重连补发/重复广播），跳过（返回 false），
//     游标不变；
//   - id > 游标 ⇒ 新事件：消费（返回 true）并把游标推进到 id。
func (c *ClientCursor) Advance(f Frame) bool {
	if !f.HasID {
		return true
	}
	if f.ID == 0 {
		return false
	}
	if f.ID <= c.last {
		return false
	}
	c.last = f.ID
	return true
}

// AheadOf 判断事件 ID 是否严格大于给定游标（= 在游标之后 = 新事件）。
//
// 这是消费侧去重的判据原语：**id <= cursor 即已消费过，跳过**——与
// [ClientCursor.Advance] 同源，也是应答器侧 [Cursor.Accept] 的对偶。
//
// 纯函数、无状态：消费方在「按 ID 过滤」的场景直接用一行判据替代无界的
// 「见过 ID 集合」。
func AheadOf(cursor, id uint64) bool { return id > cursor }
