//go:build windows && cgo && native_decode

package main

import (
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nv/internal/buildinfo"
	"nv/internal/collection"
	"nv/internal/config"
	"nv/internal/viewer"
	"nv/testdata/testio"
)

func TestLaunchProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	p := filepath.Join(dir, "NV 本.json")
	if err := os.WriteFile(p, []byte(`{"sort_method":2,"book_mode":true,"right_to_left":true,"initial_zoom_mode":"fit_height","fit_height_align_left":true,"cache_mib":48,"cache_size":8,"preload_count":1,"preload_enabled":false,"fast_scale":true,"custom":7}`), 0600); err != nil {
		t.Fatal(err)
	}
	opt, _, err := parseOptions([]string{"-c", p})
	if err != nil || opt.Order != collection.Entry || !opt.Book || !opt.RTL || opt.Preload || opt.PreloadCount != 1 || !opt.fastScale ||
		opt.View.InitialZoom != "fit_height" || !opt.View.AlignLeft || opt.CacheBytes != 48<<20 || opt.CachePages != 8 {
		t.Fatalf("profile: %+v %v", opt, err)
	}
	defaults, _, err := parseOptions(nil)
	if err != nil || defaults.CacheBytes != viewer.DefaultCacheBytes || opt.profile.endpoint("id") == defaults.profile.endpoint("id") {
		t.Fatal("profile isolation", err)
	}
	opt, paths, err := parseOptions([]string{"-c", p, "-cache-mib=0", "-preload", "-fast-scale=false", "-d", "-log-file", filepath.Join(dir, "nv.log"), "画像.png"})
	if err != nil || !opt.Preload || opt.CacheBytes != 0 || opt.fastScale || len(paths) != 1 || !opt.debug {
		t.Fatalf("options %+v, args=%q, error=%v", opt, paths, err)
	}
	logger, file, err := opt.logger()
	if err != nil {
		t.Fatal(err)
	}
	logger.Debug("test message")
	testio.Close(t, file)
	if data, err := os.ReadFile(opt.logPath); err != nil || !strings.Contains(string(data), "test message") {
		t.Fatalf("log: %q %v", data, err)
	}
	next := opt.profile.active
	next.WindowWidth = 903
	if err := opt.profile.save(next); err != nil {
		t.Fatal(err)
	}
	saved := config.Load(p).Config
	if saved.WindowWidth != 903 || !saved.FastScale || saved.CacheMiB != 48 || saved.PreloadEnabled {
		t.Fatal("saved a command-line override", saved)
	}
	opt.logPath = p
	if _, f, err := opt.logger(); err == nil {
		testio.Close(t, f)
		t.Fatal("opened the configuration as a log")
	}
	for _, arg := range []string{"-version", "-h"} {
		if o, _, err := parseOptions([]string{arg}); err != nil || o.message == "" {
			t.Fatalf("%s: %v", arg, err)
		} else if arg == "-version" && o.message != buildinfo.Details() {
			t.Errorf("version message: %q", o.message)
		}
	}
}

func TestNormalClientSize(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	w.profile.active = config.Defaults()
	w.resize(450, 325)
	expected := image.Pt(450, 325)
	if size := w.normalSize(); size != expected {
		t.Fatalf("normal size %v, physical %v", size, w.Size())
	}
	w.fullscreen()
	if c := w.currentSettings(); !c.Fullscreen || c.WindowWidth != expected.X || c.WindowHeight != expected.Y {
		t.Fatalf("normal size lost in fullscreen: %+v", c)
	}
	w.profile.active.DefaultWindowWidth = 430
	w.profile.active.DefaultWindowHeight = 320
	w.resetWindow()
	if w.isFullscreen || w.normalSize() != image.Pt(430, 320) {
		t.Fatalf("reset: fullscreen %t, size %v", w.isFullscreen, w.normalSize())
	}
}
