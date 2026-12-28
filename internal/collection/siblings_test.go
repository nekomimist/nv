package collection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSiblingListing(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"page10.JPG", "page1.jpg", "page2.PnG", "book.ZIP", "info.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.png"), 0700); err != nil {
		t.Fatal(err)
	}

	name := filepath.Join(dir, "page2.PnG")
	list, err := Siblings(name, NaturalOrder)
	if err != nil || len(list) != 3 || list[1].Path != name {
		t.Fatalf("siblings %v, %v", list, err)
	}
	dotted := dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + "page2.PnG"
	if got, err := Siblings(filepath.ToSlash(dotted), NaturalOrder); err != nil || !slices.Equal(got, list) {
		t.Fatalf("unclean launch listed %v, %v", got, err)
	}
	if got := SiblingIndex(list, dotted); got != 1 {
		t.Fatalf("unclean selected path resolved to %d", got)
	}
	upper := filepath.Join(dir, "PAGE2.PNG")
	want := -1
	if _, err := os.Stat(upper); err == nil {
		want = 1
	}
	if got := SiblingIndex(list, upper); got != want {
		t.Fatalf("case variant resolved to %d, want %d", got, want)
	}
	if want < 0 {
		// A different file with the same folded name must not match.
		if err := os.WriteFile(upper, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if got := SiblingIndex(list, upper); got != -1 {
			t.Fatalf("selected another file at %d", got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = siblings(ctx, filepath.Join(dir, "absent", "2.png"), func([]ImagePath) {
		t.Fatal("sorted a cancelled directory")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan touched directory: %v", err)
	}
}

func TestSiblingDirectory(t *testing.T) {
	for _, input := range []string{
		"1.png", "./1.png", "本/../1.png", "/1.png", "../本/1.png",
		"C:1.png", "D:/1.png", "D:/本/../1.png", `C:\本\1.png`,
		`\\server\本\1.png`, `\\?\C:\本\1.png`, `\\?\UNC\server\share\本\1.png`,
	} {
		dir, prefix := siblingDirectory(input)
		if got, want := prefix+"次.jpg", filepath.Join(dir, "次.jpg"); got != want {
			t.Errorf("sibling of %q = %q, want %q", input, got, want)
		}
	}
}

func BenchmarkSiblings(b *testing.B) {
	dir := b.TempDir()
	for i := range 1000 {
		name := fmt.Sprintf("第3章-p%d.JPG", (i*137)%1000)
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	name := filepath.Join(dir, "第3章-p2.JPG")
	b.ReportAllocs()
	for b.Loop() {
		paths, err := Siblings(name, NaturalOrder)
		if err != nil || len(paths) != 1000 || paths[2].Path != name {
			b.Fatalf("got %d paths, %v", len(paths), err)
		}
	}
}
