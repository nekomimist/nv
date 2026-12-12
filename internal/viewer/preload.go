package viewer

import (
	"time"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

// Bound both compressed input and worst-case retained RGBA independently.
// Only one speculative decode can be in flight, even during rapid navigation.
const (
	maxPreloadInput = 8 << 20
	maxPreloadRGBA  = 32 << 20
)

type preloadPlan struct {
	owner                       *ticket
	first, step, count, visible int
}

type preloadJob struct {
	owner   *ticket
	index   int
	version fileVersion
}

type preloadFunc func(index int, hint imgdecode.Hint, limit int64, wanted func() bool) (Frame, error)

func (l *Loader) enablePreload(options Options) {
	archives := collection.NewArchiveCache()
	l.startPreload(func(index int, hint imgdecode.Hint, limit int64, wanted func() bool) (Frame, error) {
		hint.MaxRGBABytes = limit
		hint.FastJPEG = options.FastJPEG
		return DecodeAhead(archives, l.paths[index], hint, options, wanted)
	}, archives.CloseAll)
}

// DecodeAhead limits speculative work before reading and again before
// decoding. A nil image means to leave the page for a foreground request.
// The caller must not cache an error or a skipped prediction as a failure.
func DecodeAhead(archives *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint, options Options, wanted func() bool) (Frame, error) {
	if !path.PreloadCandidate() {
		return Frame{}, nil
	}
	inputLimit, limit := int64(maxPreloadInput), int64(maxPreloadRGBA)
	if options.MaxInputBytes > 0 {
		inputLimit = min(inputLimit, options.MaxInputBytes)
	}
	if options.MaxRGBABytes > 0 {
		limit = min(limit, options.MaxRGBABytes)
	}
	if hint.MaxRGBABytes > 0 {
		limit = min(limit, hint.MaxRGBABytes)
	}
	hint.MaxRGBABytes = limit
	start := time.Now()
	data, err := archives.BorrowAhead(path, inputLimit)
	if err != nil || !wanted() || !imgdecode.FitsPreload(data, limit) {
		return Frame{}, err
	}
	f := Frame{Read: time.Since(start)}
	start = time.Now()
	f.Pixels, f.Info, err = imgdecode.DecodeBytesScaled(data, path.Path, hint)
	f.Decode = time.Since(start)
	return f, err
}

func (l *Loader) startPreload(decode preloadFunc, closeCache func()) {
	l.plans = make(chan preloadPlan, 1)
	l.workers.Go(func() {
		defer closeCache()
		var generation uint64
		for plan := range l.plans {
			if generation != plan.owner.generation {
				closeCache()
				generation = plan.owner.generation
			}
			for i := range plan.count {
				index := plan.first + i*plan.step
				if index < 0 || index >= len(l.paths) || !l.active(plan.owner) {
					break
				}
				l.preloadPage(plan.owner, index, plan.visible+i, decode)
			}
		}
	})
}

// Called by the UI after a successful presentation, including any
// resolution refinement. A newer request cancels the rest of this plan.
func (l *Loader) preload(backward, spread bool) {
	if l.plans == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	req := l.current
	if req.Hint.MaxWidth <= 0 || req.Hint.MaxHeight <= 0 {
		return
	}
	plan := preloadPlan{owner: req, step: 1, count: 1, visible: 1}
	if spread {
		plan.visible = 2
	}
	if req.Book {
		plan.count = 2
	}
	first := req.firstIndex(spread)
	plan.first = first + plan.visible
	if backward {
		plan.first, plan.step = first-1, -1
	}
	select {
	case <-l.plans:
	default:
	}
	l.plans <- plan
}

func (l *Loader) preloadPage(req *ticket, index, keep int, decode preloadFunc) {
	version, err := l.paths[index].Version()
	if err != nil {
		return
	}

	l.mu.Lock()
	if l.current != req {
		l.mu.Unlock()
		return
	}
	if _, hit := l.cache.get(index, version, req.Hint); hit {
		l.mu.Unlock()
		return
	}
	// The most recently used entries include the visible pages and
	// earlier pages in this plan. Never evict them for a prediction.
	limit := l.cache.budget
	entries := l.cache.entries
	for _, entry := range entries[max(0, len(entries)-keep):] {
		limit -= entry.page.bytes()
	}
	limit = min(limit, int64(maxPreloadRGBA))
	if limit < 4 {
		l.mu.Unlock()
		return
	}
	job := &preloadJob{owner: req, index: index, version: version}
	l.flight = job
	l.mu.Unlock()

	wanted := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return job.owner != nil && job.owner == l.current
	}
	f, err := decode(index, req.Hint, limit, wanted)
	var p Page
	if err == nil && f.Pixels != nil && wanted() {
		p = f.page()
	}
	l.mu.Lock()
	if job.owner != nil && job.owner == l.current && p.Pixels != nil && p.bytes() <= limit {
		l.storePage(index, version, &p)
	}
	l.flight = nil
	l.changed.Broadcast()
	l.mu.Unlock()
}
