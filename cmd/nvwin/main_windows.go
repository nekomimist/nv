//go:build windows && cgo && native_decode

// Command nvwin is the experimental, event-driven Windows frontend.
package main

import (
	"flag"
	"fmt"
	"math"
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
	options := viewer.DefaultOptions()
	flags := flag.NewFlagSet("nv-win32", flag.ContinueOnError)
	var usage strings.Builder
	flags.SetOutput(&usage)
	cacheMiB := flags.Int64("cache-mib", options.CacheBytes>>20, "memory for decoded pages in MiB")
	flags.BoolVar(&options.Preload, "preload", options.Preload, "preload the next view while reading")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return fmt.Errorf("%s", usage.String())
		}
		return err
	}
	if *cacheMiB < 0 || *cacheMiB > math.MaxInt64>>20 {
		return fmt.Errorf("invalid cache budget: %d MiB", *cacheMiB)
	}
	options.CacheBytes = *cacheMiB << 20
	args = flags.Args()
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
	session := viewer.NewSessionWithOptions(w, paths, index, options)
	defer session.Close()
	w.run(session)
	return nil
}
