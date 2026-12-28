//go:build windows && cgo && native_decode && soak && !sampling

package main

import (
	"flag"
	"fmt"
	"image"
	"os"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"nv/internal/imgdecode"
	"nv/testdata/testbook"
	"nv/testdata/winmem"
)

var (
	soakTurns = flag.Int("soak-turns", 0, "round trips through a synthetic ZIP using the Ebiten texture LRU")
	runProbe  = make(chan *cacheProbe)
	soakRan   atomic.Bool
)

// Testing owns the temporary directory. Ebitengine owns the main thread.
// Use a dedicated process since the engine can run only once.
func TestMain(m *testing.M) {
	flag.Parse()
	if *soakTurns <= 0 {
		os.Exit(m.Run())
	}
	exit := make(chan int)
	go func() { exit <- m.Run() }()
	select {
	case code := <-exit:
		os.Exit(code)
	case p := <-runProbe:
		ebiten.SetRunnableOnUnfocused(true)
		ebiten.SetWindowSize(180, 125)
		ebiten.SetWindowTitle("NV texture cache test")
		ebiten.SetTPS(ebiten.SyncWithFPS)
		err := ebiten.RunGameWithOptions(p, &ebiten.RunGameOptions{InitUnfocused: true, SkipTaskbar: true})
		p.manager.StopPreload()
		<-p.stopped
		p.done <- err
		os.Exit(<-exit)
	}
}

func TestWindowSoak(t *testing.T) {
	if *soakTurns <= 0 {
		t.Skip("set -soak-turns to run the Windows texture trial")
	}
	if soakRan.Swap(true) {
		t.Skip("Ebitengine requires a fresh process for each trial")
	}
	paths, _ := testbook.SquarePages(t, "ZIP_JPEG", 2048, 41)
	m := newDefaultImageManager(16, 4)
	m.preloadManager = NewPreloadManager(m, 4)
	m.preloadManager.SetEnabled(true)
	m.SetPaths(paths)
	hint := imgdecode.Hint{MaxWidth: 1080, MaxHeight: 750}
	m.SetDecodeBudget(hint)
	p := &cacheProbe{manager: m, fit: hint, t: t, done: make(chan error), stopped: make(chan struct{})}
	go func() { m.asyncLoadWorker(); close(p.stopped) }()
	runProbe <- p
	if err := <-p.done; err != nil {
		t.Fatal(err)
	}
	if p.moves != *soakTurns*80 || p.purge == 0 {
		t.Fatalf("ended early at %d moves", p.moves)
	}
}

type cacheProbe struct {
	t            *testing.T
	manager      *DefaultImageManager
	fit          imgdecode.Hint
	done         chan error
	stopped      chan struct{}
	start        time.Time
	moves, purge int
	full, drawn  bool
	failure      error
}

func (p *cacheProbe) sample(stage string) error {
	m := p.manager
	m.mu.RLock()
	bytes, entries, pinned := m.cacheBytes, m.cache.Len(), len(m.evictedVisible)
	m.mu.RUnlock()
	if bytes > m.cacheLimit || bytes < 0 || entries > 16 {
		return fmt.Errorf("cache outside limits: %d bytes, %d entries", bytes, entries)
	}
	stats, err := winmem.Read()
	if err != nil {
		return err
	}
	p.t.Logf("%s moves=%d elapsed=%.2fs lru=%.2f MiB entries=%d pinned=%d %s", stage, p.moves, time.Since(p.start).Seconds(), float64(bytes)/(1<<20), entries, pinned, stats)
	return nil
}

func (p *cacheProbe) Layout(int, int) (int, int) { return p.fit.MaxWidth, p.fit.MaxHeight }

func (p *cacheProbe) Update() error {
	if p.failure != nil {
		return p.failure
	}
	if p.start.IsZero() {
		p.start = time.Now()
		debug.FreeOSMemory()
		return p.sample("empty")
	}
	if p.purge > 0 {
		p.purge++
		if p.purge >= 32 {
			debug.FreeOSMemory()
			if err := p.sample("purged"); err != nil {
				return err
			}
			return ebiten.Termination
		}
		return nil
	}
	if !p.drawn {
		return nil
	}
	p.drawn = false
	if p.moves > 0 && p.moves%10 == 0 && !p.full {
		p.full = true
		return nil
	}
	p.full = false
	if p.moves > 0 && p.moves%80 == 0 {
		turn := p.moves / 80
		if turn == 1 || turn%max(1, *soakTurns/20) == 0 || turn == *soakTurns {
			if err := p.sample("reading"); err != nil {
				return err
			}
		}
		if turn == *soakTurns {
			runtime.GC()
			if err := p.sample("afterGC"); err != nil {
				return err
			}
			p.manager.StopPreload()
			p.manager.ReopenPaths(nil)
			p.purge = 1
			return nil
		}
	}
	p.moves++
	return nil
}

func (p *cacheProbe) Draw(screen *ebiten.Image) {
	if p.purge != 0 || p.failure != nil {
		return
	}
	idx := p.moves % 80
	direction := NavigationForward
	if idx > 40 || idx == 0 && p.moves != 0 {
		idx = (80 - idx) % 80
		direction = NavigationBackward
	}
	hint := p.fit
	if p.full {
		hint = imgdecode.Hint{}
	}
	m := p.manager
	m.SetVisiblePages(idx, -1)
	page := m.GetImage(idx, hint)
	if page == nil || page == m.loadingPlaceholder {
		return
	}
	if f, failed := displayImageFailure(page); failed {
		p.failure = fmt.Errorf("page %d: %s", idx, f.Message)
		return
	}
	if p.full && page.Bounds().Size() != image.Pt(2048, 2048) {
		return
	}
	scale := float64(p.fit.MaxHeight) / 2048
	if p.full {
		scale = 1
	}
	var transform ebiten.GeoM
	transform.Scale(scale, scale)
	transform.Translate(540-1024*scale, 375-1024*scale)
	drawDisplayImageTiles(screen, page, transform)
	if !p.full && !p.drawn {
		m.StartPreload(idx, direction)
	}
	p.drawn = true
}
