package viewer

import (
	"time"

	"nv/internal/collection"
	"nv/internal/imgdecode"
	"nv/navlogic"
)

// Bound both compressed input and worst-case retained RGBA independently.
// Only one speculative decode can be in flight, even during rapid navigation.
const (
	maxPreloadInput = 8 << 20
	maxPreloadRGBA  = 32 << 20
)

type preloadPlan struct {
	owner                *ticket
	first, step, visible int
	pair                 bool
	hint                 imgdecode.Hint
}

type preloadJob struct {
	owner   *ticket
	index   int
	version fileVersion
}

// SetCacheOptions changes retention and speculation on the UI thread.
// Existing images stay resident on the surface. Input and decoder policy
// remain fixed for the lifetime of the worker.
func (a *Session) SetCacheOptions(options Options) {
	a.loader.configureCache(options)
	a.preload()
}

func (l *Loader) configureCache(options Options) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cache.resize(options.CacheBytes, options.CachePages)
	l.preloadCount = options.PreloadCount
	l.paused = !options.Preload || options.CacheBytes <= 0
	// The old prediction used a different reservation. Do not let it
	// displace a visible page after either limit was reduced.
	if l.flight != nil {
		l.flight.owner = nil
		l.changed.Broadcast()
	}
	if l.paused && l.plans != nil {
		l.queuePlan(preloadPlan{}) // release idle archive handles
	} else if !l.paused && l.plans == nil {
		l.enablePreload(l.launch)
	}
}

func (l *Loader) enablePreload(options Options) {
	archives := collection.NewArchiveCache()
	l.startPreload(func(page pageRef, hint imgdecode.Hint, accept imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
		hint.FastJPEG = options.FastJPEG
		return decodeAhead(archives, page.path(), hint, options, accept, wanted)
	}, archives.CloseAll)
}

// DecodeAhead limits speculative work before reading and again before
// decoding. A nil image means to leave the page for a foreground request.
// The caller must not cache an error or a skipped prediction as a failure.
func DecodeAhead(archives *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint, options Options, wanted func() bool) (Frame, error) {
	return decodeAhead(archives, path, hint, options, nil, wanted)
}

func decodeAhead(archives *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint, options Options, accept imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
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
	if err != nil || !wanted() || !imgdecode.FitsPreload(data, limit, accept) {
		return Frame{}, err
	}
	f := Frame{Read: time.Since(start)}
	start = time.Now()
	f.Pixels, f.Info, err = imgdecode.DecodeBytesScaled(data, path.Path, hint)
	f.Decode = time.Since(start)
	return f, err
}

func (l *Loader) startPreload(decode decodeFunc, closeCache func()) {
	l.plans = make(chan preloadPlan, 1)
	l.workers.Go(func() {
		defer closeCache()
		var generation uint64
		for plan := range l.plans {
			if plan.owner == nil {
				closeCache()
				continue
			}
			if generation != plan.owner.generation {
				closeCache()
				generation = plan.owner.generation
			}
			first := l.preloadPage(plan, plan.first, plan.visible, nil, decode)
			if plan.pair && navlogic.CanPairPage(first) {
				l.preloadPage(plan, plan.first+plan.step, plan.visible+1, plan.owner.partnerFilter(first), decode)
			}
		}
	})
}

// Called by the UI after a successful presentation, including any
// resolution refinement. Only the UI reads its page boundary history.
func (l *Loader) preload(backward, spread bool, singles map[int]bool) {
	if l.plans == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	req := l.current
	if l.paused || req == nil || len(req.paths) < 2 || req.Hint.MaxWidth <= 0 && req.Hint.MaxHeight <= 0 {
		return
	}
	plan := preloadPlan{owner: req, step: 1, pair: req.Book, visible: 1, hint: req.Hint}
	if spread {
		plan.visible = 2
	}
	first := req.firstIndex(spread)
	plan.first = first + plan.visible
	if backward {
		plan.first, plan.step = first-1, -1
		plan.pair = req.Book && !singles[plan.first]
	}
	// The event-driven viewer predicts at most one screen at a time.
	plan.pair = plan.pair && l.preloadCount != 1
	// Predict another similar spread without reading the second page
	// ahead of the first. Foreground planning verifies the actual pair
	// and rechecks both resolutions before accepting any cached pixels.
	if other := plan.first + plan.step; imgdecode.CanReducePreview() && spread && plan.pair && !req.manual && req.Hint.MaxWidth > 0 &&
		other >= 0 && other < len(req.paths) &&
		req.paths[plan.first].PreloadCandidate() && req.paths[other].PreloadCandidate() {
		plan.hint.MaxWidth = 1 + (req.Hint.MaxWidth-1)/2
	}
	l.queuePlan(plan)
}

// Caller holds mu and is the sole producer.
func (l *Loader) queuePlan(plan preloadPlan) {
	select {
	case <-l.plans:
	default:
	}
	l.plans <- plan
}

func (l *Loader) preloadPage(plan preloadPlan, index, keep int, accept imgdecode.SourceFilter, decode decodeFunc) navlogic.PageMetrics {
	req := plan.owner
	if index < 0 || index >= len(req.paths) || !l.active(req) {
		return navlogic.PageMetrics{}
	}
	page := pageRef{owner: req, index: index}
	version, err := page.path().Version()
	if err != nil {
		return navlogic.PageMetrics{}
	}

	l.mu.Lock()
	if l.paused || l.current != req {
		l.mu.Unlock()
		return navlogic.PageMetrics{}
	}
	if p, hit := l.cache.get(index, version, plan.hint); hit {
		l.mu.Unlock()
		return p.metrics()
	}
	limit := min(l.cache.preloadSpace(index, plan.step, keep), int64(maxPreloadRGBA))
	if limit < 4 {
		l.mu.Unlock()
		return navlogic.PageMetrics{}
	}
	job := &preloadJob{owner: req, index: index, version: version}
	l.flight = job
	l.mu.Unlock()

	wanted := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return job.owner != nil && job.owner == l.current
	}
	hint := plan.hint
	hint.MaxRGBABytes = limit
	f, err := decode(page, hint, accept, wanted)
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
	return p.metrics()
}
