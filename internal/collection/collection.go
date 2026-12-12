// Package collection enumerates viewer inputs independently of the window system.
package collection

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/maruel/natural"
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
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".zip", ".rar", ".7z":
		return true
	default:
		return false
	}
}

func IsImage(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".jxl", ".webp", ".bmp", ".gif":
		return true
	default:
		return false
	}
}

func NaturalOrder(paths []ImagePath) {
	sort.Slice(paths, func(i, j int) bool {
		if paths[i].Path == paths[j].Path {
			return paths[i].EntryNumber < paths[j].EntryNumber
		}
		return natural.Less(paths[i].Path, paths[j].Path)
	})
}

// Siblings lists only regular images alongside a single opened file.
func Siblings(path string, order func([]ImagePath)) ([]ImagePath, error) {
	return siblings(context.Background(), path, order)
}

func siblings(ctx context.Context, path string, order func([]ImagePath)) ([]ImagePath, error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []ImagePath
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() && IsImage(entry.Name()) {
			paths = append(paths, ImagePath{Path: filepath.Join(dir, entry.Name())})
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
			defer h.Close()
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
					paths = append(paths, ImagePath{Path: path + ":" + e.Name, ArchivePath: path, EntryPath: e.Name, EntryNumber: number})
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
