package viewer

import (
	"errors"
	"fmt"
	"image"
	"math"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

// ErrSurfaceLost requests a single re-upload after graphics device loss.
var ErrSurfaceLost = errors.New("graphics surface lost")

// Surface owns the window and its textures. Wake may run on the worker;
// every other method runs on the frontend's UI thread. Upload replaces
// one slot and must copy or retain the pixels before returning. Swap
// exchanges the two slots, including their associated drawing resources.
type Surface interface {
	Wake()
	Size() image.Point
	Title(string)
	Clear(slot int)
	Swap()
	Upload(slot int, src *image.RGBA) error
	Draw(Placement, int, image.Point, image.Point, image.Point) error
}

type loadKind uint8

const (
	idle loadKind = iota
	loadView
	reloadView
	refineView
	restoreView
)

// Session owns the interactive state of an event-driven viewer. The
// frontend maps platform events into these operations and calls Receive
// when woken. Close the session before destroying its surface.
type Session struct {
	window              Surface
	loader              *Loader
	paths               []collection.ImagePath
	index, rotation     int
	book, rtl, backward bool
	pending             loadKind
	displayed           int
	zoom, panX, panY    float64
	left, right         image.Point
	revisions           [2]uint64
	resolution          float64
	previous            map[int]int
	hint                imgdecode.Hint
	residentHint        imgdecode.Hint
}

type Options struct {
	CacheBytes    int64
	Preload       bool
	MaxInputBytes int64
	MaxRGBABytes  int64
}

func DefaultOptions() Options {
	return Options{
		CacheBytes: DefaultCacheBytes, Preload: true,
		MaxInputBytes: 256 << 20, MaxRGBABytes: 1024 << 20,
	}
}

func NewSession(surface Surface, paths []collection.ImagePath, index int) *Session {
	return NewSessionWithOptions(surface, paths, index, DefaultOptions())
}

func NewSessionWithOptions(surface Surface, paths []collection.ImagePath, index int, options Options) *Session {
	a := &Session{
		window:    surface,
		displayed: -1,
		paths:     paths,
		index:     index,
		loader:    NewLoader(paths, surface.Wake, options),
		previous:  make(map[int]int),
	}
	a.load(loadView)
	return a
}

func (a *Session) Close() { a.loader.Close() }

func (a *Session) Drag(dx, dy float64) {
	a.panX += dx
	a.panY += dy
	a.Redraw()
}

func (a *Session) ActualSize() {
	a.zoom = 1
	a.panX, a.panY = 0, 0
	a.Redraw()
}

func (a *Session) Rotate() {
	a.rotation = (a.rotation + 90) % 360
	a.Fit()
}

func (a *Session) ToggleBook() {
	a.book = !a.book
	clear(a.previous)
	a.load(loadView)
}

func (a *Session) ToggleDirection() {
	a.rtl = !a.rtl
	if a.book && a.right.X != 0 {
		a.swap()
		a.Redraw()
	}
}

func (a *Session) swap() {
	a.window.Swap()
	a.left, a.right = a.right, a.left
	a.revisions[0], a.revisions[1] = a.revisions[1], a.revisions[0]
}

func (a *Session) First() { a.goTo(0) }

func (a *Session) Last() { a.goTo(len(a.paths) - 1) }

func (a *Session) label() string {
	return fmt.Sprintf("NV  [%d/%d]  %s", a.index+1, len(a.paths), a.paths[a.index].Path)
}

func (a *Session) target(size image.Point) imgdecode.Hint {
	if a.rotation%180 != 0 {
		size.X, size.Y = size.Y, size.X
	}
	if a.zoom == 0 {
		// A minimized client must not turn an automatic fit into a
		// full-resolution decode. Refine after the window is restored.
		return imgdecode.Hint{MaxWidth: max(1, size.X), MaxHeight: max(1, size.Y)}
	}
	if a.zoom >= 1 || a.left.X == 0 {
		return imgdecode.Hint{}
	}
	return imgdecode.Hint{
		MaxWidth:  int(math.Ceil(float64(max(a.left.X, a.right.X)) * a.zoom)),
		MaxHeight: int(math.Ceil(float64(max(a.left.Y, a.right.Y)) * a.zoom)),
	}
}

func (a *Session) Reload() { a.load(reloadView) }

func (a *Session) load(kind loadKind) {
	a.pending = kind
	a.window.Title("Loading…  " + a.label())
	hint := a.residentHint
	if kind != restoreView {
		a.hint = a.target(a.window.Size())
		hint = a.hint
	}
	a.loader.Request(Request{Index: a.index, Book: a.book, Hint: hint, Reload: kind == reloadView})
}

func (a *Session) clear() {
	a.window.Clear(0)
	a.window.Clear(1)
	a.left, a.right = image.Point{}, image.Point{}
	a.revisions = [2]uint64{}
	a.displayed = -1
}

func (a *Session) upload(left, right Page) error {
	// A reversed spread, or switching between one and two pages, can
	// leave a matching bitmap on the opposite side.
	if left.revision != 0 && left.revision == a.revisions[1] ||
		right.revision != 0 && right.revision == a.revisions[0] {
		a.swap()
	}
	for slot, page := range [2]Page{left, right} {
		if page.Pixels == nil {
			if a.revisions[slot] != 0 {
				a.window.Clear(slot)
				a.revisions[slot] = 0
			}
			continue
		}
		if page.revision != 0 && a.revisions[slot] == page.revision {
			continue
		}
		if err := a.window.Upload(slot, page.Pixels); err != nil {
			return err
		}
		a.revisions[slot] = page.revision
	}
	return nil
}

func (a *Session) present(left, right Page) error {
	if err := a.upload(left, right); err != nil {
		return err
	}
	a.left, a.right = left.Source, right.Source
	a.resolution = 1
	for _, p := range [2]Page{left, right} {
		if p.Pixels != nil {
			b := p.Pixels.Bounds().Size()
			a.resolution = min(a.resolution, float64(b.X)/float64(p.Source.X), float64(b.Y)/float64(p.Source.Y))
		}
	}
	return a.draw()
}

func (a *Session) Receive() {
	r := a.loader.Take()
	if r == nil {
		return
	}
	kind := a.pending
	a.pending = idle
	err := r.Err
	if kind == refineView && a.displayed == r.Index {
		// Do not erase a usable preview or halve a spread if a larger
		// decode failed. The requested hint prevents redraw retry loops.
		if err == nil && a.right.X != 0 {
			err = r.SecondErr
		}
		if err != nil {
			a.window.Title(fmt.Sprintf("NV — %s", err))
			a.Redraw()
			return
		}
	}
	if err == nil {
		// The direction may have changed while the worker was decoding.
		left, right := r.First, r.Second
		if a.rtl && right.Pixels != nil {
			left, right = right, left
		}
		err = a.present(left, right)
		if errors.Is(err, ErrSurfaceLost) && kind != restoreView {
			// The pixels are still borrowed from the result. Recreate both
			// slots once without re-opening the file, even without a cache.
			a.clear()
			err = a.present(left, right)
		}
	}
	if err != nil {
		a.clear()
		a.window.Title(fmt.Sprintf("NV — %s", err))
		if !errors.Is(err, ErrSurfaceLost) {
			_ = a.draw()
		}
		return
	}
	a.residentHint = r.Hint
	if a.pending == idle {
		a.window.Title(a.label())
		if a.zoom == 0 && a.displayed == a.index {
			a.loader.preload(a.backward, a.right.X != 0)
		}
	}
}

func (a *Session) goTo(i int) {
	if i < 0 || i >= len(a.paths) || i == a.index {
		return
	}
	a.backward = i < a.index
	a.index = i
	a.zoom, a.panX, a.panY = 0, 0, 0
	a.load(loadView)
}

func (a *Session) Move(step int) {
	if step < 0 {
		if prev, ok := a.previous[a.index]; ok {
			a.goTo(prev)
			return
		}
	} else if step > 0 && a.displayed == a.index && a.right.X > 0 {
		step = 2
	}
	next := a.index + step
	if step > 0 && next < len(a.paths) {
		a.previous[next] = a.index
	}
	a.goTo(next)
}

func (a *Session) Fit() {
	a.zoom, a.panX, a.panY = 0, 0, 0
	a.Redraw()
}

func (a *Session) ZoomBy(factor float64) {
	if a.zoom == 0 {
		a.zoom = a.placement(a.window.Size()).Scale
		if a.zoom == 0 {
			return
		}
	}
	a.zoom = max(0.01, min(8, a.zoom*factor))
	a.Redraw()
}

func (a *Session) canvas() image.Point {
	size := a.left
	if a.right.X > 0 {
		size.X += 10 + a.right.X
		size.Y = max(size.Y, a.right.Y)
	}
	return size
}

func (a *Session) placement(screen image.Point) Placement {
	size := a.canvas()
	if a.rotation%180 != 0 {
		size.X, size.Y = size.Y, size.X
	}
	return Place(screen, size, a.zoom, a.panX, a.panY, false)
}

func (a *Session) Redraw() {
	if err := a.draw(); err != nil {
		if errors.Is(err, ErrSurfaceLost) {
			hadPixels := a.left.X != 0
			a.clear()
			// Keep a pending navigation request. Its result will populate
			// the new target. Otherwise request one restore of the current view.
			if a.pending != idle {
				return
			}
			if hadPixels {
				a.load(restoreView)
				return
			}
		}
		a.window.Title(err.Error())
	}
}

func (a *Session) draw() error {
	screen := a.window.Size()
	if screen.X <= 0 || screen.Y <= 0 {
		return nil
	}
	p := a.placement(screen)
	size := a.canvas()
	if err := a.window.Draw(p, a.rotation, size, a.left, a.right); err != nil {
		return err
	}
	if a.pending != idle || a.left.X == 0 {
		return nil
	}
	a.displayed = a.index
	if a.rotation%180 != 0 {
		size.X, size.Y = size.Y, size.X
	}
	a.panX = p.X - (float64(screen.X)-float64(size.X)*p.Scale)/2
	a.panY = p.Y - (float64(screen.Y)-float64(size.Y)*p.Scale)/2
	if a.resolution > 0 && a.resolution < 1 && p.Scale > a.resolution+1e-9 && a.target(screen) != a.hint {
		a.load(refineView)
	}
	return nil
}
