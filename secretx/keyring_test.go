package secretx

// KeyRing 主密钥轮换钥环（#691）的测试：两把钥交叉密文、三把钥、坏钥、
// AAD 绑定、跨形态组合、历史钥上限、构造期 fail-fast、并发 Seal/Open。
//
// 错误语义钉住点：
//   - 形态不匹配（钥环内没有该形态的钥）⇒ ErrUnsupportedVersion；
//   - 形态匹配但钥错/密文坏 ⇒ ErrBadCiphertext，且**两种情形的错误文本
//     完全一致**（不区分「钥不匹配」与「密文损坏」，更不暴露命中的钥）。

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

// TestKeyRingCrossDecrypt 两把钥交叉密文：primary 封的密文 old 能解、
// old 封的密文 primary 能解（历史钥列表不是摆设）。
func TestKeyRingCrossDecrypt(t *testing.T) {
	kOld := mustKey(t, 32)
	kNew := mustKey(t, 32)

	oldBox, err := NewBox(kOld)
	if err != nil {
		t.Fatal(err)
	}
	newBox, err := NewBox(kNew)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := NewKeyRing(kNew, kOld)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		ct   string
		want string
	}{
		{"old 钥封的密文", mustSeal(t, oldBox, "old-plain"), "old-plain"},
		{"primary 钥封的密文", mustSeal(t, newBox, "new-plain"), "new-plain"},
		{"钥环自身封的密文", mustSealRing(t, ring, "ring-plain"), "ring-plain"},
	}
	for _, c := range cases {
		got, err := ring.Open(c.ct)
		if err != nil {
			t.Fatalf("%s：解封失败 %v", c.name, err)
		}
		if string(got) != c.want {
			t.Fatalf("%s：明文 got %q want %q", c.name, got, c.want)
		}
	}
}

// TestKeyRingNeedsRotation NeedsRotation 只回布尔：primary 能解 ⇒ false；
// primary 解不开但历史钥能解 ⇒ true；都解不开 ⇒ false。
func TestKeyRingNeedsRotation(t *testing.T) {
	kOld := mustKey(t, 32)
	kNew := mustKey(t, 32)
	kOther := mustKey(t, 32)

	oldBox, _ := NewBox(kOld)
	newBox, _ := NewBox(kNew)
	otherBox, _ := NewBox(kOther)
	ring, err := NewKeyRing(kNew, kOld)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		ct   string
		want bool
	}{
		{"primary 钥封的密文", mustSeal(t, newBox, "x"), false},
		{"历史钥封的密文", mustSeal(t, oldBox, "x"), true},
		{"无关钥封的密文", mustSeal(t, otherBox, "x"), false},
		{"损坏密文", "v1:!!!not-base64!!!", false},
	}
	for _, c := range cases {
		if got := ring.NeedsRotation(c.ct); got != c.want {
			t.Fatalf("%s：NeedsRotation got %v want %v", c.name, got, c.want)
		}
	}
}

// TestKeyRingThreeKeys 三把钥：primary 之外的把历史钥按序兜住——两把历史钥
// 都能解开各自的存量密文。
func TestKeyRingThreeKeys(t *testing.T) {
	k1, k2, k3 := mustKey(t, 16), mustKey(t, 24), mustKey(t, 32)
	b1, _ := NewBox(k1)
	b2, _ := NewBox(k2)
	b3, _ := NewBox(k3)
	ring, err := NewKeyRing(k3, k1, k2)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		ct   string
		want string
	}{
		{"第 1 把历史钥", mustSeal(t, b1, "one"), "one"},
		{"第 2 把历史钥", mustSeal(t, b2, "two"), "two"},
		{"primary", mustSeal(t, b3, "three"), "three"},
	} {
		got, err := ring.Open(c.ct)
		if err != nil {
			t.Fatalf("%s：解封失败 %v", c.name, err)
		}
		if string(got) != c.want {
			t.Fatalf("%s：明文 got %q want %q", c.name, got, c.want)
		}
	}
}

