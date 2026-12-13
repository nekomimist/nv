package viewer

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"

	"nv/internal/imgdecode"
	"nv/navlogic"
)

// A fit request describes the whole viewport. Each page only needs its
// share of that box. Round both axes up before the codec chooses a scale.
func fitPage(box imgdecode.Hint, page, canvas image.Point) imgdecode.Hint {
	share := func(side, extent, limit int) int {
		if limit <= 0 {
			return 0
		}
		if limit >= extent {
			return side
		}
		return 1 + int((int64(side)*int64(limit)-1)/int64(extent))
	}
	box.MaxWidth = share(page.X, canvas.X, box.MaxWidth)
	box.MaxHeight = share(page.Y, canvas.Y, box.MaxHeight)
	return box
}

type pageLoad struct {
	cachedPage
	hint           imgdecode.Hint
	data           []byte
	checked        bool
	err            error
	parallelFilter imgdecode.SourceFilter
}

// Use source dimensions from a version-checked cache entry, even if its
// pixels may be too small. Otherwise keep the same bytes for the decoder.
func (p *pageLoad) inspect(req *ticket, worker pageWorker, keep bool) image.Point {
	if p.page.Pixels != nil {
		return p.page.Source
	}
	if keep {
		worker.inputs.PreserveInput()
	}
	path := req.paths[p.index]
	data, err := worker.inputs.BorrowImage(path, worker.limit)
	if err != nil {
		p.err = fmt.Errorf("reading %s: %w", path.Path, err)
		return image.Point{}
	}
	p.data = data
	w, h := imgdecode.PreviewDimensions(data)
	if w <= 0 || h <= 0 || w > math.MaxInt32 || h > math.MaxInt32 {
		return image.Point{}
	}
	return image.Pt(w, h)
}

func (p *pageLoad) checkSize() {
	if p.page.Pixels != nil && !p.page.satisfies(p.hint) {
		p.page = Page{}
	}
}

func (p *pageLoad) needsInput() bool {
	return p.err == nil && p.page.Pixels == nil && p.data == nil
}

// Both compressed inputs must already be in independent buffers. Keep
// large frames and any archive reads on the sequential path.
func (l *Loader) canOverlap(req *ticket, a, b image.Point, first, second []byte) bool {
	if len(first) == 0 || len(second) == 0 || len(first) > maxPreloadInput || len(second) > maxPreloadInput ||
		runtime.GOMAXPROCS(0) < 2 {
		return false
	}
	// JPEG decoders borrow the two staged inputs directly. PNG may
	// also need to concatenate compressed chunks and WebP can run its
	// own worker threads. Keep the combined limit for those pairs.
	if len(second) > maxPreloadInput-len(first) &&
		(!imgdecode.HasJPEGSignature(first) || !imgdecode.HasJPEGSignature(second)) {
		return false
	}
	for _, size := range [...]image.Point{a, b} {
		n := int64(size.X) * int64(size.Y)
		if n < 1_000_000 || n > maxPreloadRGBA/4 {
			return false
		}
	}
	if !imgdecode.FitsPairedPNGRows(first, second) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current == req && l.flight == nil
}

// Keep the short-lived worker and its borrowed input inside a single
// foreground request. No more reads or cache changes until both return.
func (l *Loader) fillPair(req *ticket, first *pageLoad, next pageLoad, decode decodeFunc) (pageLoad, error) {
	var pending sync.WaitGroup
	pending.Go(func() {
		next.err = l.fill(req, &next, decode, next.parallelFilter)
	})
	err := l.fill(req, first, decode, nil)
	pending.Wait()
	return next, err
}

func (l *Loader) planPages(req *ticket, worker pageWorker) (first, next pageLoad, err error) {
	first.hint, next.hint = req.Hint, req.Hint
	i := req.neighbor()
	if !imgdecode.CanReducePreview() || worker.inputs == nil || req.manual ||
		req.Hint.MaxWidth <= 0 && req.Hint.MaxHeight <= 0 ||
		req.Hint.MaxWidth > math.MaxInt32 || req.Hint.MaxHeight > math.MaxInt32 ||
		i < 0 || i >= len(req.paths) || !req.paths[req.Index].PreloadCandidate() || !req.paths[i].PreloadCandidate() {
		first.cachedPage, err = l.lookup(req, req.Index, req.Hint)
		return
	}
	// Keep candidates at any resolution until the layout is known.
	anySize := imgdecode.Hint{MaxWidth: 1, MaxHeight: 1}
	first.cachedPage, err = l.lookup(req, req.Index, anySize)
	if err != nil || !l.active(req) {
		return
	}
	a := first.inspect(req, worker, false)
	if first.err != nil {
		return first, next, first.err
	}
	// A small first page already fits comfortably beside a similar page.
	// Keep the single-input path for these and for large encoded files.
	metrics := navlogic.PageMetrics{Width: a.X, Height: a.Y}
	if len(first.data) <= maxPreloadInput && (req.Hint.MaxWidth > 0 && a.X > req.Hint.MaxWidth/2 || req.Hint.MaxHeight > 0 && a.Y > req.Hint.MaxHeight/2) &&
		navlogic.CanPairPage(metrics) && l.active(req) {
		next.checked = true
		next.cachedPage, next.err = l.lookup(req, i, anySize)
		if next.err == nil && l.active(req) {
			b := next.inspect(req, worker, first.data != nil)
			if a.X <= math.MaxInt-PageGap-b.X && req.canPair(metrics, b.X, b.Y) {
				canvas := CanvasSize(a, b)
				first.hint = fitPage(req.Hint, a, canvas)
				next.hint = fitPage(req.Hint, b, canvas)
				if l.canOverlap(req, a, b, first.data, next.data) {
					next.parallelFilter = req.partnerFilter(metrics)
				}
			}
		}
	}
	first.checkSize()
	next.checkSize()
	// When one cached page is undersized, its fresh read must not
	// overwrite the other's input, including a possible single-page retry.
	if next.checked && (first.needsInput() && next.data != nil || next.needsInput() && first.data != nil) {
		worker.inputs.PreserveInput()
	}
	return
}
