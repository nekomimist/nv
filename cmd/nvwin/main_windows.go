//go:build windows && cgo && native_decode

// Command nvwin is the experimental, event-driven Windows frontend.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"nv/internal/collection"
	"nv/internal/viewer"
)

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := run(os.Args[1:]); err != nil {
		showError(err)
	}
}

func run(args []string) error {
	var skipped error
	paths, err := collection.Collect(args, collection.NaturalOrder, func(path string, err error) { skipped = fmt.Errorf("%s: %w", path, err) })
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		if skipped != nil {
			return skipped
		}
		return fmt.Errorf("Open an image, folder or ZIP, RAR or 7z archive with NV")
	}
	index := 0
	if len(args) == 1 && len(paths) == 1 && paths[0].ArchivePath == "" && collection.IsImage(args[0]) {
		siblings, err := collection.Siblings(args[0], collection.NaturalOrder)
		if err == nil {
			for i, p := range siblings {
				if strings.EqualFold(p.Path, filepath.Clean(args[0])) {
					paths, index = siblings, i
					break
				}
			}
		}
	}
	w, err := openWindow(false)
	if err != nil {
		return err
	}
	defer w.close()
	session := viewer.NewSession(w, paths, index)
	defer session.Close()
	w.run(session)
	return nil
}
