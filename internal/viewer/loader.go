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
	Pixels   *image.RGBA
	Source   image.Point
	revision uint64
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
	generation uint64
}

// Loader retains only the latest pending request and result. The UI is the
// sole caller of Request, Take and Close. Wake only signals the event loop.
type Loader struct {
	paths   []collection.ImagePath
	pending chan *ticket
	plans   chan preloadPlan
	workers sync.WaitGroup

	// Protect descriptors only. I/O, decoding and callbacks run unlocked.
	mu       sync.Mutex
	changed  sync.Cond
	cache    pageCache
	revision uint64
	current  *ticket
	result   *Result
	flight   *preloadJob
}

func NewLoader(paths []collection.ImagePath, wake func(), options Options) *Loader {
	archives := collection.NewArchiveCache()
	l := startLoader(paths, options.CacheBytes, func(index int, hint imgdecode.Hint) (Frame, error) {
		hint.MaxRGBABytes = options.MaxRGBABytes
		hint.FastJPEG = options.FastJPEG
		return decodePage(archives, paths[index], hint, options.MaxInputBytes)
	}, wake, archives.CloseAll)
	if options.Preload && options.CacheBytes > 0 && len(paths) > 1 {
		l.enablePreload(options)
	}
	return l
}

type decodeFunc func(int, imgdecode.Hint) (Frame, error)

func startLoader(paths []collection.ImagePath, cacheBytes int64, decode decodeFunc, wake, closeCache func()) *Loader {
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
			result := l.load(req, decode)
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
	l.mu.Lock()
	defer l.mu.Unlock()
	next := &ticket{Request: req}
	if l.current != nil {
		next.generation = l.current.generation
	}
	if req.Reload {
		next.generation++
		l.cache.entries = nil
		l.cache.used = 0
	}
	if job := l.flight; job != nil {
		// A turn to the predicted page can reuse the work in progress.
		// Never wait on a different page or another resolution.
		if !req.Reload && job.owner != nil && job.owner.Hint == req.Hint &&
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

func (l *Loader) read(req *ticket, index int, decode decodeFunc) (Page, error) {
	var version fileVersion
	if l.cache.budget > 0 {
		var err error
		version, err = versionOf(l.paths[index])
		if err != nil {
			return Page{}, err
		}
		l.mu.Lock()
		for l.current == req && l.flight != nil && l.flight.owner == req && l.flight.index == index {
			if l.flight.version != version {
				l.flight.owner = nil
				break
			}
			l.changed.Wait()
		}
		if l.current != req {
			l.mu.Unlock()
			return Page{}, nil
		}
		p, hit := l.cache.get(index, version, req.Hint)
		l.mu.Unlock()
		if hit {
			return p, nil
		}
	}
	f, err := decode(index, req.Hint)
	if err != nil || !l.active(req) {
		return Page{}, err
	}
	p := f.page()
	l.mu.Lock()
	if l.current == req {
		l.storePage(index, version, &p)
	}
	l.mu.Unlock()
	return p, nil
}

// Caller holds mu. A revision identifies immutable pixels for the lifetime
// of this loader, including across reloads and changes of decode resolution.
// The UI can remember it without retaining the pixel buffer.
func (l *Loader) storePage(index int, version fileVersion, p *Page) {
	l.revision++
	p.revision = l.revision
	l.cache.put(index, version, *p)
}

func (l *Loader) load(req *ticket, decode decodeFunc) *Result {
	count := len(l.paths)
	r := &Result{Request: req.Request}
	if req.Index < 0 || req.Index >= count {
		r.Err = fmt.Errorf("page %d out of range", req.Index)
		return r
	}
	first, err := l.read(req, req.Index, decode)
	if err != nil || !l.active(req) {
		r.Err = err
		return r
	}
	r.First = first
	neighbor := req.neighbor()
	if neighbor < 0 || neighbor >= count {
		return r
	}
	next, err := l.read(req, neighbor, decode)
	if err != nil || !l.active(req) {
		r.SecondErr = err
		return r
	}
	a := navlogic.PageMetrics{Width: first.Source.X, Height: first.Source.Y}
	b := navlogic.PageMetrics{Width: next.Source.X, Height: next.Source.Y}
	if navlogic.ShouldUseBookMode(a, b, 1.5, nil) {
		r.Second = next
		if req.pair == pairBackward {
			r.First, r.Second = r.Second, r.First
		}
	}
	return r
}
