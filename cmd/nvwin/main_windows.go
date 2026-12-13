//go:build windows && cgo && native_decode

// Command nvwin is the event-driven Windows frontend.
package main

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"

	"nv/internal/launch"
	"nv/internal/viewer"
)

var version, buildDate = "dev", "unknown"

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
	singleInstance           bool
	profile                  profile
	debug                    bool
	logPath, message         string
}

func parseOptions(args []string) (launchOptions, []string, error) {
	options := launchOptions{Options: viewer.DefaultOptions()}
	flags := flag.NewFlagSet("nv", flag.ContinueOnError)
	var usage strings.Builder
	flags.SetOutput(&usage)
	var configPath string
	flags.StringVar(&configPath, "c", "", "load and save this JSON configuration")
	flags.StringVar(&options.logPath, "log-file", "", "append diagnostic logs to this file")
	flags.BoolVar(&options.debug, "d", false, "log page titles and runtime details")
	showVersion := flags.Bool("version", false, "show version information")
	cache := flags.Int64("cache-mib", options.CacheBytes>>20, "memory for decoded pages in MiB")
	input := flags.Int64("max-input-mib", options.MaxInputBytes>>20, "maximum file or extracted entry size in MiB")
	pixels := flags.Int64("max-image-mib", options.MaxRGBABytes>>20, "maximum RGBA size per decoded page in MiB")
	flags.BoolVar(&options.Preload, "preload", options.Preload, "preload the next view while reading")
	flags.BoolVar(&options.partialUpload, "partial-upload", true, "keep large zoomed pages in RAM and upload the visible region")
	flags.BoolVar(&options.singleInstance, "single-instance", true, "reuse the window for this configuration in this Windows session")
	flags.BoolVar(&options.fastScale, "fast-scale", false, "use the lightweight downscaling filter")
	flags.BoolVar(&options.FastJPEG, "fast-jpeg", false, "use faster, less filtered WIC JPEG reduction")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			options.message = usage.String()
			return options, nil, nil
		}
		return options, nil, err
	}
	if *showVersion {
		options.message = fmt.Sprintf("nv version v%s (built on %s, windows/%s)", version, buildDate, runtime.GOARCH)
		return options, nil, nil
	}
	for _, mib := range []int64{*cache, *input, *pixels} {
		if mib < 0 || mib > math.MaxInt64>>20 {
			return options, nil, fmt.Errorf("invalid memory limit: %d MiB", mib)
		}
	}
	p, err := loadProfile(configPath)
	if err != nil {
		return options, nil, err
	}
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "cache-mib":
			p.active.CacheMiB = *cache
		case "fast-scale":
			p.active.FastScale = options.fastScale
		case "preload":
			p.active.PreloadEnabled = options.Preload
		}
	})
	p.initial = p.active
	options.profile = p
	applyPreferences(&options.Options, p.active)
	options.fastScale = p.active.FastScale
	options.MaxInputBytes = *input << 20
	options.MaxRGBABytes = *pixels << 20
	return options, flags.Args(), nil
}

func run(args []string) (runErr error) {
	options, args, err := parseOptions(args)
	if err != nil {
		return err
	}
	if options.message != "" {
		if _, err := fmt.Fprintln(os.Stdout, options.message); err != nil {
			showMessage(options.message)
		}
		return nil
	}
	logger, logFile, err := options.logger()
	if err != nil {
		return err
	}
	if logFile != nil {
		defer func() {
			if err := logFile.Close(); err != nil && runErr == nil {
				runErr = fmt.Errorf("close log: %w", err)
			}
		}()
	}
	logger.Info("starting NV", "version", version, "arch", runtime.GOARCH, "inputs", len(args))
	logger.Debug("configuration", "path", options.profile.path, "cache_mib", options.CacheBytes>>20, "preload", options.Preload, "fast_scale", options.fastScale)
	for _, warning := range options.profile.warnings {
		logger.Warn(warning)
	}
	var inbox *launch.Inbox
	var manager *launch.Manager
	if options.singleInstance {
		identity, err := instanceIdentity()
		if err != nil {
			return err
		}
		inbox = &launch.Inbox{}
		manager = launch.New(options.profile.endpoint(identity), func(event string, err error) { logger.Warn(event, "error", err) })
		primary, err := manager.AcquireOrForward(args, inbox.Handle)
		if err != nil || !primary {
			return err
		}
	}
	closeListener := func() error {
		if manager == nil {
			return nil
		}
		inbox.Close()
		if err := manager.Close(); err != nil {
			return fmt.Errorf("close single-instance listener: %w", err)
		}
		return nil
	}
	w, err := openWithProfile(true, options.profile)
	if err != nil {
		return errors.Join(err, closeListener())
	}
	defer w.close()
	w.log = logger
	c := w.profile.active
	w.resize(c.WindowWidth, c.WindowHeight)
	w.show(c.Fullscreen)
	w.partialUpload = options.partialUpload
	w.setFastScale(options.fastScale)
	session := viewer.NewSessionWithOptions(w, nil, 0, options.Options)
	defer session.Close()
	if inbox != nil {
		w.attach(inbox)
	}
	if len(args) == 0 {
		w.Title("NV  —  Drop images, folders or archives here")
	} else {
		session.Open(args)
	}
	if len(w.profile.warnings) > 0 {
		w.warn(strings.Join(w.profile.warnings, "\n"))
	}
	w.run(session)
	// Stop accepting launches as soon as the message loop ends. Saving
	// settings and draining a large decode can take much longer.
	closeErr := closeListener()
	logger.Info("closing NV")
	if w.profile.invalid {
		return closeErr
	}
	return errors.Join(closeErr, w.profile.save(w.currentSettings()))
}

func instanceIdentity() (string, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("identify Windows user: %w", err)
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return "", fmt.Errorf("identify desktop session: %w", err)
	}
	// A NUL cannot occur in a regular viewer configuration path. Keep
	// independent desktops and elevated viewers in separate instances.
	return fmt.Sprintf("nv-win32\x00%s\x00%d\x00%t", user.User.Sid.String(), session, token.IsElevated()), nil
}
