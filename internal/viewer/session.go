package viewer

import (
	"errors"
	"fmt"
	"image"
	"math"

	"nv/internal/collection"
	"nv/internal/imgdecode"
	"nv/navlogic"
)

// ErrSurfaceLost requests a single re-upload after graphics device loss.
var ErrSurfaceLost = errors.New("graphics surface lost")

// Surface owns the window and its textures. Wake may run on the worker;
// every other method runs on the frontend's UI thread. Upload replaces
// one slot and may retain the immutable pixels for later draws. Swap
// exchanges the two slots, including their associated drawing resources.
type Surface interface {
	Wake()
	Size() image.Point
	AllowFitUpscale() bool
	Title(string)
	ReportError(error)
	Clear(slot int)
	Swap()
	Upload(slot int, page Page) error
	Draw(Placement, int, image.Point, image.Point, image.Point) error
}

type loadKind uint8

const (
	idle loadKind = iota
	loadView
	openView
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
	opener              *opener
	paths               []collection.ImagePath
	args                []string
	order               collection.Order
	index, rotation     int
	flip                Flip
	book, rtl, backward bool
	pending             loadKind
	displayed           int
	zoom, panX, panY    float64
	view                ViewSettings
	fit                 fitMode
	align               bool
	left, right         image.Point
	slots               [2]residentPage
	pair                pairing
	singles             map[int]bool
	learned             []float64
	hint, residentHint  viewTarget
}

// Equal numeric dimensions can describe a whole spread, a single page
// or a manual zoom. Only suppress a retry for the same interpretation.
type viewTarget struct {
	box            imgdecode.Hint
	manual, spread bool
}

// Keep just enough information to reuse the surface's bitmap, even after
// the matching CPU pixels have been evicted.
type residentPage struct {
	decoded    image.Point
	revision   uint64
	resolution float64
}

type Options struct {
	View          ViewSettings
	Order         collection.Order
	Book, RTL     bool
	CacheBytes    int64
	CachePages    int
	PreloadCount  int
	Preload       bool
	FastJPEG      bool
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
		book:      options.Book,
		rtl:       options.RTL,
		view:      options.View,
		displayed: -1,
		order:     options.Order,
		paths:     paths,
		index:     index,
		loader:    NewLoader(paths, surface.Wake, options),
	}
	a.resetZoom()
	a.load(loadView)
	return a
}

func (a *Session) Close() {
	if a.opener != nil {
		a.opener.stop()
	}
	a.loader.Close()
	if a.opener != nil {
		<-a.opener.done
	}
}

func (a *Session) Drag(dx, dy float64) {
	if a.zoom == 0 && a.fit == fitWindow || a.left.X == 0 || dx == 0 && dy == 0 {
		return
	}
	screen := a.window.Size()
	old := a.placement(screen)
	if old.Scale == 0 {
		return
	}
	// Start from the visible position, even while a refinement is
	// pending. Keep only the part of the drag inside the pan limits.
	size := RotatedSize(a.canvas(), a.rotation)
	x, y := old.pan(screen, size)
	next := Place(screen, size, old.Scale, x+dx, y+dy, false)
	a.panX, a.panY = next.pan(screen, size)
	if next.X != old.X || next.Y != old.Y {
		a.align = false
		a.Redraw()
	}
}

func (a *Session) ActualSize() {
	a.setZoom(fitWindow, 1)
	a.Redraw()
}

func (a *Session) Rotate() {
	a.rotation = (a.rotation + 90) % 360
	a.setZoom(a.fit, 0)
	a.Redraw()
}

func (a *Session) RotateLeft() {
	a.rotation = (a.rotation + 270) % 360
	a.setZoom(a.fit, 0)
	a.Redraw()
}

// Flip changes the drawing transform without changing reading order,
// zoom, or the identity of any resident page.
func (a *Session) Flip(axis Flip) {
	a.flip ^= axis
	if a.showingCurrent() {
		a.window.Title(a.label())
	}
	a.Redraw()
}

