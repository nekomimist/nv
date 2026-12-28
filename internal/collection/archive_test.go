package collection

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
	"weak"

	"nv/testdata/testio"
)

// requireFixture skips the test if the given fixture file is not present.
// test_images/ is gitignored (see .gitignore), so these fixtures are
// developer-provided locally rather than checked into the repo.
func requireFixture(t *testing.T, path string) string {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("fixture %s not available: %v", path, err)
	}
	return path
}

// firstFileEntryName returns the name of the first non-directory entry in
// archivePath, in physical order.
func firstFileEntryName(t *testing.T, archivePath string) string {
	t.Helper()
	h, err := openArchiveHandle(archivePath)
	if err != nil {
		t.Fatalf("openArchiveHandle(%s): %v", archivePath, err)
	}
	defer testio.Close(t, h)

	for e := range h.Entries {
		if !e.IsDir {
			return e.Name
		}
	}
	t.Fatalf("no file entries found in %s", archivePath)
	return ""
}

func fileEntryNames(t *testing.T, archivePath string) []string {
	t.Helper()
	h, err := openArchiveHandle(archivePath)
	if err != nil {
		t.Fatalf("openArchiveHandle(%s): %v", archivePath, err)
	}
	defer testio.Close(t, h)

	var names []string
	for e := range h.Entries {
		if !e.IsDir {
			names = append(names, e.Name)
		}
	}
	return names
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("reading %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("writing %s: %v", dst, err)
	}
}

func setMTimeForTest(t *testing.T, path string, when time.Time) {
	t.Helper()
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

// TestPureArchiveHandleRoundTrip verifies Entries() ordering and that
// sequential ReadEntry calls (in the order Entries() reports) return the
// same bytes as an independent freshly-opened handle, for each supported
// archive format.
func TestPureArchiveHandleRoundTrip(t *testing.T) {
	fixtures := []struct {
		name string
		path string
	}{
		{"zip", filepath.Join("..", "..", "test_images", "test_archive.zip")},
		{"7z", filepath.Join("..", "..", "test_images", "test_archive.7z")},
		{"rar", filepath.Join("..", "..", "test_images", "test11.rar")},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			path := requireFixture(t, fx.path)

			listHandle, err := openArchiveHandle(path)
			if err != nil {
				t.Fatalf("openArchiveHandle: %v", err)
			}
			entries := slices.Collect(listHandle.Entries)
			if err := listHandle.Close(); err != nil {
				t.Fatalf("closing enumeration handle: %v", err)
			}
			if len(entries) == 0 {
				t.Fatalf("expected at least one entry in %s", path)
			}

			readHandle, err := openArchiveHandle(path)
			if err != nil {
				t.Fatalf("openArchiveHandle: %v", err)
			}
			defer testio.Close(t, readHandle)

			sawFile := false
			for _, entry := range entries {
				if entry.IsDir {
					continue
				}
				sawFile = true

				data, err := readHandle.ReadEntry(ImagePath{EntryPath: entry.Name}, 0, nil)
				if err != nil {
					t.Fatalf("ReadEntry(%q): %v", entry.Name, err)
				}
				if len(data) == 0 {
					t.Fatalf("ReadEntry(%q) returned empty data", entry.Name)
				}

				compareHandle, err := openArchiveHandle(path)
				if err != nil {
					t.Fatalf("openArchiveHandle (compare): %v", err)
				}
				want, err := compareHandle.ReadEntry(ImagePath{EntryPath: entry.Name}, 0, nil)
				testio.Close(t, compareHandle)
				if err != nil {
					t.Fatalf("compare ReadEntry(%q): %v", entry.Name, err)
				}

				if !bytes.Equal(data, want) {
					t.Fatalf("ReadEntry(%q) mismatch: got %d bytes, want %d bytes", entry.Name, len(data), len(want))
				}
			}
			if !sawFile {
				t.Fatalf("expected at least one non-directory entry in %s", path)
			}
		})
	}
}

