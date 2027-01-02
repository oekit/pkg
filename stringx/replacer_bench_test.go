package stringx

import (
	"strings"
	"testing"
)

func benchReplacer(b *testing.B, words []string, text string) {
	r, err := NewMask(words, '*')
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Replace(text)
	}
}

func BenchmarkReplacerReplace_NoMatch(b *testing.B) {
	benchReplacer(b, []string{"bad", "worse", "forbidden"}, strings.Repeat("hello world this is clean text. ", 20))
}

func BenchmarkReplacerReplace_Hit(b *testing.B) {
	benchReplacer(b, []string{"bad", "worse", "forbidden"}, strings.Repeat("hello bad world this is worse text. ", 20))
}

func BenchmarkReplacerReplace_Multibyte(b *testing.B) {
	benchReplacer(b, []string{"赌博", "吸毒"}, strings.Repeat("禁止赌博和吸毒，这是一段干净的文本。", 20))
}

// MultibyteNoMatch 中文无命中遮罩：钉住非 ASCII 根首字符查找路径
// （排序切片二分 vs map[rune]）。
func BenchmarkReplacerReplace_MultibyteNoMatch(b *testing.B) {
	benchReplacer(b, []string{"赌博", "吸毒", "违禁"}, strings.Repeat("这是一段完全干净的中文文本，用于测试无命中路径。", 20))
}
