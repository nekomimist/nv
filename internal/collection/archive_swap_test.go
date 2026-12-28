package collection

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeStoredZIP(t testing.TB, path string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "page.png", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveRenameAndReplace(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "本.zip")
	other := filepath.Join(dir, "next.zip")
	when := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeStoredZIP(t, book, []byte("old"))
	writeStoredZIP(t, other, []byte("new"))
	setMTimeForTest(t, book, when)
	setMTimeForTest(t, other, when)
	cache := NewArchiveCache()
	defer cache.CloseAll()
	check := func(want string) {
		t.Helper()
		data, err := cache.ReadEntry(book, "page.png")
		if err != nil || string(data) != want {
			t.Fatalf("got %q, %v, want %q", data, err, want)
		}
		data, err = cache.BorrowImage(ImagePath{ArchivePath: book, EntryPath: "page.png"}, 3)
		if err != nil || string(data) != want {
			t.Fatalf("borrowed %q, %v, want %q", data, err, want)
		}
	}
	check("old")
	if err := os.Rename(book, filepath.Join(dir, "previous.zip")); err != nil {
		t.Fatalf("renaming an open archive: %v", err)
	}
	if err := os.Rename(other, book); err != nil {
		t.Fatal(err)
	}
	check("new")
}

func TestArchiveLongPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 120), strings.Repeat("b", 120))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	book := filepath.Join(dir, "本.zip")
	writeStoredZIP(t, book, []byte("test"))
	cache := NewArchiveCache()
	defer cache.CloseAll()
	if data, err := cache.ReadEntry(book, "page.png"); err != nil || string(data) != "test" {
		t.Fatalf("long path: %q, %v", data, err)
	}
}

func TestArchiveRenameWhileReading(t *testing.T) {
	for _, name := range []string{"test_archive.zip", "test_archive.7z", "test11.rar"} {
		t.Run(name, func(t *testing.T) {
			fixture := requireFixture(t, filepath.Join("..", "..", "test_images", name))
			path := filepath.Join(t.TempDir(), name)
			copyFileForTest(t, fixture, path)
			entry := firstFileEntryName(t, path)
			cache := NewArchiveCache()
			defer cache.CloseAll()
			if _, err := cache.ReadEntry(path, entry); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatalf("could not move a cached book: %v", err)
			}
			if _, err := cache.ReadEntry(path, entry); !os.IsNotExist(err) || cache.lru.Contains(path) {
				t.Fatalf("missing path retained its old handle, err=%v", err)
			}
		})
	}
}

func BenchmarkArchiveCacheRead(b *testing.B) {
	book := filepath.Join(b.TempDir(), "本.zip")
	writeStoredZIP(b, book, make([]byte, 4096))
	cache := NewArchiveCache()
	defer cache.CloseAll()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := cache.ReadEntry(book, "page.png"); err != nil {
			b.Fatal(err)
		}
	}
}
