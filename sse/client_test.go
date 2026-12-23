package sse

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestParseFrame_Cases(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		want  Frame
		isEOF bool
	}{
		{
			name: "完整帧：id + event + data",
			raw:  "id: 7\nevent: run.step\ndata: {\"a\":1}\n\n",
			want: Frame{ID: 7, HasID: true, Type: "run.step", HasData: true, Data: "{\"a\":1}"},
		},
		{
			name: "多行 data 按换行连接",
			raw:  "id: 1\ndata: line1\ndata: line2\ndata: line3\n\n",
			want: Frame{ID: 1, HasID: true, HasData: true, Data: "line1\nline2\nline3"},
		},
		{
			name: "注释帧（心跳）单独成帧",
			raw:  ": keepalive\n\n",
			want: Frame{Comment: "keepalive"},
		},
		{
			name: "注释与数据同块",
			raw:  ": ping\nid: 3\ndata: x\n\n",
			want: Frame{ID: 3, HasID: true, HasData: true, Data: "x", Comment: "ping"},
		},
		{
			name: "无 data 帧：HasData 为假",
			raw:  "id: 9\n\n",
			want: Frame{ID: 9, HasID: true},
		},
		{
			name: "空 data 帧：HasData 为真且值为空串",
			raw:  "id: 9\ndata:\n\n",
			want: Frame{ID: 9, HasID: true, HasData: true, Data: ""},
		},
		{
			name: "无 id 帧：HasID 为假",
			raw:  "data: hello\n\n",
			want: Frame{HasData: true, Data: "hello"},
		},
		{
			name: "非法 id 整字段忽略（不推进游标、不报错）",
			raw:  "id: abc\ndata: x\n\n",
			want: Frame{HasData: true, Data: "x"},
		},
		{
			name: "溢出 id 整字段忽略",
			raw:  "id: 18446744073709551616\ndata: x\n\n",
			want: Frame{HasData: true, Data: "x"},
		},
		{
			name: "含 NUL 的 id 整字段忽略",
			raw:  "id: 1\x00\ndata: x\n\n",
			want: Frame{HasData: true, Data: "x"},
		},
		{
			name: "显式 id 0 被解析出但由消费侧判非法",
			raw:  "id: 0\ndata: x\n\n",
			want: Frame{ID: 0, HasID: true, HasData: true, Data: "x"},
		},
		{
			name: "未知字段忽略",
			raw:  "retry: 5000\nid: 2\ndata: x\n\n",
			want: Frame{ID: 2, HasID: true, HasData: true, Data: "x"},
		},
		{
			name: "无冒号行按未知字段忽略",
			raw:  "garbage\nid: 2\ndata: x\n\n",
			want: Frame{ID: 2, HasID: true, HasData: true, Data: "x"},
		},
		{
			name: "CRLF 终止符",
			raw:  "id: 4\r\ndata: x\r\n\r\n",
			want: Frame{ID: 4, HasID: true, HasData: true, Data: "x"},
		},
		{
			name: "裸 CR 终止符",
			raw:  "id: 5\rdata: y\r\r",
			want: Frame{ID: 5, HasID: true, HasData: true, Data: "y"},
		},
		{
			name: "值前导空格只去一个",
			raw:  "data:  two-spaces\n\n",
			want: Frame{HasData: true, Data: " two-spaces"},
		},
		{
			name: "无冒号的数据行：字段名=整行、值为空",
			raw:  "data\n\n",
			want: Frame{HasData: true, Data: ""},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseFrame(strings.NewReader(tc.raw))
			if err != nil {
				t.Fatalf("ParseFrame 报错：%v", err)
			}
			if got != tc.want {
				t.Fatalf("帧解析不符：\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestParseFrame_跨Chunk边界(t *testing.T) {
	raw := "id: 12\nevent: tick\ndata: payload-1\ndata: payload-2\n\n"
	want := Frame{ID: 12, HasID: true, Type: "tick", HasData: true, Data: "payload-1\npayload-2"}

	// 一字节一读：帧被切到任意 chunk 边界都必须解出同一结果。
	got, err := ParseFrame(iotest.OneByteReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("逐字节读报错：%v", err)
	}
	if got != want {
		t.Fatalf("逐字节读结果不符：\n got %+v\nwant %+v", got, want)
	}

	// 缓冲读（bufio）路径同样必须一致。
	fr := NewFrameReader(strings.NewReader(raw))
	got2, err := fr.ReadFrame()
	if err != nil {
		t.Fatalf("缓冲读报错：%v", err)
	}
	if got2 != want {
		t.Fatalf("缓冲读结果不符：\n got %+v\nwant %+v", got2, want)
	}
}

func TestParseFrame_不预读不丢帧(t *testing.T) {
	raw := "id: 1\ndata: first\n\nid: 2\ndata: second\n\n"
	r := strings.NewReader(raw)

	first, err := ParseFrame(r)
	if err != nil {
		t.Fatalf("第一帧报错：%v", err)
	}
	if first.ID != 1 || first.Data != "first" {
		t.Fatalf("第一帧不符：%+v", first)
	}

	second, err := ParseFrame(r)
	if err != nil {
		t.Fatalf("第二帧报错：%v", err)
	}
	if second.ID != 2 || second.Data != "second" {
		t.Fatalf("第二帧不符（帧之间的字节被吃掉）：%+v", second)
	}
}

func TestFrameReader_连续读多帧(t *testing.T) {
	raw := "id: 1\ndata: a\n\n: keepalive\n\nid: 2\ndata: b\n\nid: 3\ndata: c\n\n"
	fr := NewFrameReader(strings.NewReader(raw))

	type item struct {
		id      uint64
		data    string
		comment string
	}
	var got []item
	for {
		f, err := fr.ReadFrame()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrame 报错：%v", err)
		}
		got = append(got, item{id: f.ID, data: f.Data, comment: f.Comment})
	}
	want := []item{
		{id: 1, data: "a"},
		{comment: "keepalive"},
		{id: 2, data: "b"},
		{id: 3, data: "c"},
	}
	if len(got) != len(want) {
		t.Fatalf("帧数不符：got %d want %d（%+v）", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 帧不符：got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestParseFrame_EOF残块丢弃(t *testing.T) {
	// 末尾没有空行收尾 ⇒ 按 SSE 规范丢弃残块并返回 io.EOF。
	_, err := ParseFrame(strings.NewReader("id: 1\ndata: truncated"))
	if !errors.Is(err, io.EOF) {
		t.Fatalf("期望 io.EOF，实际 %v", err)
	}
}

func TestParseFrame_空块忽略(t *testing.T) {
	// 空块（连续空行）按规范忽略，继续读下一块。
	f, err := ParseFrame(strings.NewReader("\n\n\nid: 6\ndata: x\n\n"))
	if err != nil {
		t.Fatalf("ParseFrame 报错：%v", err)
	}
	if f.ID != 6 || f.Data != "x" {
		t.Fatalf("空块之后应读到下一块：%+v", f)
	}
}

func TestParseFrame_与应答器帧往返(t *testing.T) {
	e := Event{ID: 42, Type: "run.step", Data: "line1\nline2"}
	f, err := ParseFrame(strings.NewReader(string(e.frame())))
	if err != nil {
		t.Fatalf("往返解析报错：%v", err)
	}
	if f.ID != e.ID || f.Type != e.Type || f.Data != e.Data || !f.HasID || !f.HasData {
		t.Fatalf("往返结果不符：got %+v want %+v", f, e)
	}
}

func TestClientCursor_Advance(t *testing.T) {
	cases := []struct {
		name     string
		after    uint64
		frame    Frame
		want     bool
		wantLast uint64
	}{
		{
			name:     "新事件：消费并推进游标",
			after:    3,
			frame:    Frame{ID: 4, HasID: true},
			want:     true,
			wantLast: 4,
		},
		{
			name:     "id 等于游标：跳过（重连补发的同一条）",
			after:    4,
			frame:    Frame{ID: 4, HasID: true},
			want:     false,
			wantLast: 4,
		},
		{
			name:     "id 小于游标：跳过（乱序补发）",
			after:    9,
			frame:    Frame{ID: 4, HasID: true},
			want:     false,
			wantLast: 9,
		},
		{
			name:     "显式 id 0：按非法游标跳过",
			after:    5,
			frame:    Frame{ID: 0, HasID: true},
			want:     false,
			wantLast: 5,
		},
		{
			name:     "无 id 帧：无法按游标去重，消费但不动游标",
			after:    5,
			frame:    Frame{HasData: true, Data: "x"},
			want:     true,
			wantLast: 5,
		},
		{
			name:     "零值游标 + id 1：新事件",
			after:    0,
			frame:    Frame{ID: 1, HasID: true},
			want:     true,
			wantLast: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClientCursor(tc.after)
			got := c.Advance(tc.frame)
			if got != tc.want {
				t.Fatalf("Advance 结果不符：got %v want %v", got, tc.want)
			}
			if c.Last() != tc.wantLast {
				t.Fatalf("游标推进不符：got %d want %d", c.Last(), tc.wantLast)
			}
		})
	}
}

func TestClientCursor_去重集有界(t *testing.T) {
	// 「见过的 ID 塞 map」是消费侧去重的常见写法（无界内存）；本类型用
	// 一次整数比较替代——消费 10 万条事件后游标状态仍只有一个 uint64。
	c := NewClientCursor(0)
	for i := uint64(1); i <= 100000; i++ {
		f := Frame{ID: i, HasID: true, HasData: true}
		if !c.Advance(f) {
			t.Fatalf("第 %d 条应被消费", i)
		}
		if c.Advance(f) {
			t.Fatalf("第 %d 条重复消费应被跳过", i)
		}
	}
	if c.Last() != 100000 {
		t.Fatalf("最终游标不符：got %d want 100000", c.Last())
	}
}

func TestAheadOf(t *testing.T) {
	cases := []struct {
		cursor uint64
		id     uint64
		want   bool
	}{
		{cursor: 0, id: 1, want: true},
		{cursor: 5, id: 6, want: true},
		{cursor: 5, id: 5, want: false},
		{cursor: 5, id: 4, want: false},
		{cursor: 5, id: 0, want: false},
		{cursor: 0, id: 0, want: false},
	}
	for _, tc := range cases {
		if got := AheadOf(tc.cursor, tc.id); got != tc.want {
			t.Fatalf("AheadOf(%d, %d) = %v，期望 %v", tc.cursor, tc.id, got, tc.want)
		}
	}
}

// ===== #777 客户端面四项 =====

// godoc 示例模式消费「注释 + 数据同帧」的合法帧：注释只透传观测、
// **不 continue 丢帧** ⇒ handled≥1（#777 P2-1：旧示例按 Comment continue，
// 会把同帧的事件一起静默丢掉——raw ": ping\nid: 3\ndata: payload\n\n"
// 在旧示例下 handled=0）。
func TestFrameReader_Godoc示例不丢注释同帧事件(t *testing.T) {
	raw := ": ping\nid: 3\ndata: payload\n\n"
	fr := NewFrameReader(strings.NewReader(raw))
	cursor := NewClientCursor(0)

	var observed []string
	handled := 0
	for {
		// ↓ 与 FrameReader godoc 用法骨架逐行同构（本测试钉住示例本身）
		f, err := fr.ReadFrame()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrame 报错：%v", err)
		}
		if f.Comment != "" {
			observed = append(observed, f.Comment) // 心跳注释帧：透传观测，不跳过同帧的 data
		}
		if !f.HasData {
			continue // 无 data 帧：按规范不派发事件
		}
		if !cursor.Advance(f) {
			continue // 已在游标之内 ⇒ 跳过
		}
		handled++
	}
	if handled < 1 {
		t.Fatalf("按 godoc 示例模式丢了事件：handled=%d（注释+数据同帧不丢）", handled)
	}
	if len(observed) != 1 || observed[0] != "ping" {
		t.Fatalf("注释未透传观测：%v", observed)
	}
	if cursor.Last() != 3 {
		t.Fatalf("游标未推进到 3：%d", cursor.Last())
	}
}

// godoc 示例模式的另一半：id-only / event-only 块**按规范不派发事件**
// （旧示例缺 HasData 检查，id-only 会被当事件 handle 出去）。
func TestFrameReader_Godoc示例不派发无data帧(t *testing.T) {
	raw := "id: 4\nevent: tick\n\n"
	fr := NewFrameReader(strings.NewReader(raw))
	cursor := NewClientCursor(0)

	handled := 0
	for {
		f, err := fr.ReadFrame()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrame 报错：%v", err)
		}
		if !f.HasData {
			continue
		}
		if !cursor.Advance(f) {
			continue
		}
		handled++
	}
	if handled != 0 {
		t.Fatalf("id-only/event-only 块不应派发事件：handled=%d", handled)
	}
}

// UUID（非数字）id 的事实断言（#777 P2-2）：本库口径整字段忽略 ⇒
// HasID=false；消费侧游标不动、去重退化为全收。**行为不改**，本测试
// 只把现状钉住（文档已如实声明该口径不是 WHATWG 规范要求）。
func TestParseFrame_UUIDid_游标不动(t *testing.T) {
	const uuid = "550e8400-e29b-41d4-a716-446655440000"
	f, err := ParseFrame(strings.NewReader("id: " + uuid + "\ndata: x\n\n"))
	if err != nil {
		t.Fatalf("ParseFrame 报错：%v", err)
	}
	if f.HasID || f.ID != 0 {
		t.Fatalf("UUID id 应按本库口径整字段忽略：HasID=%v ID=%d", f.HasID, f.ID)
	}
	if f.Data != "x" || !f.HasData {
		t.Fatalf("同帧 data 不受影响：%+v", f)
	}

	c := NewClientCursor(7)
	if !c.Advance(f) {
		t.Fatal("HasID=false 的帧无法按游标去重，应全收（方向安全：宁可重复消费）")
	}
	if c.Last() != 7 {
		t.Fatalf("非数字 id 不得推进游标：got %d want 7", c.Last())
	}
}

// readLine 行长上限（#777 O-5）：超过 1 MiB 报 ErrLineTooLong（文案含
// "line too long"），缓冲路径与逐字节路径同判；正好到上限的行不报错。
func TestReadLine_超限报错(t *testing.T) {
	const prefix = "data: "
	over := prefix + strings.Repeat("a", DefaultMaxLineBytes-len(prefix)+1) // 行长 = 上限 + 1
	exact := prefix + strings.Repeat("a", DefaultMaxLineBytes-len(prefix))  // 行长 = 上限

	// 缓冲读路径（FrameReader）。
	fr := NewFrameReader(strings.NewReader(over + "\n\n"))
	_, err := fr.ReadFrame()
	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("缓冲读超限应报 ErrLineTooLong，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "line too long") {
		t.Fatalf("错误文案缺 line too long 语义：%q", err.Error())
	}

	// 逐字节路径（ParseFrame）同判。
	_, err = ParseFrame(strings.NewReader(over + "\n\n"))
	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("逐字节读超限应报 ErrLineTooLong，实际 %v", err)
	}

	// 边界：行长正好等于上限不报错（上限是 DefaultMaxLineBytes 字节，不是 DefaultMaxLineBytes-1）。
	f, err := ParseFrame(strings.NewReader(exact + "\n\n"))
	if err != nil {
		t.Fatalf("行长正好到上限不应报错：%v", err)
	}
	if !f.HasData || len(f.Data) != DefaultMaxLineBytes-len(prefix) {
		t.Fatalf("边界行解析不符：HasData=%v len=%d", f.HasData, len(f.Data))
	}
}

// WithMaxLineBytes 覆盖单行上限（#833）：缺省 1 MiB 上调后大 payload 单行
// 不再 ErrLineTooLong，超过自定义上限仍报错；非正数构造期 panic fail-fast。
func TestFrameReader_WithMaxLineBytes(t *testing.T) {
	const prefix = "data: "
	line := prefix + strings.Repeat("a", 10) // 行长 16

	// 上限 8：16 字节行超限。
	fr := NewFrameReaderWithOptions(strings.NewReader(line+"\n\n"), WithMaxLineBytes(8))
	if _, err := fr.ReadFrame(); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("超过自定义上限应报 ErrLineTooLong，实际 %v", err)
	}

	// 上限 16：正好到上限不报错，内容完整。
	fr = NewFrameReaderWithOptions(strings.NewReader(line+"\n\n"), WithMaxLineBytes(16))
	f, err := fr.ReadFrame()
	if err != nil {
		t.Fatalf("自定义上限内不应报错：%v", err)
	}
	if !f.HasData || f.Data != strings.Repeat("a", 10) {
		t.Fatalf("解析结果不符：%+v", f)
	}

	// 上调到超过 1 MiB：缺省会判红的行在自定义上限下通过。
	big := prefix + strings.Repeat("b", DefaultMaxLineBytes+1)
	fr = NewFrameReaderWithOptions(strings.NewReader(big+"\n\n"), WithMaxLineBytes(DefaultMaxLineBytes+64))
	if f, err = fr.ReadFrame(); err != nil {
		t.Fatalf("上调上限后大 payload 不应报错：%v", err)
	}
	if len(f.Data) != DefaultMaxLineBytes+1 {
		t.Fatalf("大 payload 长度不符：%d", len(f.Data))
	}

	// 缺省构造仍是 1 MiB（不因新增选项放宽）。
	if _, err = NewFrameReader(strings.NewReader(big + "\n\n")).ReadFrame(); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("缺省上限应仍为 1 MiB，实际 %v", err)
	}

	// 非法值 fail-fast；nil 选项跳过。
	assertPanic(t, "WithMaxLineBytes(0)", func() {
		_ = NewFrameReaderWithOptions(strings.NewReader(""), WithMaxLineBytes(0))
	})
	_ = NewFrameReaderWithOptions(strings.NewReader(""), nil)
}

func TestParseFrame_构造期failFast(t *testing.T) {
	assertPanic(t, "ParseFrame(nil)", func() { _, _ = ParseFrame(nil) })
	assertPanic(t, "NewFrameReader(nil)", func() { _ = NewFrameReader(nil) })
}

func assertPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s 期望 panic（构造期 fail-fast）", name)
		}
	}()
	fn()
}
