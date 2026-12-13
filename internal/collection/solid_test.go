package collection

import (
	"encoding/base64"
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
