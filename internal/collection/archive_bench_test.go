package collection

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"nv/testdata/testio"
)

// Alternate entries so the borrowed variant must actually read each page.
// Use stored bytes to isolate the buffer from compression and pixel decode.
func BenchmarkImageInput(b *testing.B) {
	dir := b.TempDir()
	book := filepath.Join(dir, "pages.zip")
	f, err := os.Create(book)
	if err != nil {
		b.Fatal(err)
	}
	defer testio.Close(b, f)
	z := zip.NewWriter(f)
	var disk, archive [2]ImagePath
	data := make([]byte, 2<<20)
	for i := range disk {
		data[0] = byte(i)
		name := fmt.Sprintf("%d.jpg", i)
		disk[i] = ImagePath{Path: filepath.Join(dir, name)}
		archive[i] = ImagePath{ArchivePath: book, EntryPath: name, EntryNumber: i + 1}
		if err := os.WriteFile(disk[i].Path, data, 0600); err != nil {
			b.Fatal(err)
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			b.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		paths [2]ImagePath
	}{{"file", disk}, {"ZIP", archive}} {
		for _, mode := range []string{"owned", "borrowed"} {
			b.Run(tc.name+"/"+mode, func(b *testing.B) {
				cache := NewArchiveCache()
				defer cache.CloseAll()
				read := cache.ReadImage
				if mode == "borrowed" {
					read = cache.BorrowImage
				}
				if _, err := read(tc.paths[1], 0); err != nil {
					b.Fatal(err)
				}
				i := 0
				b.ReportAllocs()
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					buf, err := read(tc.paths[i], 0)
					if err != nil || len(buf) != len(data) || buf[0] != byte(i) {
						b.Fatalf("entry %d: %d bytes, %v", i, len(buf), err)
					}
					i = 1 - i
				}
			})
		}
	}
}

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