// TestKeyRingBadKeyUnified 坏钥的统一表述：钥不匹配与密文损坏的返回错误
// **文本完全一致**（不区分两者，也不暴露命中了哪把钥）。
func TestKeyRingBadKeyUnified(t *testing.T) {
	kGood, kBad := mustKey(t, 32), mustKey(t, 32)
	goodBox, _ := NewBox(kGood)
	badBox, _ := NewBox(kBad)
	ring, err := NewKeyRing(kGood)
	if err != nil {
		t.Fatal(err)
	}

	wrongKeyErr := openErr(t, ring, mustSeal(t, badBox, "secret"))
	tamperedErr := openErr(t, ring, tamper(t, mustSeal(t, goodBox, "secret")))
	garbageErr := openErr(t, ring, "v1:!!!not-base64!!!")

	for name, err := range map[string]error{
		"错钥解封":       wrongKeyErr,
		"密文被篡改":      tamperedErr,
		"负载非 base64": garbageErr,
	} {
		if !errors.Is(err, ErrBadCiphertext) {
			t.Fatalf("%s：应 ErrBadCiphertext，got %v", name, err)
		}
	}
	if wrongKeyErr.Error() != tamperedErr.Error() || wrongKeyErr.Error() != garbageErr.Error() {
		t.Fatalf("错钥与密文损坏的错误文本应完全一致（不泄露细节）：\n%v\n%v\n%v",
			wrongKeyErr, tamperedErr, garbageErr)
	}
	// 错误文本里不得出现钥材料
	if strings.Contains(wrongKeyErr.Error(), string(kBad)) {
		t.Fatal("错误文本泄露了钥材料")
	}
}

// TestKeyRingAADBinding AAD 绑定：AAD 必须逐字节一致，不一致 ⇒ ErrBadCiphertext
// （不得退化成「能解出来」）；AAD 不一致时历史钥也不许兜住。
func TestKeyRingAADBinding(t *testing.T) {
	kOld, kNew := mustKey(t, 32), mustKey(t, 32)
	oldBox, _ := NewBox(kOld)
	ring, err := NewKeyRing(kNew, kOld)
	if err != nil {
		t.Fatal(err)
	}
	aad := []byte("credential:row-42")

	sealed, err := ring.SealWithAAD([]byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ring.OpenWithAAD(sealed, aad)
	if err != nil || string(got) != "secret" {
		t.Fatalf("同 AAD 解封应成功：got %q err %v", got, err)
	}
	if _, err = ring.OpenWithAAD(sealed, []byte("credential:row-43")); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("AAD 不一致应 ErrBadCiphertext，got %v", err)
	}
	if _, err = ring.Open(sealed); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("缺 AAD 解封应 ErrBadCiphertext，got %v", err)
	}
	// 历史钥封的密文同样受 AAD 约束
	oldSealed, err := oldBox.SealWithAAD([]byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ring.OpenWithAAD(oldSealed, []byte("credential:other")); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("历史钥密文 AAD 不一致应 ErrBadCiphertext，got %v", err)
	}
	if got, err := ring.OpenWithAAD(oldSealed, aad); err != nil || string(got) != "secret" {
		t.Fatalf("历史钥密文同 AAD 应解出：got %q err %v", got, err)
	}
}

