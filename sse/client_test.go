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
