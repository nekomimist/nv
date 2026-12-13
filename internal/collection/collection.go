// Package collection enumerates viewer inputs independently of the window system.
package collection

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type ImagePath struct {
	Path        string // Local file path or archive:entry format
	ArchivePath string // Empty for regular files, path to archive for entries
	EntryPath   string // Empty for regular files, path within archive for entries
	EntryNumber int    // One-based position in the archive, zero for a name-only lookup
}

// PreloadCandidate avoids speculative reads of unsupported formats and
// archives with sequential extraction. The decoder must still check the
// signature and dimensions of the bytes it receives.
func (p ImagePath) PreloadCandidate() bool {
	if p.ArchivePath != "" && !strings.EqualFold(filepath.Ext(p.ArchivePath), ".zip") {
		return false
	}
	ext := filepath.Ext(p.Path)
	return strings.EqualFold(ext, ".jpg") || strings.EqualFold(ext, ".jpeg") ||
		strings.EqualFold(ext, ".png") || strings.EqualFold(ext, ".webp")
}

func IsArchive(path string) bool {
	ext := filepath.Ext(path)
	return strings.EqualFold(ext, ".zip") || strings.EqualFold(ext, ".rar") || strings.EqualFold(ext, ".7z")
}

func IsImage(path string) bool {
	ext := filepath.Ext(path)
	switch len(ext) {
	case 4:
		return strings.EqualFold(ext, ".png") || strings.EqualFold(ext, ".jpg") ||
			strings.EqualFold(ext, ".jxl") || strings.EqualFold(ext, ".bmp") ||
			strings.EqualFold(ext, ".gif")
	case 5:
		return strings.EqualFold(ext, ".jpeg") || strings.EqualFold(ext, ".webp")
	}
	return false
}

// Siblings lists only regular images alongside a single opened file.
// The caller orders the result once, after filtering the directory.
func Siblings(path string, order func([]ImagePath)) ([]ImagePath, error) {
	return siblings(context.Background(), path, order)
}

// ReadDir returns a single name without separators or dot entries.
// Split the cleaned launch path once to preserve the separator (or
// drive-relative "C:" prefix) without rejoining every sibling.
func siblingDirectory(path string) (dir, prefix string) {
	prefix, _ = filepath.Split(filepath.Clean(path))
	return filepath.Dir(path), prefix
}

// Files and directory listings are read-only. Preserve the result of
// the read or cancellation when releasing the underlying OS handle.
func closeInput(c io.Closer) { _ = c.Close() }

func siblings(ctx context.Context, path string, order func([]ImagePath)) ([]ImagePath, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, prefix := siblingDirectory(path)
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer closeInput(f)
	// os.ReadDir sorts every entry, including files the viewer will
	// ignore. Read in filesystem order with a bounded batch instead.
	var paths []ImagePath
	for {
		entries, readErr := f.ReadDir(1024)
		if readErr != nil && readErr != io.EOF {
			return nil, readErr
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() && IsImage(entry.Name()) {
				if len(paths) == 0 {
					paths = make([]ImagePath, 0, len(entries))
				}
				paths = append(paths, ImagePath{Path: prefix + entry.Name()})
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	order(paths)
	return paths, nil
}

// Collect preserves argument order. Each directory or archive is sorted independently.
func Collect(args []string, order func([]ImagePath), skipped func(string, error)) ([]ImagePath, error) {
	return collect(context.Background(), args, order, skipped)
}

func collect(ctx context.Context, args []string, order func([]ImagePath), skipped func(string, error)) ([]ImagePath, error) {
	var paths []ImagePath
	add := func(path string) {
		switch {
		case IsImage(path):
			paths = append(paths, ImagePath{Path: path})
		case IsArchive(path):
			h, err := openArchiveHandle(path)
			if err != nil {
				skipped(path, err)
				return
			}
			defer closeInput(h)
			base := len(paths)
			number := 0
			for e := range h.Entries {
				if ctx.Err() != nil {
					return
				}
				number++
				if !e.IsDir && IsImage(e.Name) {
					// Reserve only after finding an image. Bound the initial
					// guess for archives with many unrelated members.
					if len(paths) == base && h.EntryCount() >= number {
						paths = slices.Grow(paths, min(h.EntryCount()-number+1, 16384))
					}
					// The display path already contains the member name. Keep
					// its suffix instead of retaining a second string after
					// the archive directory is released.
					full := path + ":" + e.Name
					paths = append(paths, ImagePath{Path: full, ArchivePath: path, EntryPath: full[len(path)+1:], EntryNumber: number})
				}
			}
		}
	}
	for _, arg := range args {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Stat(arg)
		if err != nil {
			return nil, err
		}
		start := len(paths)
		if info.IsDir() {
			err = filepath.WalkDir(arg, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				if !entry.IsDir() {
					add(path)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		} else {
			add(arg)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		order(paths[start:])
	}
	return paths, nil
}
