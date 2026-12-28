package viewer

import (
	"fmt"
	"image"
	"sync"

	"nv/internal/collection"
	"nv/internal/imgdecode"
	"nv/navlogic"
)

type pairing uint8

const (
	pairForward pairing = iota
	pairBackward
	standalone
)

// Index is the required page, even if its optional neighbor fails to
// decode. A backward spread ends at Index, a forward one starts there.
type Request struct {
	Index  int
	Book   bool
	Hint   imgdecode.Hint
	Reload bool
	pair   pairing
	manual bool // Hint describes one page at a fixed zoom, not a fit box.
	// Session publishes an immutable snapshot with each request.
	learned   []float64
	threshold float64
}

func (r Request) neighbor() int {
	if !r.Book || r.pair == standalone {
		return -1
	}
	if r.pair == pairBackward {
		return r.Index - 1
	}
	return r.Index + 1
}

func (r Request) firstIndex(spread bool) int {
	if spread && r.pair == pairBackward {
		return r.Index - 1
	}
	return r.Index
}

type Page struct {
	Pixels *image.RGBA
	Source image.Point
	// Overview optionally borrows a lower-resolution display of the same
	// file version during refinement. The LRU never stores a chain of pages.
	Overview *image.RGBA
	revision uint64
}

func (p Page) metrics() navlogic.PageMetrics {
	return navlogic.PageMetrics{Width: p.Source.X, Height: p.Source.Y}
}

type Result struct {
	Request
	First, Second  Page
	Err, SecondErr error
}

// The pointer identifies a presentation. The generation also survives
// coalescing when a user navigates immediately after reloading.
type ticket struct {
	Request
	paths      []collection.ImagePath
	generation uint64
}

// An index travels with its immutable listing. A worker finishing a request
// after another book was opened must never resolve it in the new book.
type pageRef struct {
	owner *ticket
	index int
	input []byte // optional worker-local borrow for a preflighted spread
}

func (p pageRef) path() collection.ImagePath { return p.owner.paths[p.index] }

// Loader retains only the latest pending request and result. The UI is the
// sole caller of Request, Take and Close. Wake only signals the event loop.
type Loader struct {
	paths   []collection.ImagePath
	pending chan *ticket
	plans   chan preloadPlan
	workers sync.WaitGroup
	launch  Options // immutable decode policy for a worker started later

	// Protect descriptors only. I/O, decoding and callbacks run unlocked.
	mu           sync.Mutex
	changed      sync.Cond
	cache        pageCache
	revision     uint64
	current      *ticket
	result       *Result
	flight       *preloadJob
	paused       bool
	preloadCount int
}

func NewLoader(paths []collection.ImagePath, wake func(), options Options) *Loader {
	archives := collection.NewArchiveCache()
	decode := func(page pageRef, hint imgdecode.Hint, accept imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
		hint.MaxRGBABytes = options.MaxRGBABytes
		hint.FastJPEG = options.FastJPEG
		if page.input != nil {
			hint.DisplayRGBA = true
			pix, info, err := imgdecode.DecodeBytesIf(page.input, page.path().Path, hint, accept)
			if err != nil {
				return Frame{}, fmt.Errorf("decoding %s: %w", page.path().Path, err)
			}
			return Frame{Pixels: pix, Info: info}, nil
		}
		return decodePage(archives, page.path(), hint, options.MaxInputBytes, accept, wanted)
	}
	l := startWorker(paths, options.CacheBytes, pageWorker{decode, archives, options.MaxInputBytes}, wake, archives.CloseAll)
	l.launch = options
	l.configureCache(options)
	return l
}

// Both workers recheck ownership after I/O and before decoding pixels.
type decodeFunc func(page pageRef, hint imgdecode.Hint, accept imgdecode.SourceFilter, wanted func() bool) (Frame, error)

type pageWorker struct {
	decode decodeFunc
	inputs *collection.ArchiveCache
	limit  int64
}

