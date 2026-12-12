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

// Open lists each argument in natural order and expands a single image
// to its siblings. A newer open can interrupt a walk between entries.
func Open(ctx context.Context, args []string) (Selection, error) {
	var skipped error
	paths, err := collect(ctx, args, NaturalOrder, func(path string, err error) {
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
	if len(args) != 1 || len(paths) != 1 || paths[0].ArchivePath != "" || paths[0].Path != args[0] {
		return page, nil
	}
	nearby, err := siblings(ctx, args[0], NaturalOrder)
	if ctx.Err() != nil {
		return Selection{}, ctx.Err()
	}
	// A file can be readable even when its containing directory is not.
	if err == nil {
		if i := siblingIndex(nearby, filepath.Clean(args[0])); i >= 0 {
			return Selection{Paths: nearby, Index: i}, nil
		}
	}
	return page, nil
}

func siblingIndex(paths []ImagePath, name string) int {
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
