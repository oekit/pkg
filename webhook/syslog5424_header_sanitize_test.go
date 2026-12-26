package webhook

import (
	"strings"
	"testing"
	"time"
)

// TestFormatRFC5424HeaderFieldsSanitized（#868）：HOSTNAME/APP-NAME/PROCID/
// MSGID 含空格或控制字符时逐字节替换为 '_'，帧按 SP 切分恒为合法 9 段，
// 时间戳后的字段不错位。
func TestFormatRFC5424HeaderFieldsSanitized(t *testing.T) {
	ts := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	frame := FormatRFC5424(RFC5424Message{
		Facility:  FacilityAuthPriv,
		Severity:  SeverityInformational,
		Timestamp: ts,
		Hostname:  "my host",
		AppName:   "audit svc",
		ProcID:    "p\t1",
		MsgID:     "evt\n1",
		Message:   "{\"id\":\"1\"}",
	})
	if strings.ContainsAny(frame, "\t\n") {
		t.Fatalf("帧内不得含控制字符: %q", frame)
	}
	fields := strings.Split(frame, " ")
	if len(fields) != 8 {
		t.Fatalf("帧按 SP 切分 = %d 段（合法 8 段：PRI+VERSION / TS / HOST / APP / PROCID / MSGID / SD / MSG）: %q", len(fields), frame)
	}
	if fields[2] != "my_host" || fields[3] != "audit_svc" || fields[4] != "p_1" || fields[5] != "evt_1" {
		t.Fatalf("头部字段未按 PRINTUSASCII 净化: host=%q app=%q proc=%q msgid=%q", fields[2], fields[3], fields[4], fields[5])
	}
	if fields[7] != "{\"id\":\"1\"}" {
		t.Fatalf("MSG 被破坏: %q", fields[7])
	}
	// 非 ASCII 字节同样净化（逐字节有损替换为 '_'）。
	frame2 := FormatRFC5424(RFC5424Message{Hostname: "主机", AppName: "svc"})
	if got := strings.Split(frame2, " ")[2]; got != "______" {
		t.Fatalf("非 ASCII Hostname 净化 = %q, want ______", got)
	}
	// 空字段仍归 NILVALUE。
	frame3 := FormatRFC5424(RFC5424Message{Facility: FacilityUser, Severity: SeverityInformational})
	fields3 := strings.Split(frame3, " ")
	for _, i := range []int{2, 3, 4, 5, 6} {
		if fields3[i] != "-" {
			t.Fatalf("空字段/NILVALUE 位置 %d = %q, want -", i, fields3[i])
		}
	}
}
