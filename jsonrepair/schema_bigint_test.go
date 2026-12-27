package jsonrepair

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestParseLenient_SchemaNormalizePreservesBigInt 钉住 #918：裸解析失败落到
// schema 归一兜底（Normalize）的路径上，>2^53 的整数（雪花 ID/订单号常态量级）
// 不得经 float64 往返被静默改值——#301 只修了合法输入的优先级，兜底路径仍把
// 全部数字经 map[string]any→float64 重序列化。现 Normalize 走
// json.Decoder.UseNumber：数字以 json.Number 原文透传，被 coerce 的键按原文
// 成文本，schema 未声明的其它数字键原样回填目标结构体。
func TestParseLenient_SchemaNormalizePreservesBigInt(t *testing.T) {
	type nested struct {
		ID int64 `json:"id"`
	}
	type target struct {
		ID     int64    `json:"id"`
		BigID  uint64   `json:"big_id"`
		Flag   string   `json:"flag"`
		Tags   []string `json:"tags"`
		Nested nested   `json:"nested"`
	}
	schema := &Schema{
		StringKeys: map[string]bool{"flag": true},
		ListKeys:   map[string]bool{"tags": true},
	}
	tests := []struct {
		name      string
		in        string
		wantID    int64
		wantBigID uint64
		wantFlag  string
		wantTags  []string
		wantNest  int64
	}{
		{
			name:   "对照：合法输入走裸解析，精确",
			in:     `{"id": 9007199254740993, "flag": "yes"}`,
			wantID: 9007199254740993, wantFlag: "yes",
		},
		{
			name:   "缺陷复现：bool 旗标触发归一兜底，大整数不得改值",
			in:     `{"id": 9007199254740993, "flag": true}`,
			wantID: 9007199254740993, wantFlag: "true",
		},
		{
			name:   "数字旗标触发归一兜底",
			in:     `{"id": 9007199254740993, "flag": 1}`,
			wantID: 9007199254740993, wantFlag: "1",
		},
		{
			name:   "被 coerce 的数字键本身是大整数：按原文成文本保精度",
			in:     `{"id": 9007199254740993, "flag": 9007199254740993}`,
			wantID: 9007199254740993, wantFlag: "9007199254740993",
		},
		{
			name:   "uint64 上限与未声明的大整数键同样保精度",
			in:     `{"id": 9007199254740993, "big_id": 18446744073709551615, "flag": false}`,
			wantID: 9007199254740993, wantBigID: 18446744073709551615, wantFlag: "false",
		},
		{
			name:   "ListKeys 归一与大整数并存",
			in:     `{"id": 9007199254740993, "flag": true, "tags": 9007199254740993}`,
			wantID: 9007199254740993, wantFlag: "true", wantTags: []string{"9007199254740993"},
		},
		{
			name:   "嵌套对象里的大整数同样不改值",
			in:     `{"id": 9007199254740993, "flag": true, "nested": {"id": 9007199254740993}}`,
			wantID: 9007199254740993, wantFlag: "true", wantNest: 9007199254740993,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got target
			if err := ParseLenient(tt.in, &got, schema); err != nil {
				t.Fatalf("ParseLenient(%s): %v", tt.in, err)
			}
			if got.ID != tt.wantID {
				t.Errorf("ID = %d, want %d（大整数被归一兜底改值）", got.ID, tt.wantID)
			}
			if got.BigID != tt.wantBigID {
				t.Errorf("BigID = %d, want %d", got.BigID, tt.wantBigID)
			}
			if got.Flag != tt.wantFlag {
				t.Errorf("Flag = %q, want %q", got.Flag, tt.wantFlag)
			}
			if len(got.Tags) != len(tt.wantTags) || (len(tt.wantTags) > 0 && !reflect.DeepEqual(got.Tags, tt.wantTags)) {
				t.Errorf("Tags = %v, want %v", got.Tags, tt.wantTags)
			}
			if got.Nested.ID != tt.wantNest {
				t.Errorf("Nested.ID = %d, want %d", got.Nested.ID, tt.wantNest)
			}
		})
	}
}

// TestNormalize_UsesNumberAndRejectsTrailing 钉住 #918 的两面：Normalize 输出
// 数字原文透传（不丢精度），且顶层值后的尾随垃圾仍按非法 JSON 报错（Decoder
// 默认只读首个值——必须显式拒绝，否则非法输入被静默判成功）。
func TestNormalize_UsesNumberAndRejectsTrailing(t *testing.T) {
	schema := &Schema{StringKeys: map[string]bool{"flag": true}}
	out, err := Normalize(json.RawMessage(`{"id": 9007199254740993, "flag": 1}`), schema)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	const want = `{"flag":"1","id":9007199254740993}`
	if out != want {
		t.Fatalf("Normalize = %s, want %s", out, want)
	}
	// 尾随垃圾：非法 JSON，不得静默归一成功。
	if _, err := Normalize(json.RawMessage(`{"a": 1} trailing`), nil); err == nil {
		t.Fatal("Normalize 应拒绝顶层值之后的尾随垃圾")
	}
	if _, err := Normalize(json.RawMessage(`{"a": 1}{"b": 2}`), nil); err == nil {
		t.Fatal("Normalize 应拒绝顶层值之后的第二个 JSON 值")
	}
	// 非对象顶层值：与既有 json.Unmarshal 口径一致报错。
	if _, err := Normalize(json.RawMessage(`[1,2]`), nil); err == nil {
		t.Fatal("Normalize 应拒绝非对象顶层值")
	}
}

// OnMap 收到的数字是 json.Number（#918），CoerceString 已识别并原样取文本。
func TestNormalize_OnMapSeesJSONNumber(t *testing.T) {
	var seen string
	_, err := Normalize(json.RawMessage(`{"id": 9007199254740993}`), &Schema{
		OnMap: func(m map[string]any) {
			if _, ok := m["id"].(json.Number); !ok {
				t.Errorf("OnMap id 类型 = %T, want json.Number", m["id"])
			}
			seen, _ = CoerceString(m["id"])
		},
	})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if seen != "9007199254740993" {
		t.Fatalf("CoerceString(id) = %q, want 9007199254740993", seen)
	}
}
