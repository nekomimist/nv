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

type launchOptions struct {
	viewer.Options
	fastScale bool
}

func parseOptions(args []string) (launchOptions, []string, error) {
	options := launchOptions{Options: viewer.DefaultOptions()}
	flags := flag.NewFlagSet("nv-win32", flag.ContinueOnError)
	var usage strings.Builder
	flags.SetOutput(&usage)
	cache := flags.Int64("cache-mib", options.CacheBytes>>20, "memory for decoded pages in MiB")
	input := flags.Int64("max-input-mib", options.MaxInputBytes>>20, "maximum file or extracted entry size in MiB")
	pixels := flags.Int64("max-image-mib", options.MaxRGBABytes>>20, "maximum RGBA size per decoded page in MiB")
	flags.BoolVar(&options.Preload, "preload", options.Preload, "preload the next view while reading")
	flags.BoolVar(&options.fastScale, "fast-scale", false, "use the lightweight downscaling filter")
	flags.BoolVar(&options.FastJPEG, "fast-jpeg", false, "use faster, less filtered WIC JPEG reduction")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return options, nil, fmt.Errorf("%s", usage.String())
		}
		return options, nil, err
	}
	for _, mib := range []int64{*cache, *input, *pixels} {
		if mib < 0 || mib > math.MaxInt64>>20 {
			return options, nil, fmt.Errorf("invalid memory limit: %d MiB", mib)
		}
	}
	options.CacheBytes = *cache << 20
	options.MaxInputBytes = *input << 20
	options.MaxRGBABytes = *pixels << 20
	return options, flags.Args(), nil
}

func run(args []string) error {
	options, args, err := parseOptions(args)
	if err != nil {
		return err
	}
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
	w.setFastScale(options.fastScale)
	session := viewer.NewSessionWithOptions(w, paths, index, options.Options)
	defer session.Close()
	w.run(session)
	return nil
}
