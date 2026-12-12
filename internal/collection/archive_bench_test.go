package collection

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Separate directory and lookup costs from decompression and pixel storage.
func BenchmarkZIPDirectory(b *testing.B) {
	const count = 10000
	book := filepath.Join(b.TempDir(), "pages.zip")
	f, err := os.Create(book)
	if err != nil {
		b.Fatal(err)
	}
	z := zip.NewWriter(f)
	for i := range count {
		name := fmt.Sprintf("chapter/%05d.png", i)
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
	list := func(b *testing.B) []ImagePath {
		paths, err := Collect([]string{book}, func([]ImagePath) {}, func(_ string, err error) { b.Fatal(err) })
		if err != nil || len(paths) != count {
			b.Fatalf("got %d pages: %v", len(paths), err)
		}
		return paths
	}
	b.Run("enumerate", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			list(b)
		}
	})
	b.Run("first read", func(b *testing.B) {
		path := list(b)[count-1]
		cache := NewArchiveCache()
		defer cache.CloseAll()
		b.ReportAllocs()
		for b.Loop() {
			if _, err := cache.ReadImage(path, 0); err != nil {
				b.Fatal(err)
			}
			cache.CloseAll()
		}
	})
}
