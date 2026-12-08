package secretx

// 主密钥轮换钥环（#691）：Box 是**单钥模型**——一把主钥、一种形态密文
// （v1 原始主密钥 / v2 passphrase 派生），靠密文版本前缀选「形态」而非
// 「钥代次」。主密钥轮换因此只能由消费方自己维护旧钥列表、按前缀分发、
// 手写重封——三件事各写各的，散在十几个仓里，且「哪把钥命中」很容易被
// 日志反推出来。本文件把这套轮换收成库级钥环：调用方只管给「新钥 +
// 历史钥」，解封、重封判定、跨形态过渡都由库里做。
//
// 设计立场（与 Box 同源的四条纪律）：
//   - **封装只用 primary**：Seal 恒用当前主钥，密文形态由 primary 的
//     形态决定（v1 原始主钥 / v2 passphrase）；
//   - **解封按形态筛钥**：形态版本位仍决定解封路径——v1 密文只由原始主钥
//     形态的钥解，v2 密文只由 passphrase 形态的钥解；钥环里若没有对应形态
//     的钥 ⇒ ErrUnsupportedVersion（与单 Box 跨形态行为一致），形态匹配
//     但钥错/密文坏 ⇒ ErrBadCiphertext（与单 Box 错误纪律一致）；
//   - **错误统一、不泄露**：全部钥解不开时统一 ErrBadCiphertext——不区分
//     「钥不匹配」与「密文损坏」，更不暴露「哪把历史钥命中了」；
//   - **构造期 fail-fast**：缺钥 / 长度非法 / 历史钥超上限一律构造期报错
//     （加密原语没有「带病运行」的合法形态）。

import (
	stderrors "errors"
	"strings"

	"github.com/oekit/pkg/errors"
)

// ErrTooManyOldKeys 钥环历史钥数量超过硬上限（构造期 fail-fast）。
//
// 历史钥是「解密候选」，不是「钥库」——数量失控通常意味着调用方把钥环
// 当配置仓用（把不该长期驻留的钥全塞进来）。构造期拒绝优于运行期静默
// 截断：静默截断会让最后几把钥永远解不开旧密文，且没有任何提示。
var ErrTooManyOldKeys = stderrors.New("secretx: too many old keys")

// MaxOldKeys 钥环历史钥数量硬上限（#691）。
//
// 取值理由：主密钥轮换是有节奏的事件（按周期换 / 事故后换），一次保留
// 8 把历史钥足以覆盖「按季度轮换 + 留两个季度存量」的常见口径，同时给
// 「构造期忘了收口」一个硬闸。超限返回 ErrTooManyOldKeys（不静默截断）。
const MaxOldKeys = 8

// missingPassphraseError 是钥环构造期「passphrase 缺失」的错误：同时命中
// ErrNoKey 与 ErrNoPassphrase 两个哨兵——钥环语境下「passphrase 缺失」
// 就是「主密钥缺失」（fail-fast 口径与 NewBox 的 ErrNoKey 一致），而
// passphrase 形态既有的哨兵 ErrNoPassphrase 也应可判定（两个判据给同一
// 事实，不给消费方制造二选一的歧义）。
type missingPassphraseError struct{}

func (missingPassphraseError) Error() string { return "secretx: passphrase missing" }

// Is 命中 ErrNoKey 与 ErrNoPassphrase 两个哨兵。
func (missingPassphraseError) Is(target error) bool {
	return target == ErrNoKey || target == ErrNoPassphrase
}

// errMissingPassphrase 是 missingPassphraseError 的包级单例。
var errMissingPassphrase error = missingPassphraseError{}

