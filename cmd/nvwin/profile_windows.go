//go:build windows && cgo && native_decode

package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"nv/internal/actions"
	"nv/internal/collection"
	"nv/internal/config"
	"nv/internal/viewer"
)

// disk is the last saved configuration. initial includes one-shot CLI
// overrides. Only changes made in the viewer should reach the file.
type profile struct {
	overrides             actions.Overrides
	path                  string
	disk, initial, active config.Config
	warnings              []string
	invalid               bool
}

func loadProfile(path string) (profile, error) {
	if path == "" {
		path = config.Path()
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return profile{}, fmt.Errorf("resolve config: %w", err)
	}
	r := config.Load(path)
	return profile{path: path, overrides: r.Overrides, disk: r.Config, initial: r.Config, active: r.Config, warnings: r.Warnings, invalid: r.HasError}, nil
}

func (p *profile) save(next config.Config) error {
	disk := next
	if next.CacheMiB == p.initial.CacheMiB {
		disk.CacheMiB = p.disk.CacheMiB
	}
	if next.FastScale == p.initial.FastScale {
		disk.FastScale = p.disk.FastScale
	}
	if next.PreloadEnabled == p.initial.PreloadEnabled {
		disk.PreloadEnabled = p.disk.PreloadEnabled
	}
	if err := config.Update(p.path, p.disk, disk); err != nil {
		return fmt.Errorf("save %s: %w", p.path, err)
	}
	p.disk, p.initial, p.active = disk, next, next
	return nil
}

func applyPreferences(o *viewer.Options, c config.Config) {
	o.CacheBytes, o.CachePages = c.CacheMiB<<20, c.CacheSize
	o.Preload, o.PreloadCount = c.PreloadEnabled, c.PreloadCount
	o.Order = collection.Order(c.SortMethod)
	o.Book, o.RTL = c.BookMode, c.RightToLeft
	o.View = viewer.ViewSettings{InitialZoom: c.InitialZoomMode, AlignTop: c.FitWidthAlignTop, AlignLeft: c.FitHeightAlignLeft, AspectRatioThreshold: c.AspectRatioThreshold}
}

func (w *window) currentSettings() config.Config {
	c := w.profile.active
	if size := w.normalSize(); size.X > 0 && size.Y > 0 {
		c.WindowWidth = min(config.WindowWidthBound.Max, max(config.MinWidth, size.X))
		c.WindowHeight = min(config.WindowHeightBound.Max, max(config.MinHeight, size.Y))
	}
	c.Fullscreen = w.isFullscreen
	c.FastScale = w.fastScale
	return c
}

func (w *window) resetWindow() {
	if w.isFullscreen {
		w.fullscreen()
	}
	c := w.profile.active
	w.resize(c.DefaultWindowWidth, c.DefaultWindowHeight)
}

func (p *profile) endpoint(identity string) string {
	return identity + "\x00" + strings.ToLower(p.path)
}

func (o *launchOptions) logger() (*slog.Logger, *os.File, error) {
	dst := os.Stderr
	var file *os.File
	if o.logPath != "" {
		path, err := filepath.Abs(o.logPath)
		if err != nil {
			return nil, nil, fmt.Errorf("resolve log: %w", err)
		}
		cfg, _ := os.Stat(o.profile.path)
		log, _ := os.Stat(path)
		if strings.EqualFold(path, o.profile.path) || cfg != nil && log != nil && os.SameFile(cfg, log) {
			return nil, nil, fmt.Errorf("log file is also the configuration file: %s", path)
		}
		file, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return nil, nil, fmt.Errorf("open log: %w", err)
		}
		dst = file
	}
	level := slog.LevelInfo
	if o.debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(dst, &slog.HandlerOptions{Level: level})), file, nil
}