func (a *Session) ToggleBook() {
	a.book = !a.book
	a.pair = pairForward
	a.singles = nil
	if !a.book && a.showingCurrent() {
		a.window.Title(a.label())
		a.keepFirst()
		return
	}
	a.load(loadView)
}

func (a *Session) showingCurrent() bool {
	return a.pending == idle && a.displayed == a.index && a.left.X > 0
}

// Keep the first page in reading order, including in an RTL spread.
func (a *Session) keepFirst() {
	a.loader.retain(Request{Index: a.index, Book: a.book, pair: standalone,
		Hint: a.residentHint.box, manual: a.residentHint.manual, threshold: a.view.AspectRatioThreshold, learned: a.learned})
	if a.right.X != 0 {
		if a.rtl {
			a.swap()
		}
		a.window.Clear(1)
		a.slots[1] = residentPage{}
		a.right = image.Point{}
		a.Redraw()
	}
	a.preload()
}

// MarkSpread learns the source proportions of the pages actually visible.
// Never associate a previous view with a pending navigation destination.
func (a *Session) MarkSpread() {
	if !a.showingCurrent() {
		return
	}
	n := len(a.learned)
	a.learned = navlogic.LearnSpread(a.learned[:n:n],
		navlogic.PageMetrics{Width: a.left.X, Height: a.left.Y},
		navlogic.PageMetrics{Width: a.right.X, Height: a.right.Y})
	if len(a.learned) == n {
		a.window.Title(a.label() + "  [Spread ratio already learned]")
		return
	}
	a.singles = nil
	a.window.Title(a.label() + "  [Spread ratio learned]")
	a.keepFirst()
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
	a.slots[0], a.slots[1] = a.slots[1], a.slots[0]
}

func (a *Session) First() { a.goTo(0, pairForward) }

func (a *Session) Last() { a.goTo(len(a.paths)-1, pairForward) }

// PageNumbers reports the one-based navigation anchor and the length
// of the current book. Don't start a jump while a new list is pending.
func (a *Session) PageNumbers() (current, total int) {
	if len(a.paths) == 0 || a.opener != nil && a.opener.cancel != nil {
		return 0, 0
	}
	return a.index + 1, len(a.paths)
}

// JumpToPage starts a new reading sequence at the requested page. The
// selected page leads the spread in either reading direction.
func (a *Session) JumpToPage(number int) {
	_, total := a.PageNumbers()
	if number < 1 || number > total {
		return
	}
	a.singles = nil
	a.goTo(number-1, pairForward)
}

func (a *Session) label() string {
	var flip string
	switch a.flip {
	case FlipHorizontal:
		flip = "[Flip H]  "
	case FlipVertical:
		flip = "[Flip V]  "
	case FlipHorizontal | FlipVertical:
		flip = "[Flip H+V]  "
	}
	if a.order != collection.Natural {
		flip += "[" + a.order.String() + "]  "
	}
	return fmt.Sprintf("NV  [%d/%d]  %s%s", a.index+1, len(a.paths), flip, a.paths[a.index].Path)
}

func (a *Session) target(size image.Point) viewTarget {
	if a.zoom == 0 {
		// A minimized client must not turn an automatic fit into a
		// full-resolution decode. Refine after the window is restored.
		return viewTarget{
			box:    a.fitHint(size),
			spread: a.right.X > 0,
		}
	}
	if a.zoom >= 1 || a.left.X == 0 {
		return viewTarget{manual: true}
	}
	return viewTarget{manual: true, box: imgdecode.Hint{
		MaxWidth:  int(math.Ceil(float64(max(a.left.X, a.right.X)) * a.zoom)),
		MaxHeight: int(math.Ceil(float64(max(a.left.Y, a.right.Y)) * a.zoom)),
	}}
}

func (a *Session) Reload() {
	a.singles = nil
	a.load(reloadView)
}