// KeyRing 主密钥轮换钥环（#691）。
//
// 一次构造给出「当前主钥 + 历史钥」：Seal 恒用主钥封装（密文形态由主钥
// 形态决定），Open 先试主钥、再按序试历史钥，任一解出即返回。密文形态
// （v1 / v2）由版本前缀决定，与钥代次正交——因此钥环同时支持跨形态轮换
// （旧主钥是原始密钥 → 新主钥是 passphrase 派生，见 NewKeyRingWithBoxes）。
//
// 并发安全：钥环构造后只读（primary/old 均不再变更），可被多个 goroutine
// 并发共享（内部 Box 的加密路径无共享可变状态——同 Box 的既有纪律）。
type KeyRing struct {
	primary *Box   // 当前主钥（封装只用它）
	old     []*Box // 历史钥（按序尝试解密）
}

// NewKeyRing 以原始主密钥（16/24/32 字节 AES 钥）创建钥环：primary 负责
// 封装，old 为历史钥（按顺序尝试解密）。全部钥同形态（原始主密钥形态，
// 封装产出 "v1:" 密文）。
//
// 构造期 fail-fast：缺钥 ErrNoKey、长度非法 ErrBadKeySize、历史钥数量
// 超过 MaxOldKeys 返回 ErrTooManyOldKeys（不静默截断——截断会让最后几把
// 钥永远解不开旧密文且无任何提示）。
func NewKeyRing(primary []byte, old ...[]byte) (*KeyRing, error) {
	if len(primary) == 0 {
		return nil, ErrNoKey
	}
	if !validKeySize(len(primary)) {
		return nil, errors.Wrapf(ErrBadKeySize, "secretx: primary master key %d 字节", len(primary))
	}
	if len(old) > MaxOldKeys {
		return nil, errors.Wrapf(ErrTooManyOldKeys, "secretx: %d 把历史钥（上限 %d）", len(old), MaxOldKeys)
	}
	pb, err := NewBox(primary)
	if err != nil {
		return nil, err
	}
	boxes := make([]*Box, 0, len(old))
	for i, k := range old {
		if len(k) == 0 {
			return nil, errors.Wrapf(ErrNoKey, "secretx: 第 %d 把历史钥缺失", i)
		}
		if !validKeySize(len(k)) {
			return nil, errors.Wrapf(ErrBadKeySize, "secretx: 第 %d 把历史钥 %d 字节", i, len(k))
		}
		b, err := NewBox(k)
		if err != nil {
			return nil, err
		}
		boxes = append(boxes, b)
	}
	return &KeyRing{primary: pb, old: boxes}, nil
}

// NewPassphraseKeyRing 以 passphrase 创建钥环（形态恒为 v2——全部 passphrase
// 都派生为 passphrase 形态，封装产出 "v2:" 密文）。
//
// 构造期 fail-fast：passphrase 缺失返回同时命中 ErrNoKey 与 ErrNoPassphrase
// 的错误（钥环语境下「passphrase 缺失」就是「主密钥缺失」），历史钥数量
// 超过 MaxOldKeys 返回 ErrTooManyOldKeys。
func NewPassphraseKeyRing(primary string, old ...string) (*KeyRing, error) {
	if primary == "" {
		return nil, errMissingPassphrase
	}
	if len(old) > MaxOldKeys {
		return nil, errors.Wrapf(ErrTooManyOldKeys, "secretx: %d 把历史 passphrase（上限 %d）", len(old), MaxOldKeys)
	}
	pb, err := NewPassphraseBox(primary)
	if err != nil {
		return nil, err
	}
	boxes := make([]*Box, 0, len(old))
	for i, p := range old {
		if p == "" {
			return nil, errors.Wrapf(errMissingPassphrase, "secretx: 第 %d 把历史 passphrase 缺失", i)
		}
		b, err := NewPassphraseBox(p)
		if err != nil {
			return nil, err
		}
		boxes = append(boxes, b)
	}
	return &KeyRing{primary: pb, old: boxes}, nil
}

