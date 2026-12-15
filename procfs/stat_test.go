package procfs

import "testing"

func TestParseProcStatCommWithSpaceAndParen(t *testing.T) {
	// comm 含空格与括号：必须按最后一个 ')' 切分。
	// 字段 1..24：pid (comm) state ppid pgrp session tty_nr tpgid flags minflt cminflt
	// majflt cmajflt utime stime cutime cstime priority nice num_threads itrealvalue
	// starttime vsize rss
	raw := "1234 (my (weird) proc) S 10 20 30 0 -1 4194304 1 2 3 4 100 200 5 6 20 0 7 8 9000 4096 55 0 0\n"
	st, err := ParseProcStat(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if st.PID != 1234 || st.Comm != "my (weird) proc" || st.State != "S" {
		t.Fatalf("identity mismatch: %+v", st)
	}
	if st.PPID != 10 || st.PGRP != 20 || st.Session != 30 {
		t.Fatalf("ids mismatch: %+v", st)
	}
	if st.UTime != 100 || st.STime != 200 {
		t.Fatalf("times mismatch: %+v", st)
	}
	if st.NumThreads != 7 || st.StartTime != 9000 || st.VSize != 4096 || st.RSS != 55 {
		t.Fatalf("stat tail mismatch: %+v", st)
	}
}

func TestParseProcStatErrors(t *testing.T) {
	validTail := " S 10 20 30 0 -1 4194304 1 2 3 4 100 200 5 6 20 0 7 8 9000 4096 55 0 0"
	cases := []string{
		"",                           // 空
		"1234 no-parens" + validTail, // 缺括号
		"0 (zero) " + validTail,      // 非法 pid
		"abc (badpid) " + validTail,  // pid 非数字
		"1234 (short) S 10 20",       // 字段不足
		"1234 (bad_state) XX 10 20 30 0 -1 4194304 1 2 3 4 100 200 5 6 20 0 7 8 9000 4096 55", // state 非单字符
		"1234 (dirty) S 10 20 30 0 -1 4194304 1 2 3 4 1x0 200 5 6 20 0 7 8 9000 4096 55",      // utime 脏值
	}
	for _, raw := range cases {
		if _, err := ParseProcStat(raw); err == nil {
			t.Fatalf("want error for %q", raw)
		}
	}
}
