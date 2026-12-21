package procfs

import "testing"

func TestParsePressureCPUNWithoutFull(t *testing.T) {
	// cpu 只有 some 行：Full 必须为 nil（缺失不伪装零值）。
	raw := "some avg10=0.00 avg300=1.25 total=123456\n"
	p, err := ParsePressure(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Full != nil {
		t.Fatalf("cpu pressure must have nil Full, got %+v", p.Full)
	}
	if p.Some.Avg10 != 0 || p.Some.Avg300 != 1.25 || p.Some.AvgTotal != 123456 {
		t.Fatalf("some mismatch: %+v", p.Some)
	}
}

func TestParsePressureWithFull(t *testing.T) {
	raw := "some avg10=10.50 avg300=2.25 total=777\nfull avg10=3.00 avg300=0.50 total=42\n"
	p, err := ParsePressure(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Full == nil {
		t.Fatalf("want Full line parsed")
	}
	if p.Full.Avg10 != 3 || p.Full.Avg300 != 0.5 || p.Full.AvgTotal != 42 {
		t.Fatalf("full mismatch: %+v", *p.Full)
	}
}

func TestParsePressureRejectsAvgTotalAlias(t *testing.T) {
	// 历史别名 total 已删除：真实内核字段是 total，旧键名按未知字段拒绝。
	raw := "some avg10=0.00 avg300=1.25 avg_total=123456\n"
	if _, err := ParsePressure(raw); err == nil {
		t.Fatal("total 旧别名应被拒绝（只认 total）")
	}
}

func TestParsePressureErrors(t *testing.T) {
	cases := []string{
		"",                                   // 空内容（无 some）
		"full avg10=1 avg300=2 total=3\n",    // 缺 some
		"some avg10=1 avg300=2\n",            // 缺 total
		"some avg10=abc avg300=2 total=3\n",  // 脏值
		"some avg10=-1 avg300=2 total=3\n",   // 负值
		"some avg10=NaN avg300=2 total=3\n",  // NaN
		"some avg10=+Inf avg300=2 total=3\n", // Inf
		"some avg10=1 avg300=2 total=3\nfull avg10=1 avg300=2 total=3\nfull avg10=1 avg300=2 total=3\n", // 重复 full
		"other avg10=1 avg300=2 total=3\n",    // 未知 label
		"some avg10=1 avg300=2 avg_total=3\n", // 旧别名 avg_total 不再接受
	}
	for _, raw := range cases {
		if _, err := ParsePressure(raw); err == nil {
			t.Fatalf("want error for %q", raw)
		}
	}
}
