package sse

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Frame 是客户端侧解析出的一帧 SSE 消息——应答器侧 [Event] 的消费侧对偶。
//
// 字段取值口径（WHATWG SSE 规范）：
//
//   - ID/HasID：id: 帧的游标值。HasID 为 false 表示本帧没有 id: 帧
//     （ID 无意义，取零值）。id: 的值必须是十进制无符号整数才算合法游标；
//     非法值（空串/非数字/溢出/含 NUL）按规范**整字段忽略**——不推进游标、
//     不报错（流里一个畸形字段不该掐断整条连接）。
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
	// ID 是 id: 帧的游标值（十进制无符号）。仅当 HasID 为 true 时有意义。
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
// 用法：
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
//	        continue // 心跳注释帧
//	    }
//	    if !cursor.Advance(f) {
//	        continue // 已在游标之内 ⇒ 跳过
//	    }
//	    handle(f)
//	}
type FrameReader struct {
	src byteSource
}

// NewFrameReader 建立帧读取器。r 为 nil 时 panic（构造期 fail-fast，
// 仓规总则①——与 [ReplaySince] 的 nil replay 同口径）。
func NewFrameReader(r io.Reader) *FrameReader {
	if r == nil {
		panic("sse: NewFrameReader 缺 io.Reader（fail-fast，仓规总则①）")
	}
	return &FrameReader{src: bufio.NewReader(r)}
}

// ParseFrame 从 r 读一帧 SSE 消息。
//
// 一次性便利入口：逐字节读取、**不预读**（不会吃掉帧之后的字节），因此在
// 同一 reader 上连续调用也不会丢数据；但逐字节读没有缓冲，长连接场景请用
// [FrameReader]（带缓冲，快）。
//
// 语义与 [FrameReader.ReadFrame] 完全一致。
func ParseFrame(r io.Reader) (Frame, error) {
	if r == nil {
		panic("sse: ParseFrame 缺 io.Reader（fail-fast，仓规总则①）")
	}
	return parseFrame(&singleByteReader{r: r})
}

// ReadFrame 读一帧。
//
// 帧边界：以空行分隔（SSE 规范的事件分帧符）。空块（既无 data、无 id、
// 无 event、无注释）按规范忽略并继续读下一块。流末尾没有空行收尾的残块
// 按规范丢弃并返回 io.EOF（WHATWG SSE：EOF 时待处理数据一律丢弃）。
func (fr *FrameReader) ReadFrame() (Frame, error) { return parseFrame(fr.src) }

// parseFrame 是 [FrameReader.ReadFrame] 与 [ParseFrame] 的共同内核。
func parseFrame(src byteSource) (Frame, error) {
	for {
		var (
			frame        Frame
			dataLines    []string
			commentLines []string
		)
		for {
			line, err := readLine(src)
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
					break // 含 NUL：按规范整字段忽略
				}
				id, perr := strconv.ParseUint(value, 10, 64)
				if perr != nil {
					break // 非法游标：整字段忽略（不报错、不推进游标）
				}
				frame.ID, frame.HasID = id, true
			default:
				// 未知字段（retry 等）：忽略
			}
		}
	}
}

// readLine 读一行：按 SSE 规范的三种行终止符（CRLF / LF / CR）切分，返回
// 不含终止符的行内容。
//
// 行尾无终止符时（流末尾残行）返回内容与 nil error；下一次调用返回
// io.EOF。
func readLine(src byteSource) (string, error) {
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