// NewKeyRingWithBoxes 以已构造的 Box 组合钥环：primary 决定封装形态，
// old 可以是任意形态（用于跨形态轮换：v1 主钥 → v2 passphrase）。
//
// 跨形态轮换的形态对照：primary 是 passphrase 形态（封装产出 "v2:"）、
// old 是原始主密钥形态（解 "v1:" 存量密文）——存量数据零迁移地换到新
// 形态；反之（旧 passphrase → 新原始主钥）同样成立。
//
// 构造期 fail-fast：primary 缺失或形态非法返回 ErrNoKey、历史钥数量超过
// MaxOldKeys 返回 ErrTooManyOldKeys。
func NewKeyRingWithBoxes(primary *Box, old ...*Box) (*KeyRing, error) {
	if err := validBox(primary); err != nil {
		return nil, err
	}
	if len(old) > MaxOldKeys {
		return nil, errors.Wrapf(ErrTooManyOldKeys, "secretx: %d 把历史钥（上限 %d）", len(old), MaxOldKeys)
	}
	boxes := make([]*Box, 0, len(old))
	for i, b := range old {
		if err := validBox(b); err != nil {
			return nil, errors.Wrapf(err, "secretx: 第 %d 把历史钥形态非法", i)
		}
		boxes = append(boxes, b)
	}
	return &KeyRing{primary: primary, old: boxes}, nil
}

// validBox 校验 Box 形态合法：原始主密钥形态（aead）或 passphrase 派生形态
// （pass）二选一。零值/nil Box 视为缺钥（ErrNoKey）——加密原语的零值不可用
// 必须显式报错，而不是静默产出空密文。
func validBox(b *Box) error {
	if b == nil {
		return ErrNoKey
	}
	if b.aead == nil && b.pass == "" {
		return errors.Wrapf(ErrNoKey, "secretx: Box 未初始化（须由 NewBox/NewPassphraseBox 创建）")
	}
	if b.aead != nil && b.pass != "" {
		return errors.Wrapf(ErrNoKey, "secretx: Box 同时持有原始主密钥与 passphrase（形态非法）")
	}
	return nil
}

// isPassphrase 报告该 Box 是否为 passphrase 派生形态（#212）。
func (b *Box) isPassphrase() bool { return b != nil && b.pass != "" }

// Seal 封装明文：恒用 primary，密文版本前缀由 primary 的形态决定
// （原始主密钥形态 ⇒ "v1:"，passphrase 形态 ⇒ "v2:"）。
func (r *KeyRing) Seal(plaintext []byte) (string, error) {
	return r.SealWithAAD(plaintext, nil)
}

// SealWithAAD 同 Seal，额外绑定附加认证数据（AAD 不入密文但参与认证——
// 密文挪到别的行/别的用途上解封必失败）。
func (r *KeyRing) SealWithAAD(plaintext, aad []byte) (string, error) {
	if r == nil || r.primary == nil {
		return "", stderrors.New("secretx: KeyRing 未初始化（须由 NewKeyRing 等创建）")
	}
	return r.primary.SealWithAAD(plaintext, aad)
}

// Open 解封 Seal 的产物：先试 primary，再按 old 顺序试；任一解出即返回。
//
// ⚠️ 解封成本口径同 OpenWithAAD（#703）：v2（passphrase 形态）候选**逐个全额
// KDF**（每个候选一次 PBKDF2-HMAC-SHA256 × PassphraseKDFIterations＝600,000
// 次迭代，单核百毫秒级），成本 ∝ 钥环里 passphrase 形态的候选数（主钥 + N 把
// passphrase 历史钥 ⇒ 最坏 (N+1) 次 KDF）；v1（原始主密钥形态）候选**不做
// KDF**（派生发生在构造期）⇒ 原始钥形态的钥环没有这条放大。派生的主密钥
// **不缓存**（防派生钥材料扩大驻留——该取舍维持不变）⇒ 每次解封都重新付全额
// KDF。配置指引：passphrase 形态的历史钥建议 ≤ 2-3 把；迁移期能换回**原始钥
// 形态**的历史钥就换回（原始钥候选跳过 KDF）。完整成本口径见 OpenWithAAD。
func (r *KeyRing) Open(ciphertext string) ([]byte, error) {
	return r.OpenWithAAD(ciphertext, nil)
}

