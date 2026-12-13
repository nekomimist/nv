package collection

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Five six-byte payloads, page-1 through page-5. Created with 7z a -ms=on
// -md=4k -mtc=off -mta=off -mtm=off tiny.7z *.jpg. No external tools needed.
const solid7Z = "N3q8ryccAATetuA1fAAAAAAAAAAhAAAAAAAAAFMa1NjgAB0AE10AOBhJKsNZg/2Q3AmoMN3ngkHxNAAAAIEzB64Pz7XvEA/r6py/Nj3+fpyE9mULVqvopHlCLHfQBxo+VPdVZ21ll0LHNn+5/4PA343CWSkE3VUdZ+XDacwCVOYDW96a0p+wdI3/e7sW5OCdh3t2C2DVuoZ2ZZoAFwYbAQlhAAcLAQABIwMBAQVdABAAAAyAlgoB1NISCAAA"

func tinyBook(t *testing.T, ext, contents string) string {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(contents)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pages"+ext)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSevenZipForwardCursor(t *testing.T) {
	book := tinyBook(t, ".7z", solid7Z)
	handle, err := openArchiveHandle(book)
	if err != nil {
		t.Fatal(err)
	}
	defer closeInput(handle)
	h := handle.(*sevenZipArchiveHandle)
	for _, step := range []struct {
		page         int
		named, reset bool
		cursor       int
	}{{1, false, false, 1}, {3, false, false, 3}, {2, false, true, 2}, {1, true, true, 1}, {5, true, false, 0}, {2, false, false, 2}} {
		before := h.files[0]
		path := ImagePath{EntryPath: fmt.Sprintf("%d.jpg", step.page)}
		if !step.named {
			path.EntryNumber = step.page
		}
		data, err := h.ReadEntry(path, 6, nil)
		if err != nil || string(data) != fmt.Sprintf("page-%d", step.page) || (h.files[0] != before) != step.reset || h.cursor != step.cursor {
			t.Fatalf("step %+v, cursor %d, reset %t, data %q, err=%v", step, h.cursor, h.files[0] != before, data, err)
		}
	}
}

// Same payloads packed with Rar a -s -m1 -md128k -ma5 tiny.rar *.jpg.
const solidRAR = "UmFyIRoHAQAgtvoRCgEFBgQFAQGAgAD6Hlt6IgIDC5sABIYAgAE7bquHgAEABTEuanBnCgMCOZK21emK3QHAghg0Mz+UAyEVwvkQXCqaw/gNiFprjQ+XxIAzBZfsIgIDC4UABIYAgAGBP6IewAEABTIuanBnCgMCOZK21emK3QFAGAItAKwEdOciAgMLhQAEhgCAARcPpWnAAQAFMy5qcGcKAwI5krbV6YrdAUEZAj7AcQDd1CICAwuFAASGAIABtJrB98ABAAU0LmpwZwoDAjmSttXpit0BQRkCBwDuAT7fIgIDC4UABIYAgAEiqsaAwAEABTUuanBnCgMCOZK21emK3QFBGQIfQB13VlEDBQQA"

