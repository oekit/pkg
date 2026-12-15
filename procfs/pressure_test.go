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
	raw := "some avg10=10.50 avg300=2.25 avg_total=777\nfull avg10=3.00 avg300=0.50 avg_total=42\n"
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

func TestParsePressureAvgTotalAlias(t *testing.T) {
	// issue 文案写作 avg_total；兼容两种键名（真实内核对齐 total）。
	raw := "some avg10=0.00 avg300=1.25 avg_total=123456\n"
	p, err := ParsePressure(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Some.AvgTotal != 123456 {
		t.Fatalf("avg_total mismatch: %+v", p.Some)
	}
}

func TestParsePressureErrors(t *testing.T) {
	cases := []string{
		"",                                       // 空内容（无 some）
		"full avg10=1 avg300=2 avg_total=3\n",    // 缺 some
		"some avg10=1 avg300=2\n",                // 缺 avg_total
		"some avg10=abc avg300=2 avg_total=3\n",  // 脏值
		"some avg10=-1 avg300=2 avg_total=3\n",   // 负值
		"some avg10=NaN avg300=2 avg_total=3\n",  // NaN
		"some avg10=+Inf avg300=2 avg_total=3\n", // Inf
		"some avg10=1 avg300=2 avg_total=3\nfull avg10=1 avg300=2 avg_total=3\nfull avg10=1 avg300=2 avg_total=3\n", // 重复 full
		"other avg10=1 avg300=2 avg_total=3\n", // 未知 label
	}
	for _, raw := range cases {
		if _, err := ParsePressure(raw); err == nil {
			t.Fatalf("want error for %q", raw)
		}
	}
}
