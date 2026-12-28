package collection

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNaturalOrder(t *testing.T) {
	large := strings.Repeat("1", 21)
	for _, tc := range []struct {
		name   string
		prefix string
		want   []string
	}{
		{"long numbers", "", []string{"2", "10", "18446744073709551615", "18446744073709551616", large, strings.Repeat("9", 150)}},
		{"shared number", `C:\本\` + large + `\巻10.zip:第`, []string{"1-2", "1-10", "2", "10"}},
		{"partial number", "chapter", []string{"102", "109", "1002", "10021"}},
		{"padding and suffix", "第", []string{"01p02", "1p2", "001p10", "02p1", "10p12"}},
		{"byte order", "", []string{"(cover)", "0", "01", "1", "11", "A1", "A2", "A10", "a2", "あ", "３"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := make([]ImagePath, len(tc.want))
			for i, name := range tc.want {
				want[i] = ImagePath{Path: tc.prefix + name + ".png"}
			}
			for i := range want {
				got := append(slices.Clone(want[i:]), want[:i]...)
				slices.Reverse(got)
				NaturalOrder(got)
				if !slices.Equal(got, want) {
					t.Fatalf("rotation %d: got %v, want %v", i, got, want)
				}
			}
		})
	}
}

func TestNaturalOrderDuplicateMembers(t *testing.T) {
	want := []ImagePath{
		{Path: "page02.jpg", EntryNumber: 8},
		{Path: "page2.jpg", EntryNumber: 1},
		{Path: "page2.jpg", EntryNumber: 4},
		{Path: "page10.jpg", EntryNumber: 2},
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	NaturalOrder(got)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func FuzzNaturalOrder(f *testing.F) {
	f.Add("2.png", "10.png", "111111111111111111111.png")
	f.Add("000", "0", "00")
	f.Add("巻01:page2", "巻1:page2", "巻01:page10")
	f.Add("102", "109", "1002")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		paths := []ImagePath{{Path: a}, {Path: b}, {Path: c}}
		NaturalOrder(paths)
		// Compare full spellings independently of the shared-prefix skip.
		// Checking the nonadjacent pair catches cycles in the comparator.
		for i, p := range paths {
			for _, q := range paths[i+1:] {
				if p.Path == q.Path {
					continue
				}
				if compareNames(p.Path, q.Path) >= 0 || compareNames(q.Path, p.Path) <= 0 {
					t.Fatalf("inconsistent order: %q, %q, %q", paths[0].Path, paths[1].Path, paths[2].Path)
				}
			}
		}
	})
}

const orderPages = 10000

// Keep the input identical between iterations. The multiplier is coprime
// to the number of entries, so each page occurs exactly once.
func BenchmarkNaturalOrder(b *testing.B) {
	for _, tc := range []struct {
		name, prefix string
	}{
		{"short", ""},
		{"folder", `C:\Users\reader\Pictures\2025年\第12巻\画像\第03章\写真アルバム第4版\ページ`},
		{"archive", `D:\電子書籍\2025\第12巻.zip:本編/第3章/ページ`},
		{"longID", `D:\111111111111111111111111111111\本編\page`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			base := make([]ImagePath, orderPages)
			for i := range base {
				base[i].Path = fmt.Sprintf("%s%d.png", tc.prefix, (i*7919)%orderPages)
			}
			paths := make([]ImagePath, len(base))
			b.ReportAllocs()
			for b.Loop() {
				copy(paths, base)
				NaturalOrder(paths)
			}
		})
	}
}

func BenchmarkOpenZIP(b *testing.B) {
	book := filepath.Join(b.TempDir(), "第12巻.zip")
	f, err := os.Create(book)
	if err != nil {
		b.Fatal(err)
	}
	z := zip.NewWriter(f)
	for i := range orderPages {
		name := fmt.Sprintf("第3章/ページ%d.PNG", (i*7919)%orderPages)
		if _, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store}); err != nil {
			b.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		b.Fatal(err)
	}
	if err := f.Close(); err != nil {
		b.Fatal(err)
	}
	ctx := b.Context()
	args := []string{book}
	b.ReportAllocs()
	for b.Loop() {
		list, err := Open(ctx, args)
		if err != nil || len(list.Paths) != orderPages || list.Paths[2].EntryPath != "第3章/ページ2.PNG" {
			b.Fatalf("got %d entries: %v", len(list.Paths), err)
		}
	}
}