func (a *Session) load(kind loadKind) {
	if len(a.paths) == 0 {
		return
	}
	a.pending = kind
	a.window.Title("Loading…  " + a.label())
	hint := a.residentHint
	if kind != restoreView {
		a.hint = a.target(a.window.Size())
		hint = a.hint
	}
	pair := a.pair
	if (kind == refineView || kind == restoreView) && a.right.X == 0 {
		// Keep an existing single page stable while changing resolution
		// or recreating its surface. F5 can evaluate its neighbor again.
		pair = standalone
	}
	req := Request{
		Index: a.index, Book: a.book, pair: pair, Hint: hint.box, manual: hint.manual,
		Reload: kind == reloadView, threshold: a.view.AspectRatioThreshold, learned: a.learned,
	}
	if kind == openView {
		a.loader.request(req, a.paths)
	} else {
		a.loader.Request(req)
	}
}

func (a *Session) clear() {
	a.window.Clear(0)
	a.window.Clear(1)
	a.left, a.right = image.Point{}, image.Point{}
	a.slots = [2]residentPage{}
	a.displayed = -1
}

func (a *Session) upload(left, right Page) error {
	// A reversed spread, or switching between one and two pages, can
	// leave a matching bitmap on the opposite side.
	if left.revision != 0 && left.revision == a.slots[1].revision ||
		right.revision != 0 && right.revision == a.slots[0].revision {
		a.swap()
	}
	for slot, page := range [2]Page{left, right} {
		if page.Pixels == nil {
			if a.slots[slot].revision != 0 {
				a.window.Clear(slot)
				a.slots[slot] = residentPage{}
			}
			continue
		}
		if page.revision != 0 && a.slots[slot].revision == page.revision {
			continue
		}
		if err := a.window.Upload(slot, page); err != nil {
			return err
		}
		b := page.Pixels.Bounds().Size()
		a.slots[slot] = residentPage{
			decoded:    b,
			revision:   page.revision,
			resolution: min(1, float64(b.X)/float64(page.Source.X), float64(b.Y)/float64(page.Source.Y)),
		}
	}
	return nil
}

func (a *Session) present(left, right Page) error {
	if err := a.upload(left, right); err != nil {
		return err
	}
	a.left, a.right = left.Source, right.Source
	return a.draw()
}

func (a *Session) resolution() float64 {
	if a.right.X == 0 {
		return a.slots[0].resolution
	}
	return min(a.slots[0].resolution, a.slots[1].resolution)
}

func (a *Session) Receive() {
	if a.opener != nil {
		if listing, ok := a.opener.take(); ok {
			if listing.err == nil {
				a.replace(listing)
				return
			}
			a.window.ReportError(listing.err)
		}
	}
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
			a.window.ReportError(err)
			a.Redraw()
			return
		}
	}
	if err == nil {
		if r.pair == pairBackward {
			// Normalize a backward result before drawing. Any subsequent
			// refinement or restore must cover the same pages.
			a.index = r.firstIndex(r.Second.Pixels != nil)
			a.pair = standalone
			if r.Second.Pixels != nil {
				a.pair = pairForward
			}
		}
		// The direction may have changed while the worker was decoding.
		left, right := r.First, r.Second
		if a.rtl && right.Pixels != nil {
			left, right = right, left
		}
		// The loader has resolved the optional partner. Record the
		// actual layout before drawing can request another resolution.
		a.residentHint = viewTarget{box: r.Hint, manual: r.manual, spread: !r.manual && right.Pixels != nil}
		if kind != restoreView {
			a.hint = a.residentHint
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
		a.window.ReportError(err)
		if !errors.Is(err, ErrSurfaceLost) {
			_ = a.draw()
		}
		return
	}
	if a.pending == idle {
		a.window.Title(a.label())
		a.preload()
	}
}

func (a *Session) preload() {
	if a.zoom == 0 && a.showingCurrent() {
		a.loader.preload(a.backward, a.right.X != 0, a.singles)
	}
}

func (a *Session) goTo(i int, pair pairing) {
	if i < 0 || i >= len(a.paths) || i == a.index && pair == a.pair {
		return
	}
	a.backward = i < a.index
	a.index = i
	a.pair = pair
	a.resetZoom()
	a.load(loadView)
}