func startWorker(paths []collection.ImagePath, cacheBytes int64, worker pageWorker, wake, closeCache func()) *Loader {
	l := &Loader{paths: paths, cache: pageCache{budget: cacheBytes}, pending: make(chan *ticket, 1)}
	l.changed.L = &l.mu
	l.workers.Go(func() {
		endBatch := imgdecode.BeginBatch()
		defer endBatch()
		defer closeCache()
		var generation uint64
		for req := range l.pending {
			if !l.active(req) {
				continue
			}
			if generation != req.generation {
				closeCache()
				generation = req.generation
			}
			result := l.load(req, worker)
			l.mu.Lock()
			publish := l.current == req
			if publish {
				l.result = result
			}
			l.mu.Unlock()
			if publish {
				wake()
			}
		}
	})
	return l
}

func (l *Loader) Request(req Request) {
	l.request(req, nil)
}

// Keep the surface without scheduling a load. A previous refinement may
// still be waiting on a prediction or have posted a completion already.
func (l *Loader) retain(req Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.current = &ticket{Request: req, paths: l.paths, generation: l.current.generation}
	l.result = nil
	if l.flight != nil {
		l.flight.owner = nil
		l.changed.Broadcast()
	}
}

func (l *Loader) request(req Request, replacement []collection.ImagePath) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if replacement != nil {
		l.paths = replacement
		req.Reload = true
	}
	next := &ticket{Request: req, paths: l.paths}
	if l.current != nil {
		next.generation = l.current.generation
	}
	if req.Reload {
		next.generation++
		l.cache.entries = nil
		l.cache.used = 0
		if l.plans != nil {
			// Release the old worker's handles and input even if the new
			// view has no eligible predictions.
			l.queuePlan(preloadPlan{owner: next, first: -1})
		}
	}
	if job := l.flight; job != nil {
		// A turn to the predicted page can reuse the work in progress.
		// Never wait on a different page or another resolution.
		if !req.Reload && job.owner != nil && job.owner.manual == req.manual && job.owner.Hint == req.Hint &&
			(job.index == req.Index || job.index == req.neighbor()) {
			job.owner = next
		} else {
			job.owner = nil
		}
		l.changed.Broadcast()
	}
	l.current = next
	l.result = nil
	select {
	case <-l.pending:
	default:
	}
	l.pending <- next
}

func (l *Loader) Take() *Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.result
	l.result = nil
	return r
}

func (l *Loader) Close() {
	l.mu.Lock()
	l.current = nil
	l.result = nil
	close(l.pending)
	if l.plans != nil {
		close(l.plans)
	}
	l.changed.Broadcast()
	l.mu.Unlock()
	l.workers.Wait()
	l.cache.entries = nil
	l.cache.used = 0
}

func (l *Loader) active(req *ticket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current == req
}

// Caller holds mu. If the user returns to an in-flight page, let it finish
// through the cache. Only the latest ticket can publish a result, and its
// lookup checks the file version again before adopting the pixels.
func (l *Loader) wantsPage(req *ticket, index int) bool {
	current := l.current
	return current == req || (l.cache.budget > 0 && current != nil &&
		current.generation == req.generation && current.Index == index &&
		current.manual == req.manual && current.Hint == req.Hint)
}

// lookup borrows an immutable page or records the version to decode.
// A prediction adopted by the current request is allowed to finish first.
func (l *Loader) lookup(req *ticket, index int, hint imgdecode.Hint) (cachedPage, error) {
	item := cachedPage{index: index}
	l.mu.Lock()
	disabled := l.cache.budget <= 0
	l.mu.Unlock()
	if disabled {
		return item, nil
	}
	version, err := req.paths[index].Version()
	if err != nil {
		return item, err
	}
	item.version = version
	l.mu.Lock()
	defer l.mu.Unlock()
	for l.current == req && l.flight != nil && l.flight.owner == req && l.flight.index == index {
		if !l.flight.version.Equal(version) {
			l.flight.owner = nil
			break
		}
		l.changed.Wait()
	}
	if l.current == req {
		item.page, _ = l.cache.get(index, version, hint)
	}
	return item, nil
}

