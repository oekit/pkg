package tarx

import (
	"archive/tar"
	"bytes"
	stderrors "errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// totalFileBytes 统计 root 之下常规文件内容字节合计（root 不存在按 0）。
func totalFileBytes(t *testing.T, root string) int64 {
	t.Helper()
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		total += fi.Size()
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir %s: %v", root, err)
	}
	return total
}

// #948 回归：WithMaxBytes 超限即停并返回哨兵错误，落盘字节不越过上限。
func TestExtract_MaxBytes(t *testing.T) {
	const limit = int64(1 << 20) // 1 MiB
	payload := strings.Repeat("a", 4<<20)
	data := buildTar(t, []tarSpec{{name: "big.bin", typeflag: tar.TypeReg, body: payload}})

	root := filepath.Join(t.TempDir(), "root")
	st, err := Extract(bytes.NewReader(data), root, WithMaxBytes(limit))
	if !stderrors.Is(err, ErrExtractLimit) {
		t.Fatalf("应返回 ErrExtractLimit, got %v", err)
	}
	if got := totalFileBytes(t, root); got > limit {
		t.Fatalf("落盘字节 %d 超过上限 %d", got, limit)
	}
	if st.Bytes > limit {
		t.Fatalf("Stats.Bytes %d 超过上限 %d", st.Bytes, limit)
	}
	if st.Files != 0 {
		t.Fatalf("超限条目不得落地（st.Files=%d）", st.Files)
	}

	// 正对照：缺省不设限（保持既有行为，不 breaking）——同一个 4 MiB 归档照常落地。
	rootOK := filepath.Join(t.TempDir(), "root-ok")
	stOK, errOK := Extract(bytes.NewReader(data), rootOK)
	if errOK != nil {
		t.Fatalf("缺省（不设限）不应报错: %v", errOK)
	}
	if stOK.Files != 1 || stOK.Bytes != int64(len(payload)) {
		t.Fatalf("缺省解包: Files=%d Bytes=%d, want 1/%d", stOK.Files, stOK.Bytes, len(payload))
	}

	// 边界对照：上限恰好等于条目大小 → 正常落地。
	rootEq := filepath.Join(t.TempDir(), "root-eq")
	stEq, errEq := Extract(bytes.NewReader(data), rootEq, WithMaxBytes(int64(len(payload))))
	if errEq != nil {
		t.Fatalf("上限恰等于条目大小不应报错: %v", errEq)
	}
	if stEq.Files != 1 || stEq.Bytes != int64(len(payload)) {
		t.Fatalf("边界解包: Files=%d Bytes=%d", stEq.Files, stEq.Bytes)
	}
}

// #948 回归：WithMaxEntries 条目数上限含被跳过的条目；超限即停。
func TestExtract_MaxEntries(t *testing.T) {
	data := buildTar(t, []tarSpec{
		{name: "../evil.txt", typeflag: tar.TypeReg, body: "x"}, // 被跳过的条目也计数
		{name: "a.txt", typeflag: tar.TypeReg, body: "a"},
		{name: "b.txt", typeflag: tar.TypeReg, body: "b"},
		{name: "c.txt", typeflag: tar.TypeReg, body: "c"},
	})

	root := filepath.Join(t.TempDir(), "root")
	st, err := Extract(bytes.NewReader(data), root, WithMaxEntries(2))
	if !stderrors.Is(err, ErrExtractLimit) {
		t.Fatalf("应返回 ErrExtractLimit, got %v", err)
	}
	if st.Skipped != 1 || st.Files != 1 {
		t.Fatalf("前 2 条（1 跳过 + 1 落地）后应停在第三条: Skipped=%d Files=%d", st.Skipped, st.Files)
	}
	for _, name := range []string{"b.txt", "c.txt"} {
		if _, statErr := os.Stat(filepath.Join(root, name)); !os.IsNotExist(statErr) {
			t.Fatalf("%s 不应落地（超限即停）, stat err=%v", name, statErr)
		}
	}

	// 正对照：不设限时 4 个条目全部读过去（1 跳过 + 3 落地）。
	rootAll := filepath.Join(t.TempDir(), "root-all")
	stAll, errAll := Extract(bytes.NewReader(data), rootAll)
	if errAll != nil {
		t.Fatalf("不设限不应报错: %v", errAll)
	}
	if stAll.Skipped != 1 || stAll.Files != 3 {
		t.Fatalf("不设限: Skipped=%d Files=%d, want 1/3", stAll.Skipped, stAll.Files)
	}
}

// #948：选项非法值构造期 fail-fast（仓规总则①）。
func TestExtractLimitOptions_FailFast(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
	}{
		{"WithMaxBytes(0)", func() { WithMaxBytes(0) }},
		{"WithMaxBytes(-1)", func() { WithMaxBytes(-1) }},
		{"WithMaxEntries(0)", func() { WithMaxEntries(0) }},
		{"WithMaxEntries(-1)", func() { WithMaxEntries(-1) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("构造期非法值应 panic（仓规总则①）")
				}
			}()
			tc.fn()
		})
	}
}
