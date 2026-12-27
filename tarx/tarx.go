package tarx

// 三件套共用的口径底座（#326 坑 2「口径漂移」的解法）：Scan 与 Write 走
// 同一个 walkRel、同一套分类分支——预扫数字与流式写入数字逐字段相等由
// 实现结构保证，奇偶测试（parity_test.go）再钉一层。

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// skippedNameCap SkippedNames 点名样本上限（前 3 个；全量名单是调用方日志的事）。
const skippedNameCap = 3

// Stats 三件套共用的口径计数。Scan 与 Write 对同一棵树的 Stats 逐字段相
// 等（奇偶测试随包交付）；Extract 的同型字段描述流内条目的落地情况。
type Stats struct {
	Files        int      // 常规文件数
	Dirs         int      // 目录数（不含 root 本身）
	Symlinks     int      // 符号链接数（仅 WithSymlinks 开启时可能非零）
	Bytes        int64    // 常规文件内容字节合计
	Skipped      int      // 流会丢下/解包会拒收的条目数（非常规类型、穿越条目）
	SkippedNames []string // 前 3 个被跳过条目的点名样本（穿越条目/非常规类型混排，按遇序）
	// ManifestLines 逐文件 sha256 清单行（`<hex>  <name>`，仅 Write 开启
	// WithManifest 时非空；名字含反斜杠/换行时按 GNU sha256sum 转义形态写出，
	// 行首带 `\` 前缀，见 manifest.go #914）。暴露给调用方是为了让它能
	// **独立地**核对清单（远端 `sha256sum -c` 之外还要报告「校验了几个
	// 文件」这类事实）——清单本身已随流走到接收端，这里给的是发送侧的同一份
	// 内容。
	ManifestLines []string
}

// skip 计一条跳过并留点名样本（封顶 skippedNameCap）。
func (s *Stats) skip(name string) {
	s.Skipped++
	if len(s.SkippedNames) < skippedNameCap {
		s.SkippedNames = append(s.SkippedNames, name)
	}
}

// classify 流式写入器的分类口径（单源）：常规文件 / 目录 / 其余跳过。
// symlink、设备、socket、fifo 默认归「流会丢下的」——符号链接默认不传输，
// 链接目标逃逸 root 的整类问题面随之消失。
//
// **开启链接语义时**（WithSymlinks）symlink 单独归类，由写侧写 TypeSymlink
// 条目承载——设备/socket/fifo 仍然跳过（它们跨 tar 流没有合法形态）。
func classify(d fs.DirEntry) (regular, dir bool) {
	return d.Type().IsRegular(), d.Type().IsDir()
}

// isSymlink 条目是否为符号链接（Linkname 形态的载体）。
func isSymlink(d fs.DirEntry) bool {
	return d.Type()&fs.ModeSymlink != 0
}

// walkRel 以 root 为基准行走并回调（相对名 rel 恒为 `/` 分隔的斜杠路径，
// tar 名即此形态）。filepath.WalkDir 语义：字典序、不跟随目录符号链接、
// 行走错误原样上抛（含路径上下文）。Scan 与 Write 共用——同序同分类是
// 奇偶相等的前提。root 本身不回调。
func walkRel(root string, fn func(rel, path string, d fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		return fn(filepath.ToSlash(rel), path, d)
	})
}

// countEntry 预扫/写出共用的计数分支：按分类口径累计 Stats，返回条目
// 形态（常规文件/目录；其余为跳过）。regular 需要 size 时由调用方取
// d.Info()（Scan 累 Bytes、Write 写 header）。
func countEntry(s *Stats, rel string, d fs.DirEntry) (regular, isDir bool) {
	isRegular, isDirectory := classify(d)
	switch {
	case isRegular:
		s.Files++
		return true, false
	case isDirectory:
		s.Dirs++
		return false, true
	default:
		s.skip(rel)
		return false, false
	}
}

// scanFileSize 预扫口径下的常规文件字节数（与 Write 写出的 header.Size/
// 内容长度同源——都取 FileInfo.Size）。
func scanFileSize(d fs.DirEntry) (int64, error) {
	fi, err := d.Info()
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// safeJoin 防御式解包的落点判定：归档条目名必须是 root 内的相对路径。
// 绝对路径、`..` 穿越（首段或中段逃出）、空名、以及清洗后落点越出 root
// 的名字一律拒绝（调用方跳过并计数）——**检测并拒绝**，不做静默改写：
// `../../etc/passwd` 被改写成 `etc/passwd` 落地是「消毒式」语义，恶意条
// 目必须可见地死掉，否则审计面失真。
func safeJoin(root, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	clean := filepath.Clean(name)
	if filepath.IsAbs(name) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	target := filepath.Join(root, clean)
	if !withinDir(root, target) {
		return "", false
	}
	return target, true
}

// withinDir target 是否落在 dir 内（含 dir 本身）。Clean 后按分隔符前缀
// 判定（双保险，覆盖 join 后仍越界的构造）。
func withinDir(dir, target string) bool {
	dir = filepath.Clean(dir)
	if target == dir {
		return true
	}
	return strings.HasPrefix(target, dir+string(filepath.Separator))
}

// osEnsureDir 递归建父目录（Extract 的条目可能先于其父目录出现）。
func osEnsureDir(dir string) error {
	return os.MkdirAll(dir, 0o755)
}
