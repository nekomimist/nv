package collection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOpenSelection(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	second, tenth := write("2.png"), write("10.png")
	other, broken := write("notes.txt"), write("bad.zip")
	book := filepath.Join(dir, "book.zip")
	writeStoredZIP(t, book, []byte("image"))
	subdir := filepath.Join(dir, "sample.jpg")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	inside := write(filepath.Join("sample.jpg", "11.png"))
	for _, tc := range []struct {
		args  []string
		names []string
		index int
	}{
		{[]string{tenth}, []string{second, tenth}, 1},
		{[]string{dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + "10.png"}, []string{second, tenth}, 1},
		{[]string{tenth, second}, []string{tenth, second}, 0},
		{[]string{subdir}, []string{inside}, 0},
		{[]string{book}, []string{book + ":page.png"}, 0},
		{[]string{dir}, []string{second, tenth, book + ":page.png", inside}, 0},
		{[]string{broken, second}, []string{second}, 0},
	} {
		got, err := Open(t.Context(), tc.args)
		var names []string
		for _, p := range got.Paths {
			names = append(names, p.Path)
		}
		if err != nil || !slices.Equal(names, tc.names) || got.Index != tc.index {
			t.Errorf("Open(%v) = %v at %d, %v", tc.args, names, got.Index, err)
		}
	}
	for _, arg := range []string{broken, other, t.TempDir(), filepath.Join(dir, "missing.jpg")} {
		if _, err := Open(t.Context(), []string{arg}); err == nil {
			t.Errorf("accepted %s", arg)
		}
	}
}

func TestOpenCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.zip"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	skipped := 0
	got, err := collect(ctx, []string{dir, dir}, func([]ImagePath) {
		t.Fatal("sorted a cancelled collection")
	}, func(string, error) {
		skipped++
		cancel()
	})
	if len(got) != 0 || skipped != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %d entries, skipped %d, %v", len(got), skipped, err)
	}
	if _, err := Open(ctx, []string{"missing.jpg"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled open touched the filesystem: %v", err)
	}
}

func TestSiblingIndexPrefersExactCase(t *testing.T) {
	paths := []ImagePath{{Path: "ITEM.PNG"}, {Path: "item.png"}}
	if got := SiblingIndex(paths, "item.png"); got != 1 {
		t.Fatalf("selected %d", got)
	}
}

func TestOpenOrderPerInput(t *testing.T) {
	var args []string
	for range 2 {
		dir := t.TempDir()
		for _, name := range []string{"10.png", "2.png"} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		args = append(args, dir)
	}
	s, err := OpenOrdered(t.Context(), args, Simple)
	if err != nil || len(s.Paths) != 4 || s.Paths[0].Path != filepath.Join(args[0], "10.png") || s.Paths[2].Path != filepath.Join(args[1], "10.png") {
		t.Fatalf("%v %v", s, err)
	}
	s, err = OpenOrdered(t.Context(), []string{filepath.Join(args[1], "2.png")}, Simple)
	if err != nil || len(s.Paths) != 2 || s.Index != 1 {
		t.Fatalf("single %v %v", s, err)
	}
}
