package tarx

// manifest 自证（#326）：「传输完成」与「传输被证明」是两回事——流尾
// 逐文件 sha256 清单让接收端能证明收到的树就是发出的树。格式取 sha256sum
// 文本格式（`<hex>  <name>`）：远端有 ssh 就能人工 `sha256sum -c`，程序化
// 核对用 VerifyManifest（ErrMismatch 指名文件）。
//
// 名字转义（#914，GNU sha256sum 兼容口径）：合法 unix 文件名可含反斜杠与
// 换行——未转义时名字里的 `\n` 会把清单行劈成两行（自证闭环必然 ErrMismatch），
// 反斜杠在 GNU `sha256sum -c` 侧同样核对不上。名字含 `\` 或 `\n` 时按
// GNU 协议写出：清单行以 `\` 前缀标记转义形态，名字里 `\` → `\\`、
// `\n` → `\n`（两字符）；读取端（parseManifestLine）识别行首 `\` 并反转义。
// 不含这两类字符的名字行形态不变（与旧清单、与 GNU 输出逐字节一致）。

import (
	"crypto/sha256"
	"encoding/hex"
	stderrors "errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/oekit/pkg/errors"
)

// ManifestName WithManifest 夹带的清单条目名（解包后位于 root/<ManifestName>；
// 核对完是否删除由调用方定——一般 `os.Remove` 一行）。
const ManifestName = "oekit-tarx-manifest.txt"

// manifest 核对错误哨兵（errors.Is 判定；语义见各注释）。
var (
	// ErrNoManifest 目录里没有清单（root/<ManifestName> 不存在）——
	// 没用 WithManifest 的流解出来的树自然没有，调用方据此区分「没自证」
	// 与「自证失败」。
	ErrNoManifest = stderrors.New("tarx: manifest 不存在")
	// ErrMismatch 清单核对失败：文件缺失、内容被篡改、清单行格式非法
	// ——错误消息点名具体文件/行号。
	ErrMismatch = stderrors.New("tarx: manifest 核对失败")
)

// VerifyManifest 对解包后的树核对清单（读 root/<ManifestName>，逐文件
// sha256 比对）。
//
// 判定口径（与 sha256sum -c 一致）：
//
//   - 清单列出的文件缺失或摘要不符 → ErrMismatch（消息指名文件）；
//   - 清单行格式非法（前 64 字节非 hex 等）→ ErrMismatch（消息指名行号）；
//   - 树里多出的文件不核对（sha256sum -c 同语义——清单只承诺「列出的
//     都在且对」；「树比清单大」的检测是 Extract Stats 的事）；
//   - 清单文件本身缺失 → ErrNoManifest。
func VerifyManifest(root string) error {
	manifestPath := filepath.Join(root, ManifestName)
	data, err := os.ReadFile(manifestPath)
	if stderrors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNoManifest, ManifestName)
	}
	if err != nil {
		return err
	}

	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue // 末尾换行容忍
		}
		want, name, ok := parseManifestLine(line)
		if !ok {
			return fmt.Errorf("%w: %s 第 %d 行格式非法: %q", ErrMismatch, ManifestName, i+1, line)
		}
		target, ok := safeJoin(root, name)
		if !ok {
			// 清单被改出穿越条目：与解包同口径判死——绝不按清单指名走出
			// root（落点约束先行，os.Open 的名字不再是自由污点）
			return fmt.Errorf("%w: %s: 条目名越界 %q", ErrMismatch, ManifestName, name)
		}
		f, err := os.Open(target)
		if err != nil {
			if stderrors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%w: %s: 清单列出的文件缺失", ErrMismatch, name)
			}
			return err
		}
		sum := sha256.New()
		_, copyErr := io.Copy(sum, f)
		closeErr := f.Close()
		if copyErr != nil {
			return errors.Wrapf(copyErr, "tarx: %s: 读取中止", name)
		}
		if closeErr != nil {
			return errors.Wrapf(closeErr, "tarx: %s: 关闭失败", name)
		}
		if got := hex.EncodeToString(sum.Sum(nil)); got != want {
			return fmt.Errorf("%w: %s: 期望 sha256 %s，实得 %s", ErrMismatch, name, want, got)
		}
	}
	return nil
}

// formatManifestLine 生成一行清单（`<hex>  <name>`，GNU sha256sum 文本格式，
// #914）：名字含反斜杠或换行时走 GNU 转义协议——行首加 `\`，名字里的
// `\` → `\\`、换行 → `\n`（两字符，不劈行）。其余名字形态不变。
func formatManifestLine(hashHex, name string) string {
	if !manifestNeedsEscape(name) {
		return hashHex + "  " + name
	}
	var b strings.Builder
	b.Grow(len(hashHex) + 2 + len(name) + 1)
	b.WriteByte('\\')
	b.WriteString(hashHex)
	b.WriteString("  ")
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(name[i])
		}
	}
	return b.String()
}

// manifestNeedsEscape 名字是否触发 GNU sha256sum 转义形态（含反斜杠或换行）。
// 与 GNU 一致只认这两个字符：放宽到其它控制字符会让 GNU `sha256sum -c`
// 解不出（它的反转义只认 `\\` 与 `\n`），破坏兼容承诺。
func manifestNeedsEscape(name string) bool {
	return strings.ContainsAny(name, "\\\n")
}

// unescapeManifestName 反转义 GNU 形态的转义条目名（`\\` → `\`、`\n` → 换行）。
// 非法转义序列（反斜杠后跟其它字符，或末尾孤立反斜杠）返回 false——与 GNU
// 读取端同口径（判为格式非法，不静默保留字面量）。
func unescapeManifestName(s string) (string, bool) {
	if !strings.ContainsRune(s, '\\') {
		return s, true
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(s) {
			return "", false
		}
		i++
		switch s[i] {
		case '\\':
			b.WriteByte('\\')
		case 'n':
			b.WriteByte('\n')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// parseManifestLine 解析 sha256sum 文本格式一行：64 位 hex + 两个字符分隔
// （空格=文本模式 / 星号=二进制模式）+ 条目名；行首 `\` 标记 GNU 转义形态
// （#914），条目名按 GNU 口径反转义。返回 (期望hex, 名, 合法)。
func parseManifestLine(line string) (want, name string, ok bool) {
	escaped := strings.HasPrefix(line, "\\")
	if escaped {
		line = line[1:]
	}
	if len(line) < 66 || line[64] != ' ' || (line[65] != ' ' && line[65] != '*') {
		return "", "", false
	}
	want, name = line[:64], line[66:]
	if _, err := hex.DecodeString(want); err != nil {
		return "", "", false
	}
	if escaped {
		name, ok = unescapeManifestName(name)
		if !ok {
			return "", "", false
		}
	}
	return want, name, true
}