func TestBorrowSolidMembers(t *testing.T) {
	for _, tc := range []struct{ ext, book string }{{".7z", solid7Z}, {".rar", solidRAR}} {
		t.Run(tc.ext, func(t *testing.T) {
			name := tinyBook(t, tc.ext, tc.book)
			cache := NewArchiveCache()
			defer cache.CloseAll()
			member := func(n int) ImagePath {
				return ImagePath{ArchivePath: name, EntryNumber: n, EntryPath: fmt.Sprintf("%d.jpg", n)}
			}
			read := func(n int) []byte {
				t.Helper()
				data, err := cache.BorrowImage(member(n), 6)
				if err != nil || string(data) != fmt.Sprintf("page-%d", n) || cap(data) != 6 {
					t.Fatalf("page %d: %q cap %d, %v", n, data, cap(data), err)
				}
				return data
			}
			read(1)
			read(5)
			if len(cache.input.earlier) != 0 {
				t.Fatal("captured extra data when reading forwards")
			}
			read(4)
			if len(cache.input.earlier) != 3 {
				t.Fatalf("expected three preceding pages, got %d", len(cache.input.earlier))
			}
			before := archiveOpenCount.Load()
			for _, n := range []int{2, 3, 1, 4} {
				got := read(n)
				if n < 4 && (len(cache.input.earlier) < n || &got[0] != &cache.input.earlier[n-1].data[0]) {
					t.Fatalf("entry %d was read twice", n)
				}
			}
			if _, err := cache.BorrowImage(member(3), 5); !errors.Is(err, ErrInputTooLarge) || archiveOpenCount.Load() != before {
				t.Fatalf("unexpected rewind or ignored input limit: %v", err)
			}
			other := member(2)
			other.EntryPath = "1.jpg"
			if _, ok := cache.input.lookup(other); ok {
				t.Fatal("used a mismatched name")
			}
			other.EntryNumber = 0
			if _, ok := cache.input.lookup(other); ok {
				t.Fatal("used a numbered member for an ambiguous name")
			}
			owned, err := cache.ReadImage(member(1), 0)
			if err != nil || string(owned) != "page-1" {
				t.Fatalf("owned read %q: %v", owned, err)
			}
			owned[0] = 'X'
			left := read(1)
			cache.PreserveInput()
			read(5)
			if string(left) != "page-1" || cache.input.earlier != nil {
				t.Fatal("preserved input overwritten or stale data retained")
			}
			read(4)
			if err := os.Rename(name, name+".old"); err != nil {
				t.Fatal(err)
			}
			copyFileForTest(t, name+".old", name)
			read(3)
			if cache.input.earlier != nil {
				t.Fatal("borrowed input from a replaced file")
			}
			read(2)
			if _, err := cache.BorrowImage(other, 4); !errors.Is(err, ErrInputTooLarge) || cache.input.earlier != nil {
				t.Fatalf("failed read retained earlier pages: %v", err)
			}
		})
	}
}

func TestEarlierPageBudget(t *testing.T) {
	p := earlierPages{free: 18}
	if p.accept(0, "1.jpg", 6, 0) || p.accept(maxEarlierPages+1, "1.jpg", 1, 0) || p.accept(2, "1.jpg", 10, 0) ||
		p.accept(1, "1.jpg", 6, 5) || p.accept(1, "1.txt", 6, 0) || p.accept(1, "1.jpg", 0, 0) {
		t.Fatal("accepted ineligible page")
	}
	for i := 1; i <= 3; i++ {
		if !p.accept(4-i, "1.jpg", 6, 6) {
			t.Fatalf("page %d should fit", i)
		}
		p.add(i, "1.jpg", make([]byte, 5, 6))
	}
	if p.free != 0 {
		t.Fatalf("remaining room %d", p.free)
	}
	p.add(4, "1.jpg", make([]byte, 1))
	got := p.fit(11)
	if len(got) != 1 || got[0].number != 3 || p.pages[0].data != nil || p.pages[1].data != nil {
		t.Fatal("larger primary buffer did not evict distant pages")
	}
}

func TestSolidRARHint(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(solidRAR)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 23; i++ {
		if rarSolid(data[:i]) {
			t.Fatalf("truncated main header accepted at %d", i)
		}
	}
	if !rarSolid(data) {
		t.Fatal("solid RAR5 missed")
	}
	for _, test := range []struct {
		idx   int
		value byte
	}{{0, 0}, {6, 2}, {7, 1}, {12, 0x81}, {12, 3}, {13, 2}, {14, 2}, {15, 0xff}, {16, 0}, {16, 5}} {
		copyHeader := append([]byte(nil), data[:64]...)
		copyHeader[test.idx] = test.value
		if rarSolid(copyHeader) {
			t.Fatalf("accepted unsupported main header %+v", test)
		}
	}
	old := []byte("Rar!\x1a\x07\x00\x00\x00\x73\x08\x00\x0d\x00\x00\x00\x00\x00\x00\x00")
	if rarSolid(old[:19]) || !rarSolid(old) {
		t.Fatal("solid RAR4 missed")
	}
	old[10] = 0
	if rarSolid(old) {
		t.Fatal("plain RAR4 accepted")
	}
}