func (a *Session) Move(step int) {
	if step == 0 {
		return
	}
	if !a.book {
		a.goTo(a.index+step, pairForward)
		return
	}
	if step < 0 {
		pair := pairBackward
		if a.singles[a.index-1] {
			pair = standalone
		}
		a.goTo(a.index-1, pair)
		return
	}
	if a.displayed == a.index {
		if a.right.X > 0 {
			step = 2
			delete(a.singles, a.index+1)
		} else if a.index+1 < len(a.paths) {
			// Only a single page can be ambiguous on the way back.
			// A collection of ordinary pairs needs no history.
			if a.singles == nil {
				a.singles = make(map[int]bool)
			}
			a.singles[a.index] = true
		}
	}
	a.goTo(a.index+step, pairForward)
}

// MoveOne shifts the anchor by one page without leaving book mode.
func (a *Session) MoveOne(step int) {
	if (step != 1 && step != -1) || a.index+step < 0 || a.index+step >= len(a.paths) {
		return
	}
	a.singles = nil
	a.goTo(a.index+step, pairForward)
}

func (a *Session) Fit() {
	a.setZoom(fitWindow, 0)
	a.Redraw()
}

func (a *Session) ZoomBy(factor float64) {
	a.zoomAround(factor, nil)
}

// ZoomAt keeps the image under a client point in device pixels. Placement
// still centers pages smaller than the window and prevents overscrolling.
func (a *Session) ZoomAt(factor float64, at image.Point) {
	a.zoomAround(factor, &at)
}

func (a *Session) zoomAround(factor float64, at *image.Point) {
	screen := a.window.Size()
	old := a.placement(screen)
	if old.Scale <= 0 || factor <= 0 || math.IsNaN(factor) || factor == 1 {
		return
	}
	// A panorama may fit below 1%, and a tiny page in fullscreen can
	// exceed 800%. Keep fit reachable and never reverse a zoom step
	// when the current scale is outside the usual manual limits.
	size := RotatedSize(a.canvas(), a.rotation)
	fit := Place(screen, size, 0, 0, 0, a.window.AllowFitUpscale()).Scale
	floor, ceiling := min(0.01, old.Scale, fit), max(8, old.Scale, fit)
	zoom := min(ceiling, max(floor, old.Scale*factor))
	if zoom == old.Scale {
		return
	}
	cx, cy := float64(screen.X)/2, float64(screen.Y)/2
	x, y := cx, cy
	if at != nil && at.In(image.Rectangle{Max: screen}) {
		x, y = float64(at.X), float64(at.Y)
	}
	ratio := zoom / old.Scale
	a.panX = x + (old.X-x)*ratio - (cx - float64(size.X)*zoom/2)
	a.panY = y + (old.Y-y)*ratio - (cy - float64(size.Y)*zoom/2)
	a.zoom, a.fit, a.align = zoom, fitWindow, false
	a.Redraw()
}

func (a *Session) canvas() image.Point {
	return CanvasSize(a.left, a.right)
}

func (a *Session) Redraw() {
	if err := a.draw(); err != nil {
		if errors.Is(err, ErrSurfaceLost) {
			// Capture the visible page count before clearing the slots.
			// A pending navigation will populate the new target itself.
			if a.pending == idle && a.left.X != 0 {
				a.load(restoreView)
			}
			a.clear()
			if a.pending != idle {
				return
			}
		}
		a.window.ReportError(err)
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
	if a.pending == refineView && a.displayed == a.index && a.left.X > 0 && p.Scale <= a.resolution()+1e-9 {
		// A zoom-out or resize made the resident preview sufficient
		// again. Do not replace it with stale pixels or an error.
		a.pending, a.hint = idle, a.residentHint
		a.loader.retain(Request{Index: a.index, Book: a.book, pair: a.pair,
			Hint: a.hint.box, manual: a.hint.manual, threshold: a.view.AspectRatioThreshold, learned: a.learned})
		a.window.Title(a.label())
		a.preload()
	}
	if a.pending != idle || a.left.X == 0 {
		return nil
	}
	a.displayed = a.index
	size = RotatedSize(size, a.rotation)
	a.panX, a.panY = p.pan(screen, size)
	if res := a.resolution(); res > 0 && res < 1 && p.Scale > res+1e-9 && a.target(screen) != a.hint {
		a.load(refineView)
	}
	return nil
}