// TestPureArchiveHandleOutOfOrder verifies that zip/7z support true random
// access on one handle, while rar reports errArchivePositionPassed when an
// earlier entry is requested after a later one.
func TestPureArchiveHandleOutOfOrder(t *testing.T) {
	cases := []struct {
		name         string
		path         string
		expectRarErr bool
	}{
		{"zip", filepath.Join("..", "..", "test_images", "test_archive.zip"), false},
		{"7z", filepath.Join("..", "..", "test_images", "test_archive.7z"), false},
		{"rar", filepath.Join("..", "..", "test_images", "test11.rar"), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := requireFixture(t, tc.path)
			names := fileEntryNames(t, path)
			if len(names) < 2 {
				t.Fatalf("need at least 2 file entries in %s, got %d", path, len(names))
			}
			earlier, later := names[0], names[len(names)-1]

			handle, err := openArchiveHandle(path)
			if err != nil {
				t.Fatalf("openArchiveHandle: %v", err)
			}
			defer testio.Close(t, handle)

			if _, err := handle.ReadEntry(ImagePath{EntryPath: later}, 0, nil); err != nil {
				t.Fatalf("ReadEntry(later=%q): %v", later, err)
			}

			_, err = handle.ReadEntry(ImagePath{EntryPath: earlier}, 0, nil)
			if tc.expectRarErr {
				if !errors.Is(err, errArchivePositionPassed) {
					t.Fatalf("ReadEntry(earlier=%q) after later: got err=%v, want errArchivePositionPassed", earlier, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadEntry(earlier=%q) after later: %v", earlier, err)
			}
		})
	}
}

// TestPureArchiveHandleCacheReuseCountsOpens exercises the whole point of
// this change: reading entries from a solid-style forward-only rar in
// increasing order should reuse a single open handle, while reading
// backward forces exactly one reopen.
func TestPureArchiveHandleCacheReuseCountsOpens(t *testing.T) {
	path := requireFixture(t, filepath.Join("..", "..", "test_images", "test11.rar"))
	names := fileEntryNames(t, path)
	if len(names) < 3 {
		t.Fatalf("need at least 3 file entries in %s, got %d", path, len(names))
	}

	before := archiveOpenCount.Load()
	cache := NewArchiveCache()
	defer cache.CloseAll()

	for _, name := range names[:3] {
		if _, err := cache.ReadEntry(path, name); err != nil {
			t.Fatalf("ReadEntry(%q): %v", name, err)
		}
	}
	if got := archiveOpenCount.Load() - before; got != 1 {
		t.Fatalf("expected exactly 1 open after 3 in-order reads, got %d", got)
	}

	// Reading an earlier entry must trigger exactly one reopen+retry.
	if _, err := cache.ReadEntry(path, names[0]); err != nil {
		t.Fatalf("ReadEntry(%q) (earlier, after reopen): %v", names[0], err)
	}
	if got := archiveOpenCount.Load() - before; got != 2 {
		t.Fatalf("expected exactly 2 opens after reading an earlier entry, got %d", got)
	}
}

// TestPureArchiveHandleCacheStaleness verifies that when the archive file
// on disk changes (different content, different mtime/size), the cache
// notices and serves fresh data instead of stale bytes from the old
// handle.
func TestPureArchiveHandleCacheStaleness(t *testing.T) {
	original := requireFixture(t, filepath.Join("..", "..", "test_images", "test_archive.zip"))
	replacement := requireFixture(t, filepath.Join("..", "..", "test_images", "test9", "04.zip"))

	originalEntry := firstFileEntryName(t, original)
	replacementEntry := firstFileEntryName(t, replacement)

	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "swap.zip")

	copyFileForTest(t, original, archivePath)
	setMTimeForTest(t, archivePath, time.Now().Add(-time.Hour))

	cache := NewArchiveCache()
	defer cache.CloseAll()

	gotFirst, err := cache.ReadEntry(archivePath, originalEntry)
	if err != nil {
		t.Fatalf("ReadEntry(%q) before swap: %v", originalEntry, err)
	}

	wantFirst, err := (func() ([]byte, error) {
		h, err := openArchiveHandle(original)
		if err != nil {
			return nil, err
		}
		defer testio.Close(t, h)
		return h.ReadEntry(ImagePath{EntryPath: originalEntry}, 0, nil)
	})()
	if err != nil {
		t.Fatalf("reading ground truth from %s: %v", original, err)
	}
	if !bytes.Equal(gotFirst, wantFirst) {
		t.Fatalf("ReadEntry before swap returned unexpected bytes")
	}

	// Overwrite the same path with a different archive, with a distinctly
	// different mtime/size so staleness detection is unambiguous.
	copyFileForTest(t, replacement, archivePath)
	setMTimeForTest(t, archivePath, time.Now())

	gotSecond, err := cache.ReadEntry(archivePath, replacementEntry)
	if err != nil {
		t.Fatalf("ReadEntry(%q) after swap: %v", replacementEntry, err)
	}

	wantSecond, err := (func() ([]byte, error) {
		h, err := openArchiveHandle(replacement)
		if err != nil {
			return nil, err
		}
		defer testio.Close(t, h)
		return h.ReadEntry(ImagePath{EntryPath: replacementEntry}, 0, nil)
	})()
	if err != nil {
		t.Fatalf("reading ground truth from %s: %v", replacement, err)
	}
	if !bytes.Equal(gotSecond, wantSecond) {
		t.Fatalf("ReadEntry after swap returned stale or incorrect bytes")
	}
}