// TestKeyRingCrossForm 跨形态：形态版本位仍决定解封路径——钥环内没有对应
// 形态的钥 ⇒ ErrUnsupportedVersion（与单 Box 跨形态行为一致）；形态匹配
// 但钥错 ⇒ ErrBadCiphertext。
func TestKeyRingCrossForm(t *testing.T) {
	kRaw := mustKey(t, 32)
	rawBox, _ := NewBox(kRaw)
	passBox, err := NewPassphraseBox("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	v1CT := mustSeal(t, rawBox, "raw-plain")
	v2CT := mustSeal(t, passBox, "pass-plain")

	rawRing, err := NewKeyRing(kRaw)
	if err != nil {
		t.Fatal(err)
	}
	passRing, err := NewPassphraseKeyRing("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	// 跨形态轮换：primary 是 passphrase 形态，old 是原始主密钥形态
	mixedRing, err := NewKeyRingWithBoxes(passBox, rawBox)
	if err != nil {
		t.Fatal(err)
	}
	// 混合形态但 primary 是原始主密钥形态（旧 passphrase → 新原始主钥）
	mixedRing2, err := NewKeyRingWithBoxes(rawBox, passBox)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		ring *KeyRing
		ct   string
		want error // 期望命中的哨兵（nil = 解封成功）
		ok   bool
	}{
		{"passphrase 钥环开 v1 密文", passRing, v1CT, ErrUnsupportedVersion, false},
		{"原始钥环开 v2 密文", rawRing, v2CT, ErrUnsupportedVersion, false},
		{"混合钥环（primary=v2）开 v1 密文", mixedRing, v1CT, nil, true},
		{"混合钥环（primary=v2）开 v2 密文", mixedRing, v2CT, nil, true},
		{"混合钥环（primary=v1）开 v2 密文", mixedRing2, v2CT, nil, true},
		{"混合钥环（primary=v1）开 v1 密文", mixedRing2, v1CT, nil, true},
		{"passphrase 钥环开 v2 密文", passRing, v2CT, nil, true},
	}
	for _, c := range cases {
		got, err := c.ring.Open(c.ct)
		if c.want != nil {
			if !errors.Is(err, c.want) {
				t.Fatalf("%s：应命中 %v，got %v", c.name, c.want, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s：解封失败 %v", c.name, err)
		}
		if got == nil {
			t.Fatalf("%s：明文为空", c.name)
		}
	}
}

// TestKeyRingCrossFormWrongKeyStillBadCiphertext 形态匹配但钥错 ⇒
// ErrBadCiphertext（不是 ErrUnsupportedVersion）——两者的处置不同（前者要
// 重封/换钥，后者是数据坏了）。
func TestKeyRingCrossFormWrongKeyStillBadCiphertext(t *testing.T) {
	ring, err := NewKeyRing(mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	otherBox, _ := NewBox(mustKey(t, 32))
	if _, err := ring.Open(mustSeal(t, otherBox, "x")); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("形态匹配钥错应 ErrBadCiphertext，got %v", err)
	}
}

// TestKeyRingSealFormByPrimary 封装形态恒由 primary 决定：原始钥 primary ⇒
// "v1:"，passphrase primary ⇒ "v2:"。
func TestKeyRingSealFormByPrimary(t *testing.T) {
	rawRing, err := NewKeyRing(mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	passRing, err := NewPassphraseKeyRing("pass")
	if err != nil {
		t.Fatal(err)
	}
	rawCT, err := rawRing.Seal([]byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rawCT, VersionV1+versionSep) {
		t.Fatalf("原始钥 primary 应产出 %s 前缀，got %q", VersionV1, rawCT)
	}
	passCT, err := passRing.Seal([]byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(passCT, VersionV2+versionSep) {
		t.Fatalf("passphrase primary 应产出 %s 前缀，got %q", VersionV2, passCT)
	}
}

// TestKeyRingTooManyOldKeys 历史钥数量硬上限：超限构造期报错 ErrTooManyOldKeys
// （不静默截断）。
func TestKeyRingTooManyOldKeys(t *testing.T) {
	primary := mustKey(t, 32)
	old := make([][]byte, 0, MaxOldKeys+1)
	for range MaxOldKeys + 1 {
		old = append(old, mustKey(t, 32))
	}

	if _, err := NewKeyRing(primary, old...); !errors.Is(err, ErrTooManyOldKeys) {
		t.Fatalf("超限应 ErrTooManyOldKeys，got %v", err)
	}
	if _, err := NewKeyRing(primary, old[:MaxOldKeys]...); err != nil {
		t.Fatalf("正好 %d 把历史钥应合法：%v", MaxOldKeys, err)
	}

	oldPass := make([]string, 0, MaxOldKeys+1)
	for range MaxOldKeys + 1 {
		oldPass = append(oldPass, "pass")
	}
	if _, err := NewPassphraseKeyRing("pass", oldPass...); !errors.Is(err, ErrTooManyOldKeys) {
		t.Fatalf("passphrase 形态超限应 ErrTooManyOldKeys，got %v", err)
	}

	boxes := make([]*Box, 0, MaxOldKeys+2)
	for range MaxOldKeys + 2 {
		b, err := NewBox(mustKey(t, 32))
		if err != nil {
			t.Fatal(err)
		}
		boxes = append(boxes, b)
	}
	if _, err := NewKeyRingWithBoxes(boxes[0], boxes[1:]...); !errors.Is(err, ErrTooManyOldKeys) {
		t.Fatalf("Box 形态超限应 ErrTooManyOldKeys，got %v", err)
	}
}

// TestKeyRingConstructFailFast 构造期 fail-fast：缺钥 ErrNoKey、长度非法
// ErrBadKeySize、passphrase 缺失（同时命中 ErrNoKey 与 ErrNoPassphrase）。
func TestKeyRingConstructFailFast(t *testing.T) {
	validBox, err := NewBox(mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"原始钥缺 primary", errOf(NewKeyRing(nil)), ErrNoKey},
		{"原始钥空 primary", errOf(NewKeyRing([]byte{})), ErrNoKey},
		{"原始钥长度非法", errOf(NewKeyRing(mustKey(t, 20))), ErrBadKeySize},
		{"历史钥缺失", errOf(NewKeyRing(mustKey(t, 32), nil)), ErrNoKey},
		{"历史钥长度非法", errOf(NewKeyRing(mustKey(t, 32), mustKey(t, 7))), ErrBadKeySize},
		{"passphrase 缺失", errOf(NewPassphraseKeyRing("")), ErrNoKey},
		{"passphrase 缺失（passphrase 哨兵）", errOf(NewPassphraseKeyRing("")), ErrNoPassphrase},
		{"历史 passphrase 缺失", errOf(NewPassphraseKeyRing("p", "")), ErrNoKey},
		{"primary Box 缺失", errOf(NewKeyRingWithBoxes(nil)), ErrNoKey},
		{"历史 Box 缺失", errOf(NewKeyRingWithBoxes(validBox, nil)), ErrNoKey},
	}
	for _, c := range cases {
		if !errors.Is(c.err, c.want) {
			t.Fatalf("%s：应命中 %v，got %v", c.name, c.want, c.err)
		}
	}
	// 零值 Box 形态非法（既非原始钥也非 passphrase）
	if _, err := NewKeyRingWithBoxes(&Box{}); !errors.Is(err, ErrNoKey) {
		t.Fatalf("零值 Box 应 ErrNoKey，got %v", err)
	}
}

// TestKeyRingConcurrent 钥环只读共享，可并发 Seal/Open（-race 下跑）。
func TestKeyRingConcurrent(t *testing.T) {
	ring, err := NewKeyRing(mustKey(t, 32), mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 20 {
				sealed, err := ring.SealWithAAD([]byte("concurrent"), []byte("aad"))
				if err != nil {
					t.Error(err)
					return
				}
				got, err := ring.OpenWithAAD(sealed, []byte("aad"))
				if err != nil {
					t.Error(err)
					return
				}
				if string(got) != "concurrent" {
					t.Errorf("round trip got %q", got)
					return
				}
				_ = ring.NeedsRotation(sealed)
			}
		})
	}
	wg.Wait()
}

// ---- helpers ----

// mustSealRing 用钥环封装明文（失败即测试失败）。
func mustSealRing(t *testing.T, ring *KeyRing, pt string) string {
	t.Helper()
	s, err := ring.Seal([]byte(pt))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// errOf 取构造函数返回的 error（构造成功时返回 nil）。
func errOf[T any](_ *T, err error) error { return err }

// openErr 取钥环解封的错误（解封成功时返回 nil）。
func openErr(t *testing.T, ring *KeyRing, ct string) error {
	t.Helper()
	_, err := ring.Open(ct)
	if err == nil {
		t.Fatal("解封本应失败")
	}
	return err
}

// TestKeyRingCrossFormNeedsRotationWithAAD 跨形态钥环（primary=passphrase
// 形态、历史钥=原始钥形态）× AAD 的 NeedsRotationWithAAD 三态：历史钥封 ⇒
// true / primary 封 ⇒ false / 无关钥封 ⇒ false。
//
// 为什么测这个：NeedsRotationWithAAD 此前只用纯原始钥钥环测过——「primary 是
// passphrase 形态、历史钥是原始钥形态」正是 NewKeyRingWithBoxes 的头号卖点
// 场景；若回归成「忘按形态筛钥（对形态不符候选误做 KDF）」或「primary 命中
// 判定错位」，现有测试抓不住。
func TestKeyRingCrossFormNeedsRotationWithAAD(t *testing.T) {
	rawBox, err := NewBox(mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	passBox, err := NewPassphraseBox("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	otherBox, err := NewBox(mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	ring, err := NewKeyRingWithBoxes(passBox, rawBox)
	if err != nil {
		t.Fatal(err)
	}

	aad := []byte("credential:row-42")
	oldSealed, err := rawBox.SealWithAAD([]byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	primarySealed, err := passBox.SealWithAAD([]byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	unrelatedSealed, err := otherBox.SealWithAAD([]byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		ct   string
		want bool
	}{
		{"历史钥（原始钥形态）封的密文", oldSealed, true},
		{"primary（passphrase 形态）封的密文", primarySealed, false},
		{"无关钥封的密文", unrelatedSealed, false},
	}
	for _, c := range cases {
		if got := ring.NeedsRotationWithAAD(c.ct, aad); got != c.want {
			t.Fatalf("%s：NeedsRotationWithAAD got %v want %v", c.name, got, c.want)
		}
	}
}

// TestKeyRingOpenWithAADRetainsFirstInternalError firstErr 分支：候选返回
// **非密文类错误**（内部故障）时，OpenWithAAD 必须保留它，并在全体候选失败后
// **优先上抛**——而不是用统一的 ErrBadCiphertext 把它吃掉（内部故障消失在统一
// 表述里就再也查不到）。
//
// 为什么测这个：firstErr 分支当前几乎不可达（KDF/GCM 不产内部错），没有钉子
// 意味着未来重构可能把它改成「首个错误直接上抛」或「内部错被统一表述吃掉」
// 而无人察觉。
//
// 注入手段是**包内伪 Box**：aead 置 nil ⇒ 解封走 aeadOrErr 的「Box 未初始化」
// 出口——那既不是 ErrBadCiphertext 也不是 ErrUnsupportedVersion（只有包内能
// 改未导出字段，外部无法构造这种 Box）。
func TestKeyRingOpenWithAADRetainsFirstInternalError(t *testing.T) {
	// 密文由一把**不在任何钥环里**的钥封 ⇒ 任何候选都解不开
	ctBox, err := NewBox(mustKey(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	ct := mustSeal(t, ctBox, "secret")

	t.Run("内部错误来自历史钥候选", func(t *testing.T) {
		primary, err := NewBox(mustKey(t, 32)) // 钥错 ⇒ ErrBadCiphertext
		if err != nil {
			t.Fatal(err)
		}
		oldBox, err := NewBox(mustKey(t, 32))
		if err != nil {
			t.Fatal(err)
		}
		ring, err := NewKeyRingWithBoxes(primary, oldBox)
		if err != nil {
			t.Fatal(err)
		}
		oldBox.aead = nil // 注入内部错误（构造期合法，此刻失效）

		_, err = ring.Open(ct)
		if err == nil {
			t.Fatal("解封本应失败")
		}
		if errors.Is(err, ErrBadCiphertext) {
			t.Fatalf("内部错误不得被统一的 ErrBadCiphertext 吃掉，got %v", err)
		}
		if !strings.Contains(err.Error(), "未初始化") {
			t.Fatalf("应上抛内部错误本身（Box 未初始化），got %v", err)
		}
	})

	t.Run("内部错误来自 primary 候选（优先于密文类错误）", func(t *testing.T) {
		primary, err := NewBox(mustKey(t, 32))
		if err != nil {
			t.Fatal(err)
		}
		wrongBox, err := NewBox(mustKey(t, 32)) // 钥错 ⇒ ErrBadCiphertext
		if err != nil {
			t.Fatal(err)
		}
		ring, err := NewKeyRingWithBoxes(primary, wrongBox)
		if err != nil {
			t.Fatal(err)
		}
		primary.aead = nil // 注入内部错误

		_, err = ring.Open(ct)
		if err == nil {
			t.Fatal("解封本应失败")
		}
		if errors.Is(err, ErrBadCiphertext) {
			t.Fatalf("内部错误不得被统一的 ErrBadCiphertext 吃掉，got %v", err)
		}
		if !strings.Contains(err.Error(), "未初始化") {
			t.Fatalf("应上抛内部错误本身（Box 未初始化），got %v", err)
		}
	})

	t.Run("候选全是密文类错误时仍是统一表述", func(t *testing.T) {
		w1, err := NewBox(mustKey(t, 32))
		if err != nil {
			t.Fatal(err)
		}
		w2, err := NewBox(mustKey(t, 32))
		if err != nil {
			t.Fatal(err)
		}
		ring, err := NewKeyRingWithBoxes(w1, w2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ring.Open(ct); !errors.Is(err, ErrBadCiphertext) {
			t.Fatalf("无内部错误时应统一表述为 ErrBadCiphertext，got %v", err)
		}
	})
}
