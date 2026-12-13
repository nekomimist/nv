//go:build windows && cgo && native_decode

package main

import (
	"flag"
	"image"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"nv/internal/viewer"
	"nv/testdata/testbook"
	"nv/testdata/winmem"
)

var (
	soakTurns = flag.Int("soak-turns", 0, "round trips across a 41-page ZIP with zoom, pan and dialogs")
	soakDelay = flag.Duration("soak-delay", 0, "reading interval after each page becomes visible")
)

// TestWindowSoak uses the production message loop and a hidden HWND render
// target. Run in a separate process to isolate peaks. It cannot measure
// presentation latency or the visible compositor's power consumption.
func TestWindowSoak(t *testing.T) {
	if *soakTurns <= 0 {
		t.Skip("set -soak-turns to run the Windows resource trial")
	}
	paths, _ := testbook.SquarePages(t, "ZIP_JPEG", 2048, 41)
	archive := paths[0].ArchivePath
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	w := &timedWindow{window: raw}
	w.resize(720, 500)
	o := viewer.DefaultOptions()
	applyPreferences(&o, w.profile.active)
	s := viewer.NewSessionWithOptions(w, nil, 0, o)
	closed := false
	defer func() {
		if !closed {
			s.Close()
			w.close()
		}
	}()
	start := time.Now()
	var moves int
	sample := func(stage string) {
		t.Helper()
		var cache viewer.CacheStats
		var texels int64
		if !closed {
			cache = s.CacheStats()
			for _, page := range s.Info().Pages {
				texels += int64(page.Decoded.X) * int64(page.Decoded.Y)
			}
		}
		m, err := winmem.Read()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s moves=%d elapsed=%.2fs cache=%.2f MiB pages=%d base=%.2f MiB uploads=%d draws=%d %s",
			stage, moves, time.Since(start).Seconds(), float64(cache.Used)/(1<<20), cache.Pages, float64(4*texels)/(1<<20), w.uploads, w.draws, m)
	}
	await := func(page int) {
		t.Helper()
		for strings.HasPrefix(w.title, "Opening") || strings.HasPrefix(w.title, "Loading") {
			if !w.dispatch(s) {
				t.Fatal("premature window close")
			}
		}
		if p := s.Info(); p.Total != len(paths) || p.First != page || !strings.HasPrefix(w.title, "NV  [") {
			t.Fatalf("page %d, got %+v, %q", page, p, w.title)
		}
		if c := s.CacheStats(); c.Used > c.Budget || c.Pages > c.Limit || c.Used < 0 {
			t.Fatalf("cache exceeds limits: %+v", c)
		}
	}
	closeDialog := func(name string) {
		t.Helper()
		dlg := findPanel(name)
		if dlg == 0 {
			t.Fatal("opening", name)
		}
		_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW").Call(dlg, 0x10, 0, 0)
		if findPanel(name) != 0 {
			t.Fatal("closing", name)
		}
	}

	t.Logf("client=%v cache=%d MiB/%d pages preload=%t delay=%v", w.Size(), o.CacheBytes>>20, o.CachePages, o.Preload, *soakDelay)
	s.Redraw()
	debug.FreeOSMemory()
	sample("empty")
	s.Open([]string{archive})
	await(1)
	w.toggleInfo(s)
	for turn := range *soakTurns {
		for _, step := range []int{1, -1} {
			for range len(paths) - 1 {
				n, _ := s.PageNumbers()
				s.Move(step)
				await(n + step)
				moves++
				if moves%10 == 0 {
					s.ActualSize()
					await(n + step)
					if s.Info().Pages[0].Decoded != image.Pt(2048, 2048) {
						t.Fatal("failed to reach original resolution")
					}
					s.Drag(128, 96)
					s.Fit()
				}
				if *soakDelay > 0 {
					time.Sleep(*soakDelay)
				}
			}
		}
		w.showSettings()
		closeDialog("Settings")
		w.showHelp(w.controlHelp())
		closeDialog("Controls")
		if turn == 0 || (turn+1)%max(1, *soakTurns/20) == 0 || turn+1 == *soakTurns {
			sample("reading")
		}
	}
	runtime.GC()
	sample("afterGC")
	s.Close()
	w.close()
	closed = true
	if err := os.Rename(archive, archive+".closed"); err != nil {
		t.Fatal("archive still in use", err)
	}
	debug.FreeOSMemory()
	sample("closed")
}