// OpenWithAAD 解封带 AAD 的密文（AAD 必须与 SealWithAAD 时逐字节一致）。
//
// 解封顺序与错误分流：
//   - **形态先筛钥**：版本前缀决定形态——"v1" 密文只由原始主密钥形态的钥
//     解、"v2" 密文只由 passphrase 形态的钥解；钥环里没有对应形态的钥 ⇒
//     ErrUnsupportedVersion（与单 Box 跨形态行为一致）；
//   - **形态匹配后再试钥**：primary 优先，其后按 old 顺序；任一解出即返回；
//   - **全部解不出** ⇒ 统一 ErrBadCiphertext：不区分「钥不匹配」与「密文
//     损坏」，更不暴露「哪把历史钥命中了」。
//
// ⚠️ 解封成本口径（#703）——本方法是**逐请求热路径**，成本随钥环里 passphrase
// 形态的候选数线性放大：
//   - **v2（passphrase 形态）候选逐个全额 KDF**：每个候选一次
//     PBKDF2-HMAC-SHA256 × PassphraseKDFIterations（600,000 次迭代，单核百
//     毫秒级）。派生的主密钥**不缓存**（防派生钥材料扩大驻留——该取舍维持原
//     裁决），因此每次解封都重新付全额 KDF；
//   - **成本 ∝ 形态匹配的候选数**：主钥 + N 把 passphrase 历史钥 ⇒ 最坏
//     (N+1) 次 KDF（MaxOldKeys=8 ⇒ 上限 9 次 × 600k 迭代）；
//   - **v1（原始主密钥形态）候选不做 KDF**（派生发生在构造期）⇒ 原始钥形态
//     的钥环没有这条放大；
//   - **放大系数攻击者可控**：版本前缀与 salt 都来自密文文本 ⇒ 对 passphrase
//     钥环的服务，任意 "v2:" + 垃圾负载的请求都会强制走满 (N+1) 次 KDF。
//     逐请求调用本方法的场景必须确认钥环规模可控。
//
// 配置指引（#703）：
//   - passphrase 形态的历史钥建议 **≤ 2-3 把**（每把 = 每次解封多一轮 600k
//     迭代）：口令轮换越密、留存越久，解封路径越贵；
//   - 迁移期能换回**原始钥形态**的历史钥就换回（原始钥候选跳过 KDF）——跨
//     形态钥环由 NewKeyRingWithBoxes 组合（primary 决定封装形态，old 可为任意
//     形态）；
//   - 存量巡检类调用（NeedsRotation / NeedsRotationWithAAD）同样按候选数付
//     KDF ⇒ 放在低频路径上，不要逐请求调用。
func (r *KeyRing) OpenWithAAD(ciphertext string, aad []byte) ([]byte, error) {
	if r == nil || r.primary == nil {
		return nil, stderrors.New("secretx: KeyRing 未初始化（须由 NewKeyRing 等创建）")
	}
	version, _, ok := strings.Cut(ciphertext, versionSep)
	if !ok {
		return nil, errors.Wrapf(ErrUnsupportedVersion, "secretx: 密文缺少版本前缀")
	}
	candidates := r.candidates(version)
	if len(candidates) == 0 {
		// 版本前缀来自密文文本 ⇒ **攻击者可控** ⇒ 用 %q 转义后再进错误
		// 文本（与 secretx.go 的 %q 口径一致）：裸 %s 会让攻击者把换行等
		// 控制字符塞进错误串，日志/告警被伪造成多行。
		return nil, errors.Wrapf(ErrUnsupportedVersion, "secretx: 钥环内没有可解 %q 形态密文的钥", version)
	}
	// firstErr 记录首个非密文类错误（内部故障）：形态匹配但钥解不开属于
	// 正常情形（钥不匹配 / 密文损坏），统一表述为 ErrBadCiphertext；内部
	// 故障不伪装成密文问题——那会让真实故障消失在统一表述里。
	var firstErr error
	for _, b := range candidates {
		pt, err := b.OpenWithAAD(ciphertext, aad)
		if err == nil {
			return pt, nil
		}
		if !errors.Is(err, ErrBadCiphertext) && !errors.Is(err, ErrUnsupportedVersion) && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, errors.Wrapf(ErrBadCiphertext, "secretx: 钥环解封失败")
}

// candidates 按版本形态筛出可解密的钥：primary 优先，其后是历史钥（按序）。
//
// 形态不匹配的钥不进候选（它们的 Open 只会返回 ErrUnsupportedVersion）——
// 筛掉的代价是「钥环内没有对应形态的钥」这一情形由调用方在候选为空时
// 统一判为 ErrUnsupportedVersion。
func (r *KeyRing) candidates(version string) []*Box {
	out := make([]*Box, 0, len(r.old)+1)
	add := func(b *Box) {
		if b == nil {
			return
		}
		switch version {
		case VersionV1:
			if !b.isPassphrase() {
				out = append(out, b)
			}
		case VersionV2:
			if b.isPassphrase() {
				out = append(out, b)
			}
		}
	}
	add(r.primary)
	for _, b := range r.old {
		add(b)
	}
	return out
}

// NeedsRotation 报告该密文是否需要重封（primary 解不开、某把历史钥能解）。
//
// 只回布尔，不暴露命中哪把历史钥（重封排期只需要「要不要重封」这一个
// 事实）。primary 能解 ⇒ false；primary 解不开但某把 old 能解 ⇒ true；
// 都解不开 ⇒ false（那不是「待重封」而是「解不开」——两者的处置不同：
// 前者重封，后者报错）。
//
// ⚠️ **本方法按不带 AAD 解封**（密文里没有 AAD 的影子，解封方必须提供
// AAD 才可能解开）⇒ 带 AAD 封的密文在本方法下**恒为 false**——那是
// 「判不了」，不是「不需重封」。按 AAD 判定重封的调用方必须用
// NeedsRotationWithAAD。
//
// 成本提示：passphrase 形态下每次解封尝试都要做一次 PBKDF2 派生
// （PassphraseKDFIterations 次迭代）⇒ 本方法的 KDF 成本随**候选钥数**
// 线性放大（N 把 passphrase ⇒ N 次派生）。存量巡检类调用方应把它放在
// 低频路径上，不要逐请求调用。
func (r *KeyRing) NeedsRotation(ciphertext string) bool {
	return r.NeedsRotationWithAAD(ciphertext, nil)
}

// NeedsRotationWithAAD 同 NeedsRotation，但按给定 AAD 判定（#691）。
//
// 存在的理由：NeedsRotation 按**不带 AAD** 解封 ⇒ 带 AAD 封的密文恒被判
// 为「不需要重封」——存量密文永远不会被排进重封队列（**静默漏报**）。
// 带 AAD 的密文必须由解封方提供原 AAD（行 id / 用途标签）才可能解开，
// 所以「是否待重封」这个判断也必须带同一份 AAD 才有意义。
//
// AAD 必须与 SealWithAAD 时逐字节一致；AAD 不符时 primary 与历史钥都解
// 不开 ⇒ 返回 false（那是「解不开」，不是「不需重封」——处置不同，见
// NeedsRotation 的说明）。
//
// 成本提示同 NeedsRotation（#703）：passphrase 形态候选逐个全额 KDF，成本
// ∝ passphrase 形态的候选数 ⇒ 本方法同样应放在低频路径（完整口径见
// OpenWithAAD）。
func (r *KeyRing) NeedsRotationWithAAD(ciphertext string, aad []byte) bool {
	if r == nil || r.primary == nil {
		return false
	}
	if _, err := r.primary.OpenWithAAD(ciphertext, aad); err == nil {
		return false
	}
	for _, b := range r.old {
		if b == nil {
			continue
		}
		if _, err := b.OpenWithAAD(ciphertext, aad); err == nil {
			return true
		}
	}
	return false
}
