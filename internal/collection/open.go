package collection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Selection is a complete listing and the initial page within it.
// The event-driven viewer publishes the two together.
type Selection struct {
	Paths []ImagePath
	Index int
}

// SingleImage reports whether the argument itself was the only image
// collected. A directory named "book.jpg" can also contain just one image.
func SingleImage(args []string, paths []ImagePath) bool {
	return len(args) == 1 && len(paths) == 1 && paths[0].ArchivePath == "" && paths[0].Path == args[0]
}

// Open lists each argument in natural order and expands a single image
// to its siblings. A newer open can interrupt a walk between entries.
func Open(ctx context.Context, args []string) (Selection, error) {
	return OpenOrdered(ctx, args, Natural)
}

// OpenOrdered preserves argument order and sorts each input independently.
func OpenOrdered(ctx context.Context, args []string, order Order) (Selection, error) {
	var skipped error
	paths, err := collect(ctx, args, order.Sort, func(path string, err error) {
		skipped = fmt.Errorf("%s: %w", path, err)
	})
	if err != nil {
		return Selection{}, err
	}
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	if len(paths) == 0 {
		if skipped != nil {
			return Selection{}, skipped
		}
		return Selection{}, errors.New("no supported images found")
	}
	page := Selection{Paths: paths}
	if !SingleImage(args, paths) {
		return page, nil
	}
	nearby, err := siblings(ctx, args[0], order.Sort)
	if ctx.Err() != nil {
		return Selection{}, ctx.Err()
	}
	// A file can be readable even when its containing directory is not.
	if err == nil {
		if i := SiblingIndex(nearby, args[0]); i >= 0 {
			return Selection{Paths: nearby, Index: i}, nil
		}
	}
	return page, nil
}

// SiblingIndex matches only regular files from a Siblings listing. Check
// file identity before accepting a case variant, including on Windows.
func SiblingIndex(paths []ImagePath, name string) int {
	name = filepath.Clean(name)
	// Prefer exact names even in a case-sensitive Windows directory.
	for i := range paths {
		if paths[i].Path == name {
			return i
		}
	}
	original, err := os.Stat(name)
	if err != nil {
		return -1
	}
	for i := range paths {
		if strings.EqualFold(paths[i].Path, name) {
			if info, err := os.Stat(paths[i].Path); err == nil && os.SameFile(info, original) {
				return i
			}
		}
	}
	return -1
}