// TestPureArchiveHandleCacheLRUBound verifies the cache never holds more
// than maxCachedArchiveHandles open handles, and that exceeding the bound
// closes the oldest one.
func TestPureArchiveHandleCacheLRUBound(t *testing.T) {
	sources := []string{
		filepath.Join("..", "..", "test_images", "test_archive.zip"),
		filepath.Join("..", "..", "test_images", "test_archive.7z"),
		filepath.Join("..", "..", "test_images", "test11.rar"),
		filepath.Join("..", "..", "test_images", "test9", "04.zip"),
	}
	for _, s := range sources {
		requireFixture(t, s)
	}

	tempDir := t.TempDir()
	var paths []string
	var entryNames []string
	for i, s := range sources {
		dst := filepath.Join(tempDir, "archive"+string(rune('0'+i))+filepath.Ext(s))
		copyFileForTest(t, s, dst)
		paths = append(paths, dst)
		entryNames = append(entryNames, firstFileEntryName(t, dst))
	}

	closedBefore := archiveCloseCount.Load()
	cache := NewArchiveCache()
	defer cache.CloseAll()

	for i, p := range paths {
		if _, err := cache.ReadEntry(p, entryNames[i]); err != nil {
			t.Fatalf("ReadEntry(%s): %v", p, err)
		}
		if got := cache.lru.Len(); got > maxCachedArchiveHandles {
			t.Fatalf("cache exceeded bound after opening archive %d: len=%d", i, got)
		}
	}

	if got := cache.lru.Len(); got != maxCachedArchiveHandles {
		t.Fatalf("expected cache to hold %d handles, got %d", maxCachedArchiveHandles, got)
	}
	if cache.lru.Contains(paths[0]) {
		t.Fatalf("expected the first archive (%s) to have been evicted", paths[0])
	}
	if got := archiveCloseCount.Load() - closedBefore; got != 1 {
		t.Fatalf("expected exactly 1 close from eviction, got %d", got)
	}
}

type checksumFailure struct{}

func (checksumFailure) Read(p []byte) (int, error) { return copy(p, "abc"), io.ErrUnexpectedEOF }

type failingEntryCloser struct {
	io.Reader
	closes int
}

func (r *failingEntryCloser) Close() error {
	r.closes++
	return io.ErrClosedPipe
}

func TestReadAndCloseEntry(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  io.Reader
		want error
	}{
		{"close failure", bytes.NewBufferString("abc"), io.ErrClosedPipe},
		{"read failure takes precedence", checksumFailure{}, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &failingEntryCloser{Reader: tc.src}
			data, err := readAndCloseEntry(r, 3, nil)
			if data != nil || !errors.Is(err, tc.want) || r.closes != 1 {
				t.Fatalf("data=%q, err=%v, closes=%d", data, err, r.closes)
			}
		})
	}
}