func (l *Loader) fill(req *ticket, item *pageLoad, decode decodeFunc, accept imgdecode.SourceFilter) error {
	if item.page.Pixels != nil || !l.active(req) {
		return nil
	}
	index := item.index
	wanted := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.wantsPage(req, index)
	}
	f, err := decode(pageRef{req, index, item.data}, item.hint, accept, wanted)
	if err == nil && f.Pixels != nil && wanted() {
		item.page = f.page()
	}
	return err
}

func (l *Loader) remember(req *ticket, item *cachedPage) {
	if item.page.Pixels == nil || item.page.revision != 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.wantsPage(req, item.index) {
		l.storePage(item.index, item.version, &item.page)
	}
}

// Caller holds mu. A revision identifies immutable pixels for the lifetime
// of this loader, including across reloads and changes of decode resolution.
// The UI can remember it without retaining the pixel buffer.
func (l *Loader) storePage(index int, version fileVersion, p *Page) {
	l.revision++
	p.revision = l.revision
	p.Overview = l.cache.put(index, version, *p)
}

func (l *Loader) load(req *ticket, worker pageWorker) *Result {
	count := len(req.paths)
	r := &Result{Request: req.Request}
	if req.Index < 0 || req.Index >= count {
		r.Err = fmt.Errorf("page %d out of range", req.Index)
		return r
	}
	first, next, err := l.planPages(req, worker)
	if err == nil && next.parallelFilter != nil {
		next, err = l.fillPair(req, &first, next, worker.decode)
	} else if err == nil {
		err = l.fill(req, &first, worker.decode, nil)
	}
	if err != nil {
		r.Err = err
		return r
	}
	if first.hint == req.Hint {
		first.data = nil
	}

	// Borrow the partner before inserting the first page, which could
	// evict it. Release unrelated LRU entries before decoding a second
	// miss so both new pages don't sit outside the budget at once.
	neighbor := req.neighbor()
	a := first.page.metrics()
	wantPair := neighbor >= 0 && neighbor < count && navlogic.CanPairPage(a) && l.active(req)
	if wantPair && !next.checked {
		next.cachedPage, next.err = l.lookup(req, neighbor, req.Hint)
	}
	l.remember(req, &first.cachedPage)
	r.First = first.page
	r.SecondErr = next.err
	if !wantPair {
		return r
	}
	// The codec already reads the original dimensions before allocating
	// pixels. Ask it to stop there for an incompatible optional page.
	if next.page.Pixels == nil && next.parallelFilter == nil && next.err == nil {
		r.SecondErr = l.fill(req, &next, worker.decode, req.partnerFilter(a))
	}
	if r.SecondErr == nil && next.page.Pixels != nil {
		l.remember(req, &next.cachedPage)
	}
	// Cached or predicted pixels can arrive without passing the filter.
	if r.SecondErr == nil && next.page.Pixels != nil && req.canPair(a, next.page.Source.X, next.page.Source.Y) {
		r.Second = next.page
		if req.pair == pairBackward {
			r.First, r.Second = r.Second, r.First
		}
	} else if first.hint != req.Hint && !first.page.satisfies(req.Hint) && l.active(req) {
		// A valid header cannot guarantee a decodable partner. Restore
		// single-page detail using the primary bytes we still have.
		first.hint, first.page = req.Hint, Page{}
		if err := l.fill(req, &first, worker.decode, nil); err != nil {
			r.Err = err
		} else if first.page.Pixels != nil {
			l.remember(req, &first.cachedPage)
			r.First = first.page
		}
	}
	return r
}

func (req *ticket) canPair(first navlogic.PageMetrics, w, h int) bool {
	threshold := req.threshold
	if threshold < 1 {
		threshold = 1.5
	}
	return navlogic.ShouldUseBookMode(first, navlogic.PageMetrics{Width: w, Height: h}, threshold, req.learned)
}

func (req *ticket) partnerFilter(first navlogic.PageMetrics) imgdecode.SourceFilter {
	return func(w, h int) bool { return req.canPair(first, w, h) }
}
