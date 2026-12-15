package procfs

import "testing"

func TestParseProcStatusFields(t *testing.T) {
	raw := "Name:\tworker\nState:\tS (sleeping)\nPid:\t42\nFDSize:\t256\nThreads:\t12\nGroups:\t0 1\n"
	st, err := ParseProcStatus(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !st.ThreadsOK || st.Threads != 12 {
		t.Fatalf("Threads mismatch: %+v", st)
	}
	if !st.FDSizeOK || st.FDSize != 256 {
		t.Fatalf("FDSize mismatch: %+v", st)
	}
	if v, ok := st.Lookup("Name"); !ok || v != "worker" {
		t.Fatalf("Lookup(Name) = %q, %v", v, ok)
	}
	if v, ok := st.Lookup("State"); !ok || v != "S (sleeping)" {
		t.Fatalf("Lookup(State) = %q, %v", v, ok)
	}
	if _, ok := st.Lookup("NoSuchKey"); ok {
		t.Fatalf("Lookup(NoSuchKey) must be false")
	}
}

func TestParseProcStatusMissingFieldsNotZeroDisguise(t *testing.T) {
	st, err := ParseProcStatus("Name:\tonly-name\n")
	if err != nil {
		t.Fatalf("missing known fields must not error: %v", err)
	}
	if st.ThreadsOK || st.FDSizeOK {
		t.Fatalf("missing fields must report OK=false, got %+v", st)
	}
}

func TestParseProcStatusDirtyAndMalformed(t *testing.T) {
	cases := []string{
		"Threads:\tnot-a-number\n",   // 脏值
		"Threads:\t0\n",              // 非正
		"FDSize:\t-8\n",              // 负值
		"malformed-line-no-colon\n",  // 缺冒号
		":\tvalue\n",                 // 空键
		"Threads:\t1\nThreads:\t2\n", // 重复键
	}
	for _, raw := range cases {
		if _, err := ParseProcStatus(raw); err == nil {
			t.Fatalf("want error for %q", raw)
		}
	}
}
