//go:build windows && cgo && native_decode

// Command nvwin is the experimental, event-driven Windows frontend.
package main

import (
	"flag"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"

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
	fastScale, partialUpload bool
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
	flags.BoolVar(&options.partialUpload, "partial-upload", true, "keep large zoomed pages in RAM and upload the visible region")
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
	w, err := openWindow(false)
	if err != nil {
		return err
	}
	defer w.close()
	w.partialUpload = options.partialUpload
	w.setFastScale(options.fastScale)
	session := viewer.NewSessionWithOptions(w, nil, 0, options.Options)
	defer session.Close()
	if len(args) == 0 {
		w.Title("NV  —  Drop images, folders or archives here")
	} else {
		session.Open(args)
	}
	w.run(session)
	return nil
}