func TestReadSizedEntry(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    io.Reader
		size uint64
		ok   bool
	}{
		{"exact", bytes.NewBufferString("abc"), 3, true},
		{"empty", bytes.NewReader(nil), 0, true},
		{"short", bytes.NewBufferString("ab"), 3, false},
		{"extra", bytes.NewBufferString("abcd"), 3, false},
		{"error with final bytes", checksumFailure{}, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := readSizedEntry(tc.r, tc.size, nil)
			if (err == nil) != tc.ok || (tc.ok && len(data) != int(tc.size)) {
				t.Fatalf("%q: %v", data, err)
			}
		})
	}
}

func TestDuplicateMembersKeepPhysicalNumbers(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for i, name := range []string{"chapter/", "p.png", "info.txt", "p.png", "a.png"} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if _, err := w.Write([]byte{byte(i + 1)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	book := filepath.Join(t.TempDir(), "pages.zip")
	if err := os.WriteFile(book, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	paths, err := Collect([]string{book}, NaturalOrder, func(_ string, e error) { t.Fatal(e) })
	if err != nil || len(paths) != 3 || paths[1].Path != paths[2].Path {
		t.Fatalf("listing: %v, %v", paths, err)
	}
	cache := NewArchiveCache()
	defer cache.CloseAll()
	for i, number := range []int{5, 2, 4} {
		p := paths[i]
		for _, read := range []func(ImagePath, int64) ([]byte, error){cache.ReadImage, cache.BorrowImage, cache.BorrowAhead} {
			data, err := read(p, 1)
			if err != nil || p.EntryNumber != number || !bytes.Equal(data, []byte{byte(number)}) {
				t.Fatalf("%+v: got %v, %v, want entry %d", p, data, err, number)
			}
		}
	}
	stale := paths[0]
	stale.EntryNumber = 2
	if _, err := cache.ReadImage(stale, 1); err == nil {
		t.Fatal("read a different member after an archive reorder")
	}
	if data, err := cache.ReadEntry(book, "p.png"); err != nil || !bytes.Equal(data, []byte{2}) {
		t.Fatalf("name-only lookup: %v, %v", data, err)
	}
}

func TestNumberedArchiveReads(t *testing.T) {
	for _, name := range []string{"test_archive.zip", "test_archive.7z", "test11.rar", "test_solid.rar"} {
		t.Run(name, func(t *testing.T) {
			book := requireFixture(t, filepath.Join("..", "..", "test_images", name))
			paths, err := Collect([]string{book}, func([]ImagePath) {}, func(_ string, e error) { t.Fatal(e) })
			if err != nil || len(paths) == 0 {
				t.Fatalf("image listing: %v, %v", paths, err)
			}
			cache, reference := NewArchiveCache(), NewArchiveCache()
			defer cache.CloseAll()
			defer reference.CloseAll()
			for _, p := range append(paths, paths[0]) {
				got, err := cache.BorrowImage(p, 0)
				if err != nil {
					t.Fatal(err)
				}
				want, err := reference.ReadEntry(book, p.EntryPath)
				if p.EntryNumber == 0 || err != nil || !bytes.Equal(got, want) {
					t.Fatalf("numbered and named lookups disagree: %+v, %v", p, err)
				}
				if len(got) > 0 && len(got) <= maxBufferedInput {
					before := archiveOpenCount.Load()
					again, err := cache.BorrowImage(p, int64(len(got)))
					if err != nil || !bytes.Equal(again, want) || archiveOpenCount.Load() != before {
						t.Fatalf("same entry required a rewind: %+v, %v", p, err)
					}
				}
			}
		})
	}
}

func TestInputStorageGrowth(t *testing.T) {
	const page = 600 << 10
	first := inputStorage(nil, page)
	grown := inputStorage(first, page+1)
	next := inputStorage(grown, page+4096)
	if cap(first) != page || len(grown) != page+1 || len(next) != page+4096 ||
		&first[0] == &grown[0] || &grown[0] != &next[0] {
		t.Fatal("unexpected allocation for similarly sized entries")
	}
	nearLimit := make([]byte, maxBufferedInput-1024)
	if cap(inputStorage(nearLimit, maxBufferedInput-1)) != maxBufferedInput ||
		cap(inputStorage(nearLimit, maxBufferedInput+1)) != maxBufferedInput+1 {
		t.Fatal("excess capacity near the worker budget")
	}
}

func TestBorrowedInputLifetime(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "pages.zip")
	writeStoredZIP(t, book, []byte("archive"))
	member := ImagePath{ArchivePath: book, EntryPath: "page.png", EntryNumber: 1}
	local := ImagePath{Path: filepath.Join(dir, "page.png")}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(local.Path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := NewArchiveCache()
	defer c.CloseAll()
	check := func(got []byte, err error, want string) {
		t.Helper()
		if err != nil || string(got) != want || cap(got) != len(got) {
			t.Fatalf("got %q cap %d, %v, want %q", got, cap(got), err, want)
		}
	}
	write("0123456789")
	owned, err := c.ReadImage(local, 10)
	check(owned, err, "0123456789")
	b, err := c.BorrowImage(local, 10)
	check(b, err, "0123456789")
	base := &b[0]
	b, err = c.BorrowAhead(member, 10)
	check(b, err, "archive")
	if &b[0] != base {
		t.Fatal("archive did not reuse the file buffer")
	}
	if _, err := c.BorrowImage(member, 6); !errors.Is(err, ErrInputTooLarge) {
		t.Fatalf("reused archive bypassed a tighter limit: %v", err)
	}
	write("one")
	b, err = c.BorrowImage(local, 10)
	check(b, err, "one")
	if &b[0] != base || string(owned) != "0123456789" {
		t.Fatal("borrow either copied the buffer or changed an owned result")
	}
	write("two")
	b, err = c.BorrowImage(local, 10)
	check(b, err, "two")
	b, err = c.BorrowImage(member, 10)
	check(b, err, "archive")
	if &b[0] != base {
		t.Fatal("short reads lost capacity")
	}
	c.CloseAll()
	if c.input.data != nil || c.input.path != (ImagePath{}) {
		t.Fatal("input buffer survived a cache flush")
	}
}

func TestPreserveInput(t *testing.T) {
	dir := t.TempDir()
	first := ImagePath{Path: filepath.Join(dir, "first.png")}
	if err := os.WriteFile(first.Path, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	book := filepath.Join(dir, "pages.zip")
	writeStoredZIP(t, book, []byte("archive"))
	second := ImagePath{ArchivePath: book, EntryPath: "page.png", EntryNumber: 1}
	c := NewArchiveCache()
	defer c.CloseAll()
	var backing [2]*byte
	for i := range 3 {
		left, err := c.BorrowImage(first, 10)
		if err != nil {
			t.Fatal(err)
		}
		c.PreserveInput()
		right, err := c.BorrowAhead(second, 10)
		if err != nil || string(left) != "0123456789" || string(right) != "archive" {
			t.Fatalf("borrowed pair %q %q, %v", left, right, err)
		}
		pair := [2]*byte{&left[0], &right[0]}
		// The 7-byte archive buffer grows on the second iteration.
		if pair[0] == pair[1] || i > 0 && pair[1] != backing[0] || i > 1 && pair[0] != backing[1] {
			t.Fatal("unexpected reuse across reads")
		}
		backing = pair
	}
	c.input.keep(make([]byte, maxBufferedInput), second, FileVersion{})
	if c.input.spare != nil || cap(c.input.data) != maxBufferedInput || c.input.extra == (weak.Pointer[[]byte]{}) {
		t.Fatal("spare exceeded the worker budget")
	}
	c.PreserveInput()
	c.CloseAll()
	if c.input.spare != nil || c.input.extra != (weak.Pointer[[]byte]{}) {
		t.Fatal("spare survived a cache flush")
	}
}

func TestPreserveInputReclaimsCapacity(t *testing.T) {
	c := NewArchiveCache()
	defer c.CloseAll()
	path := ImagePath{Path: filepath.Join(t.TempDir(), "new.png")}
	if err := os.WriteFile(path.Path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	// Keep the slice header live in the test so the spare survives until
	// take. The worker itself keeps only a weak reference.
	spare := []byte("stale")
	first := []byte("first")
	c.input.data = first
	c.input.extra = weak.Make(&spare)
	c.PreserveInput()
	got, err := c.BorrowImage(path, 3)
	if err != nil || string(got) != "new" || string(first) != "first" ||
		&got[0] != &spare[0] || cap(got) != 3 || c.input.extra.Value() != nil {
		t.Fatalf("recovered buffer %q, first %q: %v", got, first, err)
	}
	c.PreserveInput()
	next, err := c.BorrowImage(path, 3)
	if err != nil || &next[0] != &first[0] || &next[0] == &got[0] {
		t.Fatalf("reused a live borrow: %v", err)
	}
	runtime.KeepAlive(&spare)
}

func TestBorrowedInputBoundAndFailedRead(t *testing.T) {
	var b inputBuffer
	key := ImagePath{ArchivePath: "book.zip", EntryPath: "page.png"}
	b.keep([]byte("old"), key, FileVersion{})
	if _, err := readSizedEntry(checksumFailure{}, 3, b.take()); err == nil || b.path == key {
		t.Fatal("partially overwritten input can be reused")
	}
	large := make([]byte, maxBufferedInput+1)
	if got := b.keep(large, key, FileVersion{}); len(got) != len(large) || b.path == key || cap(b.data) > maxBufferedInput {
		t.Fatal("retained oversized input")
	}
}

func TestReadAhead(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "p.png")
	if err := os.WriteFile(f, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "p.png", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pages.ZIP")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	c := NewArchiveCache()
	defer c.CloseAll()
	for _, page := range []ImagePath{{Path: f}, {ArchivePath: path, EntryPath: "p.png"}} {
		if _, err := c.BorrowAhead(page, 3); err == nil {
			t.Fatal("read an oversized input")
		}
		if data, err := c.BorrowAhead(page, 4); err != nil || string(data) != "data" {
			t.Fatalf("got %q %v", data, err)
		}
	}
	for _, path := range []ImagePath{{ArchivePath: path, EntryPath: "absent"}, {ArchivePath: "huge.rar"}, {ArchivePath: "huge.7z"}} {
		if _, err := c.BorrowAhead(path, 10); err == nil {
			t.Fatal("read an invalid entry")
		}
	}
}

func TestInputLimit(t *testing.T) {
	r := bytes.NewBufferString("abcdefgh")
	if _, err := readStream(r, 3); !errors.Is(err, ErrInputTooLarge) || r.Len() != 4 {
		t.Fatalf("stream exceeded limit plus sentinel, remaining %d, err %v", r.Len(), err)
	}
	if data, err := readStream(r, 4); err != nil || string(data) != "efgh" {
		t.Fatalf("exact boundary: %q %v", data, err)
	}
	if err := checkInputSize(^uint64(0), 1<<20); !errors.Is(err, ErrInputTooLarge) {
		t.Fatal("large unsigned header bypassed the signed limit")
	}
	f := filepath.Join(t.TempDir(), "image")
	if err := os.WriteFile(f, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	c := NewArchiveCache()
	defer c.CloseAll()
	if _, err := c.ReadImage(ImagePath{Path: f}, 3); !errors.Is(err, ErrInputTooLarge) {
		t.Fatal(err)
	}
	if data, err := c.ReadImage(ImagePath{Path: f}, 4); err != nil || string(data) != "file" {
		t.Fatal(data, err)
	}
}

func TestArchiveLimitAndRetry(t *testing.T) {
	for _, name := range []string{"test_archive.zip", "test_archive.7z", "test11.rar"} {
		t.Run(name, func(t *testing.T) {
			file := requireFixture(t, filepath.Join("..", "..", "test_images", name))
			path := ImagePath{ArchivePath: file, EntryPath: firstFileEntryName(t, file)}
			c := NewArchiveCache()
			defer c.CloseAll()
			if _, err := c.ReadImage(path, 1); !errors.Is(err, ErrInputTooLarge) {
				t.Fatal(err)
			}
			got, err := c.ReadImage(path, 0)
			if err != nil || len(got) == 0 {
				t.Fatalf("retry failed: %v", err)
			}
			if exact, err := c.ReadImage(path, int64(len(got))); err != nil || !bytes.Equal(got, exact) {
				t.Fatalf("exact boundary failed: %v", err)
			}
		})
	}
}
