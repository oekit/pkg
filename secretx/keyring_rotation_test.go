package secretx

// 钥环**重封判定**与**错误文本**的回归测试（#691 审查发现 3/4 的钉子）：
//
//	3. NeedsRotation 按不带 AAD 解封 ⇒ 带 AAD 封的密文恒判「不需重封」
//	   ——存量密文永远不进重封队列（静默漏报）。⇒ 补 NeedsRotationWithAAD。
//	4. 未知版本前缀的错误文本用 %s 原样插入攻击者可控内容 ⇒ 日志可被
//	   伪造多行。⇒ 改 %q。

import (
	"strings"
	"testing"
)

// TestKeyRingNeedsRotationWithAAD 带 AAD 的密文：NeedsRotationWithAAD 必须
// 按 AAD 判定「是否待重封」（历史钥封的 ⇒ true，primary 封的 ⇒ false）。
//
// 钉子的是**漏报**：同一密文，NeedsRotation（不带 AAD）恒 false，
// NeedsRotationWithAAD（带正确 AAD）必须给出真实答案。
func TestKeyRingNeedsRotationWithAAD(t *testing.T) {
	oldKey := make([]byte, 32)
	newKey := make([]byte, 32)
	for i := range oldKey {
		oldKey[i] = byte(i + 1)
		newKey[i] = byte(0x40 + i)
	}
	aad := []byte("row-id:42;purpose:webhook")

	oldRing, err := NewKeyRing(oldKey)
	if err != nil {
		t.Fatalf("构造旧钥环: %v", err)
	}
	newRing, err := NewKeyRing(newKey, oldKey)
	if err != nil {
		t.Fatalf("构造新钥环: %v", err)
	}

	oldCT, err := oldRing.SealWithAAD([]byte("payload"), aad)
	if err != nil {
		t.Fatalf("旧钥环封装: %v", err)
	}
	newCT, err := newRing.SealWithAAD([]byte("payload"), aad)
	if err != nil {
		t.Fatalf("新钥环封装: %v", err)
	}

	// 旧钥封的密文 ⇒ 待重封。
	if !newRing.NeedsRotationWithAAD(oldCT, aad) {
		t.Fatal("旧钥封的 AAD 密文应判为待重封（NeedsRotationWithAAD）")
	}
	// primary 封的密文 ⇒ 不待重封。
	if newRing.NeedsRotationWithAAD(newCT, aad) {
		t.Fatal("primary 封的 AAD 密文不应判为待重封")
	}
	// AAD 不符 ⇒ 解不开 ⇒ 不判为待重封（「解不开」不是「不需重封」，
	// 但 NeedsRotation 只回 bool，无法区分这两种「false」——AAD 不符时
	// 解封方另有 OpenWithAAD 的错误可依）。
	if newRing.NeedsRotationWithAAD(oldCT, []byte("wrong-aad")) {
		t.Fatal("AAD 不符的密文不应判为待重封")
	}
	// 不带 AAD 的 NeedsRotation 对带 AAD 的密文恒 false —— 这是**已知
	// 口径**（判不了 ≠ 不需重封），此处钉住它以防口径被无声改掉。
	if newRing.NeedsRotation(oldCT) {
		t.Fatal("NeedsRotation（不带 AAD）对带 AAD 的密文恒为 false（已知口径）")
	}
}

// TestKeyRingUnknownVersionErrorTextIsQuoted 未知版本前缀的错误文本必须
// 转义攻击者可控内容（%q）——裸 %s 会让攻击者把换行塞进错误串，日志/告警
// 被伪造成多行。
func TestKeyRingUnknownVersionErrorTextIsQuoted(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	ring, err := NewKeyRing(key)
	if err != nil {
		t.Fatalf("构造钥环: %v", err)
	}

	// 版本前缀里塞换行 + 注入文本（版本前缀是 ':' 之前的部分）。
	malicious := "v1\nINJECTED:payload"
	_, err = ring.Open(malicious)
	if err == nil {
		t.Fatal("未知版本前缀必须报错")
	}
	msg := err.Error()
	if strings.Contains(msg, "\n") {
		t.Fatalf("错误文本含裸换行（可伪造多行日志）: %q", msg)
	}
	if !strings.Contains(msg, `\n`) {
		t.Fatalf("错误文本未转义版本前缀: %q", msg)
	}
}
