package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"nv/internal/collection"
	"nv/internal/config"
	"nv/internal/imgdecode"
	"nv/internal/textureplan"
	"nv/internal/viewer"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hashicorp/golang-lru/v2/simplelru"
)

type ImagePath = collection.ImagePath

// NavigationDirection represents the direction of navigation
type NavigationDirection int

const (
	NavigationForward NavigationDirection = iota
	NavigationBackward
	NavigationJump
)

func (d NavigationDirection) String() string {
	switch d {
	case NavigationForward:
		return "forward"
	case NavigationBackward:
		return "backward"
	case NavigationJump:
		return "jump"
	default:
		return "unknown"
	}
}

// PreloadStats provides statistics about preloading
type PreloadStats struct {
	QueueSize     int
	LoadedCount   int
	FailedCount   int
	LastDirection NavigationDirection
}

const (
	defaultMaxImageDimension = textureplan.DefaultLimit
	defaultTileSize          = textureplan.TileSize
	fallbackTileSize         = 1024
	tileGutterSize           = textureplan.Gutter
	windowsTextureBudget     = 512 << 20
)

type DisplayTile struct {
	Image *ebiten.Image
	X     int
	Y     int
	W     int
	H     int
	SrcX  int // Core-image origin within Image, excluding its sampling gutter.
	SrcY  int
}

type DisplayImage interface {
	Bounds() image.Rectangle
	// SourceBounds reports the full-resolution size of the original
	// image. It equals Bounds() unless this DisplayImage was decoded from
	// a reduced (budget-tier) hint, in which case it is strictly larger.
	SourceBounds() image.Rectangle
	Tiles() []DisplayTile
	TileCount() int
	Deallocate()
}

// ImageLoadFailure is displayable metadata for an image that could not be
// decoded or uploaded. Failed loads deliberately carry no Ebiten texture;
// the UI layer renders this information as a page-local card instead.
type ImageLoadFailure struct {
	Source  string
	Message string
}

type failedDisplayImage struct {
	bounds  image.Rectangle
	failure ImageLoadFailure
}

func newFailedDisplayImage(source string, err error) DisplayImage {
	message := "unknown image load error"
	if err != nil {
		message = err.Error()
	}
	return &failedDisplayImage{
		// Preserve the old error placeholder's aspect ratio for book-mode
		// planning without allocating a texture for it.
		bounds: image.Rect(0, 0, 400, 300),
		failure: ImageLoadFailure{
			Source:  source,
			Message: message,
		},
	}
}

func (i *failedDisplayImage) Bounds() image.Rectangle       { return i.bounds }
func (i *failedDisplayImage) SourceBounds() image.Rectangle { return i.bounds }
func (i *failedDisplayImage) Tiles() []DisplayTile          { return nil }
func (i *failedDisplayImage) TileCount() int                { return 0 }
func (i *failedDisplayImage) Deallocate()                   {}

// displayImageFailure reports the failure carried by img, if any. Keeping
// this as an optional capability avoids making every DisplayImage
// implementation and test double expose error-specific behavior.
func displayImageFailure(img DisplayImage) (ImageLoadFailure, bool) {
	failed, ok := img.(*failedDisplayImage)
	if !ok || failed == nil {
		return ImageLoadFailure{}, false
	}
	return failed.failure, true
}

type tiledDisplayImage struct {
	bounds image.Rectangle
	// sourceW, sourceH hold the original image's full-resolution size.
	// They equal bounds' dimensions unless this image was decoded from a
	// reduced hint (see imgdecode.Info.Reduced).
	sourceW int
	sourceH int
	tiles   []DisplayTile
}

func (i *tiledDisplayImage) Bounds() image.Rectangle {
	if i == nil {
		return image.Rectangle{}
	}
	return i.bounds
}

func (i *tiledDisplayImage) SourceBounds() image.Rectangle {
	if i == nil {
		return image.Rectangle{}
	}
	return image.Rect(0, 0, i.sourceW, i.sourceH)
}

func (i *tiledDisplayImage) Tiles() []DisplayTile {
	if i == nil {
		return nil
	}
	return i.tiles
}

func (i *tiledDisplayImage) TileCount() int {
	if i == nil {
		return 0
	}
	return len(i.tiles)
}

func (i *tiledDisplayImage) Deallocate() {
	if i == nil {
		return
	}
	for _, tile := range i.tiles {
		if tile.Image != nil {
			tile.Image.Deallocate()
		}
	}
	i.tiles = nil
}

// PreloadManager plans a bounded set of candidate indices. Disk I/O,
// decoding and texture uploads run on the image worker.
type PreloadManager struct {
	imageManager *DefaultImageManager
	mu           sync.RWMutex
	stats        PreloadStats
	maxPreload   int
	enabled      bool
}

func NewPreloadManager(m *DefaultImageManager, maxPreload int) *PreloadManager {
	return &PreloadManager{imageManager: m, maxPreload: maxPreload, enabled: true}
}

// SetEnabled enables or disables preloading
func (pm *PreloadManager) SetEnabled(enabled bool) {
	pm.mu.Lock()
	pm.enabled = enabled
	pm.mu.Unlock()
	if !enabled {
		m := pm.imageManager
		m.mu.Lock()
		m.cancelPreloads()
		m.mu.Unlock()
	}
}

// SetMaxPreload updates the max number of images to preload
func (pm *PreloadManager) SetMaxPreload(n int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if n < 0 {
		n = 0
	}
	pm.maxPreload = n
}

// GetStats returns current preload statistics
func (pm *PreloadManager) GetStats() PreloadStats {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.stats
}

func (pm *PreloadManager) updateQueueSize(queueSize int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.stats.QueueSize = queueSize
}

func (pm *PreloadManager) recordResult(success bool, queueSize int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.stats.QueueSize = queueSize
	if success {
		pm.stats.LoadedCount++
		return
	}
	pm.stats.FailedCount++
}

// StartPreload replaces the old queue after visible requests have been
// issued. Only indices and cache keys are handled on the caller's thread.
func (pm *PreloadManager) StartPreload(currentIdx int, direction NavigationDirection) {
	m := pm.imageManager
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelPreloads()
	pm.mu.Lock()
	limit := min(pm.maxPreload, cap(m.preloadRequests))
	if !pm.enabled || limit <= 0 {
		pm.mu.Unlock()
		return
	}
	pm.stats.LastDirection = direction
	pm.mu.Unlock()

	enqueue := func(step, n int) {
		for i := 1; i <= n; i++ {
			idx := currentIdx + step*i
			if idx < 0 || idx >= len(m.paths) {
				break
			}
			path := m.paths[idx]
			if !path.PreloadCandidate() {
				continue
			}
			if _, ok := m.cachedImage(cacheKeyFor(path, tierFull)); ok {
				continue
			}
			m.enqueueLoadRequest(path, requestTier(m.displayBudget), m.displayBudget, loadSourcePreload)
		}
	}
	switch direction {
	case NavigationForward:
		enqueue(1, limit)
	case NavigationBackward:
		enqueue(-1, limit)
	case NavigationJump:
		enqueue(1, (limit+1)/2)
		enqueue(-1, limit/2)
	}
}

// Caller holds mu. The worker may already own one item. It can still
// finish if promoted to a foreground load.
func (m *DefaultImageManager) cancelPreloads() {
	m.preloadVersion++
	for {
		select {
		case req := <-m.preloadRequests:
			m.discardLoad(req)
		default:
			m.updatePreloadQueueSize()
			return
		}
	}
}

// ImageManager interface for managing image loading and caching
type ImageManager interface {
	GetImage(idx int, hint imgdecode.Hint) DisplayImage
	GetBookModeImages(idx int, rightToLeft bool, leftHint, rightHint imgdecode.Hint) (DisplayImage, DisplayImage)
	// EnsureResolution schedules a refinement when the displayed pixels are insufficient.
	EnsureResolution(idx int, hint imgdecode.Hint)
	// SetDecodeBudget publishes the box images are currently displayed in
	// so preloading decodes at the same size the display path asks for.
	SetDecodeBudget(hint imgdecode.Hint)
	GetPath(idx int) (ImagePath, bool)
	SourceSize(idx int) image.Point
	SetVisiblePages(left, right int)
	ReopenPaths(paths []ImagePath)
	SetPaths(paths []ImagePath)
	GetPathsCount() int
	StartPreload(currentIdx int, direction NavigationDirection)
	StopPreload()
	GetPreloadStats() PreloadStats
	ConsumeAsyncRefresh() bool
}

// resTier identifies which resolution tier a cached DisplayImage was
// decoded at.
type resTier int

const (
	tierBudget resTier = iota // decoded to fit a display budget (Hint-constrained)
	tierFull                  // full source resolution
)

func (t resTier) String() string {
	if t == tierFull {
		return "full"
	}
	return "budget"
}

// Keep the display path and its physical position together. An archive
// may contain multiple distinct pages with the same member name.
type pageID struct {
	path   string
	number int
}

func pageIDOf(p ImagePath) pageID {
	return pageID{p.Path, p.EntryNumber}
}

// imgCacheKey identifies one resolution tier of one image path in the
// cache. Keying by tier (rather than path alone) means a late-arriving
// budget-tier result can never clobber an already-cached full-resolution
// one -- they simply occupy different keys.
type imgCacheKey struct {
	pageID
	tier resTier
}

func cacheKeyFor(p ImagePath, tier resTier) imgCacheKey {
	return imgCacheKey{pageIDOf(p), tier}
}

type cachedTexture struct {
	image DisplayImage
	bytes int64
}

// loadSourceKind records why a loadRequest was enqueued, purely for queue
// selection and logging.
type loadSourceKind int

const (
	loadSourceAsync   loadSourceKind = iota // synchronous cache-miss from GetImage
	loadSourcePreload                       // PreloadManager warming nearby pages
	loadSourceRefine                        // EnsureResolution escalating budget -> full
)

func (k loadSourceKind) String() string {
	switch k {
	case loadSourcePreload:
		return "preload"
	case loadSourceRefine:
		return "refine"
	default:
		return "async"
	}
}

// DefaultImageManager implements ImageManager
type DefaultImageManager struct {
	paths            []ImagePath
	generation       uint64
	retryOnDequeue   bool
	workerGeneration uint64 // owned by the decode worker
	sourceSizes      map[pageID]image.Point
	visiblePaths     [2]pageID
	evictedVisible   map[imgCacheKey]DisplayImage
	cache            *simplelru.LRU[imgCacheKey, cachedTexture]
	cacheBytes       int64 // estimated base textures in the LRU, guarded by mu
	cacheLimit       int64 // zero keeps count-only eviction
	mu               sync.RWMutex
	// displayBudget is the box the viewer currently shows images in,
	// published by SetDecodeBudget and read when planning preloads.
	// Guarded by mu.
	displayBudget     imgdecode.Hint
	preloadManager    *PreloadManager
	maxImageDimension atomic.Int64
	workReady         chan struct{}
	loadRequests      chan loadRequest
	preloadRequests   chan loadRequest
	// Visible refinements take priority over speculative reads.
	refineRequests         chan loadRequest
	inflight               map[imgCacheKey]pendingLoad
	serial, preloadVersion uint64
	// fullRequested guards against refinement request storms: once a
	// path's tierFull load has been requested there is nothing more to
	// escalate to (tierFull is a single maximal target), so further
	// EnsureResolution calls for that path are no-ops until its cache
	// entries are evicted (see the cache's onEvicted callback).
	fullRequested      map[pageID]struct{}
	loadCtx            context.Context
	loadCancel         context.CancelFunc
	loadingPlaceholder DisplayImage
	asyncRefresh       atomic.Bool
	// archiveCache is owned exclusively by asyncLoadWorker; see the
	// ownership note on collection.ArchiveCache.
	archiveCache *collection.ArchiveCache
}

type pendingLoad struct {
	id                 uint64
	kind               loadSourceKind
	started, requested bool
}

type loadRequest struct {
	id, preloadVersion uint64
	generation         uint64
	path               ImagePath
	cacheKey           imgCacheKey
	// hint is the exact imgdecode.Hint the decoder should target. It is
	// always imgdecode.Hint{} (unconstrained) for a tierFull request --
	// tierFull is the single maximal target regardless of whatever hint (if
	// any) triggered the escalation to it -- and the caller-requested box
	// for a tierBudget request. Every enqueue site below is responsible for
	// getting this right at enqueue time; processLoadRequest trusts it
	// as-is.
	hint   imgdecode.Hint
	source loadSourceKind
}

// loadTimings records per-phase durations for a single image load, used to
// emit the "load_timing" debug log line from processLoadRequest. A zero
// value means a phase was skipped or included in another phase, as when
// a registered Go decoder streams directly from an open file.
type loadTimings struct {
	read   time.Duration
	decode time.Duration
	upload time.Duration
}

func textureBytes(img DisplayImage) int64 {
	var total int64
	for _, t := range img.Tiles() {
		total += textureplan.BaseBytes(t.W+2*t.SrcX, t.H+2*t.SrcY)
	}
	return total
}

// All LRU access, including the eviction callback, runs under mu. A page
// larger than the entire budget only lives for as long as it is visible.
func (m *DefaultImageManager) storeImage(key imgCacheKey, img DisplayImage) {
	if previous, ok := m.cachedImage(key); ok {
		// A cache key is immutable within a collection generation.
		if previous != img {
			img.Deallocate()
		}
		return
	}
	entry := cachedTexture{image: img}
	if m.cacheLimit > 0 {
		entry.bytes = textureBytes(img)
		if entry.bytes > m.cacheLimit {
			m.releaseOrPin(key, img)
			return
		}
		for m.cacheBytes+entry.bytes > m.cacheLimit {
			m.cache.RemoveOldest()
		}
		m.cacheBytes += entry.bytes
	}
	m.cache.Add(key, entry)
}

func (m *DefaultImageManager) onEvict(key imgCacheKey, entry cachedTexture) {
	m.cacheBytes -= entry.bytes
	m.releaseOrPin(key, entry.image)
}

func (m *DefaultImageManager) releaseOrPin(key imgCacheKey, img DisplayImage) {
	if key.pageID == m.visiblePaths[0] || key.pageID == m.visiblePaths[1] {
		m.evictedVisible[key] = img
		return
	}
	delete(m.fullRequested, key.pageID)
	img.Deallocate()
}

// NewImageManager creates a new DefaultImageManager
func NewImageManager(cacheSize int) ImageManager {
	manager := newDefaultImageManager(cacheSize, 0)
	go manager.asyncLoadWorker()
	return manager
}

// NewImageManagerWithPreload creates a new DefaultImageManager with preload configuration
func NewImageManagerWithPreload(cacheSize int, preloadCount int, preloadEnabled bool) ImageManager {
	manager := newDefaultImageManager(cacheSize, preloadCount)

	// Initialize preload manager with configuration
	manager.preloadManager = NewPreloadManager(manager, preloadCount)
	manager.preloadManager.SetEnabled(preloadEnabled)
	go manager.asyncLoadWorker()

	return manager
}

// Preload request queue capacity bounds. The floor keeps the plain
// NewImageManager path (no preload configuration) unchanged, while the
// cap matches the maximum legal config PreloadCount.
const (
	minPreloadQueueCapacity = 8
	maxPreloadQueueCapacity = 16
)

// preloadQueueCapacity sizes the preload request channel from the
// configured preload count so PreloadCount values above the previous
// hardcoded capacity of 8 no longer cause preload requests to be
// silently dropped.
func preloadQueueCapacity(preloadCount int) int {
	capacity := preloadCount
	if capacity < minPreloadQueueCapacity {
		capacity = minPreloadQueueCapacity
	}
	if capacity > maxPreloadQueueCapacity {
		capacity = maxPreloadQueueCapacity
	}
	return capacity
}

// Bound refinements independently so a navigation request always has
// its own queue.
const refineQueueCapacity = 4

func newDefaultImageManager(cacheSize, preloadCount int) *DefaultImageManager {
	loadCtx, loadCancel := context.WithCancel(context.Background())
	manager := &DefaultImageManager{
		paths:              []ImagePath{},
		workReady:          make(chan struct{}, 1),
		loadRequests:       make(chan loadRequest, 8),
		preloadRequests:    make(chan loadRequest, preloadQueueCapacity(preloadCount)),
		refineRequests:     make(chan loadRequest, refineQueueCapacity),
		sourceSizes:        make(map[pageID]image.Point),
		evictedVisible:     make(map[imgCacheKey]DisplayImage),
		inflight:           make(map[imgCacheKey]pendingLoad),
		fullRequested:      make(map[pageID]struct{}),
		loadCtx:            loadCtx,
		loadCancel:         loadCancel,
		loadingPlaceholder: createLoadingPlaceholder(),
		archiveCache:       collection.NewArchiveCache(),
	}
	if runtime.GOOS == "windows" {
		manager.cacheLimit = windowsTextureBudget
	}
	cache, err := simplelru.NewLRU(cacheSize, manager.onEvict)
	if err != nil {
		errorKV("cache", "cache_create_failed", "requested_size", cacheSize, "error", err)
		cache, _ = simplelru.NewLRU(config.CacheSizeBound.Def, manager.onEvict)
	}
	manager.cache = cache
	return manager
}

// SetMaxImageDimension updates the dimension threshold that switches decoded images to tiled rendering.
// A value of 0 uses the automatic texture policy.
func (m *DefaultImageManager) SetMaxImageDimension(limit int) {
	if limit < 0 {
		limit = 0
	}
	m.maxImageDimension.Store(int64(limit))
}

// Select only after waking. A blocking select over all three queues
// would choose randomly when several kinds of work were already waiting.
func (m *DefaultImageManager) nextLoad() (loadRequest, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, queue := range [...]chan loadRequest{m.loadRequests, m.refineRequests, m.preloadRequests} {
		select {
		case req := <-queue:
			return req, true
		default:
		}
	}
	return loadRequest{}, false
}

func (m *DefaultImageManager) asyncLoadWorker() {
	endBatch := imgdecode.BeginBatch()
	defer endBatch()
	defer m.archiveCache.CloseAll()
	for {
		select {
		case <-m.loadCtx.Done():
			return
		case <-m.workReady:
		}
		for m.loadCtx.Err() == nil {
			req, ok := m.nextLoad()
			if !ok {
				break
			}
			m.processLoadRequest(req)
		}
	}
}

// A promoted request gets a new queue entry. An obsolete entry must not
// remove its replacement, even after the replacement has finished.
func (m *DefaultImageManager) owns(req loadRequest) bool {
	return req.generation == m.generation && m.inflight[req.cacheKey].id == req.id
}

// Caller holds mu. A visible miss can arrive during a speculative read.
// Wake the display for an unrestricted request if the prediction was skipped.
func (m *DefaultImageManager) discardLoad(req loadRequest) {
	if !m.owns(req) {
		return
	}
	if m.inflight[req.cacheKey].requested {
		delete(m.fullRequested, req.cacheKey.pageID)
		m.asyncRefresh.Store(true)
	}
	delete(m.inflight, req.cacheKey)
}

func (m *DefaultImageManager) beginLoad(req *loadRequest) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.retryOnDequeue {
		m.asyncRefresh.Store(true)
		m.retryOnDequeue = false
	}
	if req.source == loadSourcePreload {
		m.updatePreloadQueueSize()
	}
	if !m.owns(*req) {
		return false
	}
	status := m.inflight[req.cacheKey]
	if req.source == loadSourcePreload {
		if status.requested {
			req.source = loadSourceAsync
		} else if req.preloadVersion != m.preloadVersion {
			m.discardLoad(*req)
			return false
		}
	}
	status.started = true
	m.inflight[req.cacheKey] = status
	return true
}

func (m *DefaultImageManager) loadWanted(req loadRequest) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.owns(req) || m.loadCtx.Err() != nil {
		return false
	}
	return req.source != loadSourcePreload || req.preloadVersion == m.preloadVersion || m.inflight[req.cacheKey].requested
}

func (m *DefaultImageManager) processLoadRequest(req loadRequest) {
	start := time.Now()
	if !m.beginLoad(&req) {
		return
	}
	if req.generation != m.workerGeneration {
		m.archiveCache.CloseAll()
		m.workerGeneration = req.generation
	}
	img, timings, err := m.loadImage(req)
	if (img == nil && err == nil) || (req.source == loadSourcePreload && err != nil) {
		m.mu.Lock()
		m.discardLoad(req)
		m.mu.Unlock()
		if err != nil {
			m.recordPreloadResult(true, false)
		}
		return
	}
	if err != nil {
		errorKV("cache", "cache_load_failed",
			"path", req.path.Path,
			"tier", req.cacheKey.tier,
			"source", req.source,
			"error", err,
			"total_ms", formatMillis(time.Since(start)),
		)
	}
	if !m.publishLoadResult(req, img, err) {
		return
	}
	m.recordPreloadResult(req.source == loadSourcePreload, err == nil)
	if err != nil {
		return
	}

	if !debugMode {
		return
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	m.mu.RLock()
	count, cacheBytes := m.cache.Len(), m.cacheBytes
	m.mu.RUnlock()
	debugKV("cache", "cache_load_complete",
		"path", req.cacheKey.path,
		"tier", req.cacheKey.tier,
		"source", req.source,
		"cache_len", count,
		"cache_texture_bytes", cacheBytes,
		"mem_mb", mem.Alloc/1024/1024,
	)

	bounds := img.Bounds()
	debugKV("cache", "load_timing",
		"path", req.cacheKey.path,
		"tier", req.cacheKey.tier,
		"source", req.source,
		"read_ms", formatMillis(timings.read),
		"decode_ms", formatMillis(timings.decode),
		"upload_ms", formatMillis(timings.upload),
		"total_ms", formatMillis(time.Since(start)),
		"w", bounds.Dx(),
		"h", bounds.Dy(),
	)
}

// publishLoadResult commits a worker result only to the collection that requested it.
func (m *DefaultImageManager) publishLoadResult(req loadRequest, img DisplayImage, err error) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	speculative := req.source == loadSourcePreload && !m.inflight[req.cacheKey].requested
	if !m.owns(req) || (speculative && req.preloadVersion != m.preloadVersion) {
		m.discardLoad(req)
		if img != nil {
			img.Deallocate()
		}
		return false
	}
	delete(m.inflight, req.cacheKey)
	budgetKey := cacheKeyFor(req.path, tierBudget)
	if err != nil {
		if req.source == loadSourceRefine {
			if budget, ok := m.cachedImage(budgetKey); ok {
				if _, failed := displayImageFailure(budget); !failed {
					return false
				}
			}
		}
		img = newFailedDisplayImage(req.path.Path, err)
	}
	m.sourceSizes[req.cacheKey.pageID] = img.SourceBounds().Size()
	if err == nil && req.cacheKey.tier == tierFull {
		// Make room before insertion so a refinement cannot evict an
		// unrelated page while its smaller version still occupies a slot.
		m.cache.Remove(budgetKey)
		if pending, ok := m.inflight[budgetKey]; ok {
			// A prediction at full resolution can satisfy a UI miss
			// that was enqueued with a smaller hint during decoding.
			speculative = speculative && pending.kind == loadSourcePreload && !pending.requested
			delete(m.inflight, budgetKey)
		}
	}
	m.storeImage(req.cacheKey, img)
	if !speculative {
		m.asyncRefresh.Store(true)
	}
	return true
}

// formatMillis formats a duration as milliseconds with a fixed two-decimal
// precision for log output. It's a plain string (not a bare float) so the
// value round-trips through formatLogValue exactly as written here, rather
// than through strconv.FormatFloat's shortest-round-trip formatting.
func formatMillis(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Nanoseconds())/1e6, 'f', 2, 64)
}

// SetDecodeBudget records the box the viewer is currently displaying images
// in. The preload planner has no access to the viewer's zoom state.
// Without this, it would warm the cache at full resolution
// while the display path asked for a budget-sized decode -- decoding the
// same page twice. The viewer updates this whenever the budget can change
// (see Game.checkDecodeBudget).
func (m *DefaultImageManager) SetDecodeBudget(hint imgdecode.Hint) {
	m.mu.Lock()
	m.displayBudget = hint
	m.mu.Unlock()
}

// queueFor picks the channel (and its debug name) a request of kind should
// be sent on. Navigation takes priority over refinement, then prediction;
// see asyncLoadWorker.
func (m *DefaultImageManager) queueFor(kind loadSourceKind) (chan loadRequest, string) {
	switch kind {
	case loadSourcePreload:
		return m.preloadRequests, "preload"
	case loadSourceRefine:
		return m.refineRequests, "refine"
	default:
		return m.loadRequests, "async"
	}
}

func (m *DefaultImageManager) enqueueLoadRequest(imagePath ImagePath, tier resTier, hint imgdecode.Hint, kind loadSourceKind) bool {
	cacheKey := cacheKeyFor(imagePath, tier)
	if _, ok := m.cachedImage(cacheKey); ok {
		debugKV("cache", "cache_enqueue_skip",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"reason", "already_cached",
		)
		return true
	}

	if pending, exists := m.inflight[cacheKey]; exists {
		if pending.kind != loadSourcePreload || kind == loadSourcePreload || pending.requested {
			return true
		}
		pending.requested = true
		m.inflight[cacheKey] = pending
		if pending.started {
			return true
		}
		// Let the foreground queue win. If it is full the old entry is
		// still marked as wanted and can be claimed by the worker.
	}
	m.serial++
	req := loadRequest{id: m.serial, preloadVersion: m.preloadVersion, generation: m.generation, path: imagePath, cacheKey: cacheKey, hint: hint, source: kind}
	queue, queueName := m.queueFor(kind)

	select {
	case <-m.loadCtx.Done():
		debugKV("cache", "cache_enqueue_skip",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"reason", "load_context_closed",
		)
	case queue <- req:
		m.inflight[cacheKey] = pendingLoad{id: req.id, kind: kind}
		select {
		case m.workReady <- struct{}{}:
		default:
		}
		m.updatePreloadQueueSize()
		debugKV("cache", "cache_enqueue",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"queue", queueName,
			"queue_len", len(queue),
		)
		return true
	default:
		if kind != loadSourcePreload {
			m.retryOnDequeue = true
		}
		debugKV("cache", "cache_enqueue_skip",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"queue", queueName,
			"reason", "queue_full",
		)
	}
	return false
}

func (m *DefaultImageManager) updatePreloadQueueSize() {
	if m.preloadManager == nil {
		return
	}
	m.preloadManager.updateQueueSize(len(m.preloadRequests))
}

func (m *DefaultImageManager) recordPreloadResult(preload bool, success bool) {
	if !preload || m.preloadManager == nil {
		return
	}
	m.preloadManager.recordResult(success, len(m.preloadRequests))
}

// A provisional slot is not a page the reader has seen. Error cards, on
// the other hand, are final results and can be navigated past.
type loadingDisplayImage struct{ DisplayImage }

func createLoadingPlaceholder() DisplayImage {
	img := ebiten.NewImage(200, 150)
	img.Fill(color.RGBA{45, 45, 45, 255})
	return &loadingDisplayImage{createDisplayImageFromEbitenImage(img)}
}

// createDisplayImageFromEbitenImage wraps img as a single-tile DisplayImage
// whose SourceBounds mirrors Bounds -- appropriate for callers (the loading
// placeholder, the error image) that have no decode Info describing a
// separate source resolution.
func createDisplayImageFromEbitenImage(img *ebiten.Image) DisplayImage {
	if img == nil {
		return nil
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	return &tiledDisplayImage{
		bounds:  image.Rect(0, 0, w, h),
		sourceW: w,
		sourceH: h,
		tiles: []DisplayTile{{
			Image: img,
			X:     0,
			Y:     0,
			W:     w,
			H:     h,
		}},
	}
}

func (m *DefaultImageManager) ConsumeAsyncRefresh() bool {
	return m.asyncRefresh.Swap(false)
}

func (m *DefaultImageManager) SetPaths(paths []ImagePath) {
	m.mu.Lock()
	m.paths = paths
	m.cancelPreloads()
	count := m.cache.Len()
	m.mu.Unlock()
	debugKV("cache", "paths_replaced",
		"paths_count", len(paths),
		"cache_len", count,
	)
}

func (m *DefaultImageManager) GetPathsCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.paths)
}

func (m *DefaultImageManager) StartPreload(currentIdx int, direction NavigationDirection) {
	if m.preloadManager != nil {
		m.preloadManager.StartPreload(currentIdx, direction)
	}
}

func (m *DefaultImageManager) StopPreload() {
	m.loadCancel()
	debugKV("cache", "load_stop")
}

func (m *DefaultImageManager) GetPreloadStats() PreloadStats {
	if m.preloadManager != nil {
		return m.preloadManager.GetStats()
	}
	return PreloadStats{}
}

func (m *DefaultImageManager) GetPath(idx int) (ImagePath, bool) {
	return m.getPath(idx)
}

func (m *DefaultImageManager) GetBookModeImages(idx int, rightToLeft bool, leftHint, rightHint imgdecode.Hint) (DisplayImage, DisplayImage) {
	var leftImg, rightImg DisplayImage

	m.SetVisiblePages(idx, idx+1)
	if rightToLeft {
		// Right-to-left reading (Japanese manga style): [next][current]
		leftImg = m.GetImage(idx+1, leftHint) // Next image on left
		rightImg = m.GetImage(idx, rightHint) // Current image on right
	} else {
		// Left-to-right reading (Western style): [current][next]
		leftImg = m.GetImage(idx, leftHint)     // Current image on left
		rightImg = m.GetImage(idx+1, rightHint) // Next image on right (nil if OOB)
	}

	return leftImg, rightImg
}

// requestTier picks the cache tier a fresh (nothing cached yet) load
// should target for hint. An unconstrained hint -- imgdecode.Hint{}, which
// decodeBudgetForSlot returns for manual zoom (a deliberate full-resolution
// inspection) and, as a startup edge case, before the window's logical size
// is known -- asks for the image outright, so it goes straight to tierFull;
// a real constraint (a fit-mode display budget) starts at tierBudget and
// may later be escalated by EnsureResolution.
func requestTier(hint imgdecode.Hint) resTier {
	if hint.MaxWidth > 0 || hint.MaxHeight > 0 {
		return tierBudget
	}
	return tierFull
}

func (m *DefaultImageManager) GetImage(idx int, hint imgdecode.Hint) DisplayImage {
	m.mu.Lock()
	defer m.mu.Unlock()
	if idx < 0 || idx >= len(m.paths) {
		return nil
	}
	imagePath := m.paths[idx]

	// Prefer usable pixels across tiers. In particular, a failed
	// full-resolution refinement must not hide a working budget decode.
	fullImg, fullOK := m.cachedImage(cacheKeyFor(imagePath, tierFull))
	if fullOK {
		if _, failed := displayImageFailure(fullImg); !failed {
			return fullImg
		}
	}

	// A budget-tier hit still has real pixels, so return it immediately
	// even if it may be too small for hint -- never fall back to the
	// placeholder when real pixels exist. Whether it's actually too small
	// is EnsureResolution's decision (the write-triggered path), queued
	// here as a side effect but not blocking this read.
	budgetImg, budgetOK := m.cachedImage(cacheKeyFor(imagePath, tierBudget))
	if budgetOK {
		if _, failed := displayImageFailure(budgetImg); !failed {
			m.ensureResolution(imagePath, budgetImg, hint)
			return budgetImg
		}
	}

	// No usable image exists. Prefer the maximal tier's diagnostic when
	// available, otherwise show the budget-tier failure.
	if fullOK {
		return fullImg
	}
	if budgetOK {
		return budgetImg
	}

	debugKV("cache", "cache_lookup_miss", "idx", idx, "path", imagePath.Path)
	m.enqueueLoadRequest(imagePath, requestTier(hint), hint, loadSourceAsync)
	return m.loadingPlaceholder
}

// cachedImage also finds visible pages displaced by preloading or a small LRU.
func (m *DefaultImageManager) cachedImage(key imgCacheKey) (DisplayImage, bool) {
	if entry, ok := m.cache.Get(key); ok {
		return entry.image, true
	}
	img, ok := m.evictedVisible[key]
	return img, ok
}

func (m *DefaultImageManager) EnsureResolution(idx int, hint imgdecode.Hint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if idx < 0 || idx >= len(m.paths) {
		return
	}
	path := m.paths[idx]
	if _, ok := m.cachedImage(cacheKeyFor(path, tierFull)); ok {
		return
	}
	if img, ok := m.cachedImage(cacheKeyFor(path, tierBudget)); ok {
		m.ensureResolution(path, img, hint)
	}
}

func (m *DefaultImageManager) ensureResolution(path ImagePath, img DisplayImage, hint imgdecode.Hint) {
	source, decoded := img.SourceBounds(), img.Bounds()
	if source == decoded {
		return
	}
	w, h := imgdecode.ContainTarget(source.Dx(), source.Dy(), hint)
	if decoded.Dx() >= w && decoded.Dy() >= h {
		return
	}
	if _, requested := m.fullRequested[pageIDOf(path)]; requested {
		return
	}
	if m.enqueueLoadRequest(path, tierFull, imgdecode.Hint{}, loadSourceRefine) {
		m.fullRequested[pageIDOf(path)] = struct{}{}
	}
}

func (m *DefaultImageManager) SourceSize(idx int) image.Point {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if idx < 0 || idx >= len(m.paths) {
		return image.Point{}
	}
	return m.sourceSizes[pageIDOf(m.paths[idx])]
}

// SetVisiblePages runs between draws. Evicted textures stay available to both
// halves of a spread until the display moves off their pages.
func (m *DefaultImageManager) SetVisiblePages(left, right int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var paths [2]pageID
	for slot, idx := range [2]int{left, right} {
		if idx >= 0 && idx < len(m.paths) {
			paths[slot] = pageIDOf(m.paths[idx])
		}
	}
	m.setVisiblePaths(paths)
}

// A request can be queued, between dequeue and beginLoad, or already
// reading. Retire all three by ID. An active codec can still finish but
// the worker rechecks ownership before converting and uploading pixels.
func (m *DefaultImageManager) trimHiddenLoads(paths [2]pageID) {
	for key, pending := range m.inflight {
		if key.pageID == paths[0] || key.pageID == paths[1] {
			continue
		}
		if pending.kind == loadSourcePreload && !pending.requested {
			continue
		}
		delete(m.inflight, key)
		if key.tier == tierFull {
			delete(m.fullRequested, key.pageID)
		}
	}
	for _, queue := range [...]chan loadRequest{m.loadRequests, m.refineRequests} {
		// All producers and nextLoad hold mu. Re-queueing a retained
		// request cannot block or move it ahead of an earlier survivor.
		for range len(queue) {
			req := <-queue
			if m.owns(req) {
				queue <- req
			}
		}
	}
}

func (m *DefaultImageManager) setVisiblePaths(paths [2]pageID) {
	if paths != m.visiblePaths {
		m.trimHiddenLoads(paths)
	}
	m.visiblePaths = paths
	for key, img := range m.evictedVisible {
		if key.pageID == paths[0] || key.pageID == paths[1] {
			if key.tier != tierBudget {
				continue
			}
			full, ok := m.cachedImage(imgCacheKey{key.pageID, tierFull})
			if _, failed := displayImageFailure(full); !ok || failed {
				continue
			}
		}
		img.Deallocate()
		delete(m.evictedVisible, key)
		delete(m.fullRequested, key.pageID)
	}
}

// Reopening rereads pixels, failures and archive directories even when the names match.
func (m *DefaultImageManager) ReopenPaths(paths []ImagePath) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generation++
	m.cancelPreloads()
	m.setVisiblePaths([2]pageID{})
	m.cache.Purge()
	clear(m.sourceSizes)
	clear(m.fullRequested)
	clear(m.inflight)
	m.paths = paths
}

// getPath safely returns the ImagePath at index if available
func (m *DefaultImageManager) getPath(idx int) (ImagePath, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if idx < 0 || idx >= len(m.paths) {
		return ImagePath{}, false
	}
	return m.paths[idx], true
}

// Image loading functions

func (m *DefaultImageManager) loadImage(req loadRequest) (DisplayImage, loadTimings, error) {
	wanted := func() bool { return m.loadWanted(req) }
	var frame viewer.Frame
	var err error
	if req.source == loadSourcePreload {
		frame, err = viewer.DecodeAhead(m.archiveCache, req.path, req.hint, viewer.Options{}, wanted)
	} else {
		frame, err = viewer.Decode(m.archiveCache, req.path, req.hint, wanted)
	}
	timings := loadTimings{read: frame.Read, decode: frame.Decode}
	if !wanted() {
		return nil, timings, nil
	}
	if err != nil || frame.Pixels == nil {
		return nil, timings, err
	}
	start := time.Now()
	pixels := frame.TakeImage()
	if !wanted() {
		return nil, timings, nil
	}
	img, err := m.createEbitenImageFromDecoded(pixels, req.path.Path, frame.Info)
	timings.upload = time.Since(start)
	return img, timings, err
}

// applySourceDims records a decode's full source resolution (imgdecode.Info)
// onto img, so DisplayImage.SourceBounds reflects it even though the
// single-texture and tiled construction paths below don't otherwise see
// Info. tiledDisplayImage is the only DisplayImage this package builds, so
// the type assertion always succeeds for images built here.
func applySourceDims(img DisplayImage, info imgdecode.Info) {
	di, ok := img.(*tiledDisplayImage)
	if !ok || di == nil {
		return
	}
	di.sourceW = info.SourceWidth
	di.sourceH = info.SourceHeight
}

func (m *DefaultImageManager) createEbitenImageFromDecoded(src image.Image, origin string, info imgdecode.Info) (DisplayImage, error) {
	if src == nil {
		return nil, fmt.Errorf("decoded image is nil for %s", origin)
	}

	limit := int(m.maxImageDimension.Load())
	bounds := src.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	mode := textureplan.Choose(width, height, limit, runtime.GOOS == "windows")
	if mode == textureplan.Tiled {
		infoKV("cache", "image_tiling",
			"path", origin,
			"width", width,
			"height", height,
			"limit", limit,
			"tile_size", defaultTileSize,
		)
		tiled, err := createTiledDisplayImage(src, defaultTileSize)
		if err != nil {
			return nil, err
		}
		applySourceDims(tiled, info)
		return tiled, nil
	}

	texture, err := newEbitenImage(src, mode == textureplan.Dedicated)
	if err == nil {
		img := createDisplayImageFromEbitenImage(texture)
		applySourceDims(img, info)
		return img, nil
	}

	warnKV("cache", "image_single_texture_failed",
		"path", origin,
		"width", width,
		"height", height,
		"error", err,
		"fallback", "tiled",
	)
	tiled, err := createTiledDisplayImage(src, fallbackTileSize)
	if err != nil {
		return nil, err
	}
	applySourceDims(tiled, info)
	return tiled, nil
}

func newEbitenImage(src image.Image, unmanaged bool) (*ebiten.Image, error) {
	var img *ebiten.Image
	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		img = ebiten.NewImageFromImageWithOptions(src, &ebiten.NewImageFromImageOptions{Unmanaged: unmanaged})
	}()
	if recovered != nil {
		return nil, fmt.Errorf("creating ebiten image: %v", recovered)
	}
	return img, nil
}

func createTiledDisplayImage(src image.Image, tileSize int) (DisplayImage, error) {
	if tileSize <= 0 {
		tileSize = fallbackTileSize
	}
	coreTileSize := tileSize - 2*tileGutterSize
	if coreTileSize <= 0 {
		return nil, fmt.Errorf("tile size %d is too small for %d-pixel gutters", tileSize, tileGutterSize)
	}

	bounds := src.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid image bounds: %v", bounds)
	}

	result := &tiledDisplayImage{
		bounds: image.Rect(0, 0, width, height),
		tiles:  make([]DisplayTile, 0, ((width+coreTileSize-1)/coreTileSize)*((height+coreTileSize-1)/coreTileSize)),
	}

	// tileSize is the maximum texture dimension, including the
	// sampling gutter on every side. Keeping the texture at or below a
	// power-of-two boundary avoids a 2048-wide tile being rounded up to a
	// 4096-wide GPU texture just to accommodate its gutters.
	//
	// Ebiten copies pixels during upload. Reuse the same tightly packed
	// buffer for interior and edge tiles, sized for the largest actual tile.
	tileSrc := image.NewRGBA(image.Rect(0, 0, min(width, coreTileSize)+2*tileGutterSize, min(height, coreTileSize)+2*tileGutterSize))

	for y := 0; y < height; y += coreTileSize {
		tileH := min(coreTileSize, height-y)
		for x := 0; x < width; x += coreTileSize {
			tileW := min(coreTileSize, width-x)
			textureW := tileW + 2*tileGutterSize
			textureH := tileH + 2*tileGutterSize
			tileSrc.Rect = image.Rect(0, 0, textureW, textureH)
			tileSrc.Stride = 4 * textureW
			tileSrc.Pix = tileSrc.Pix[:tileSrc.Stride*textureH]

			sampleRect := image.Rect(
				bounds.Min.X+x-tileGutterSize,
				bounds.Min.Y+y-tileGutterSize,
				bounds.Min.X+x+tileW+tileGutterSize,
				bounds.Min.Y+y+tileH+tileGutterSize,
			)
			drawTileWithClampedGutter(tileSrc, src, sampleRect)

			tileImg, err := newUnmanagedEbitenImageFn(tileSrc)
			if err != nil {
				result.Deallocate()
				if tileSize > fallbackTileSize {
					return createTiledDisplayImage(src, fallbackTileSize)
				}
				return nil, err
			}
			result.tiles = append(result.tiles, DisplayTile{
				Image: tileImg,
				X:     x,
				Y:     y,
				W:     tileW,
				H:     tileH,
				SrcX:  tileGutterSize,
				SrcY:  tileGutterSize,
			})
		}
	}

	return result, nil
}

// drawTileWithClampedGutter copies srcRect into dst. The part of srcRect
// outside src.Bounds is filled by extending the nearest edge pixel, matching
// clamp-to-edge sampling at the outer boundary of the complete image.
func drawTileWithClampedGutter(dst *image.RGBA, src image.Image, srcRect image.Rectangle) {
	srcBounds := src.Bounds()
	clipped := srcRect.Intersect(srcBounds)
	dstMin := clipped.Min.Sub(srcRect.Min)
	dstRect := image.Rectangle{Min: dstMin, Max: dstMin.Add(clipped.Size())}
	imagedraw.Draw(dst, dstRect, src, clipped.Min, imagedraw.Src)

	for y := dstRect.Min.Y; y < dstRect.Max.Y; y++ {
		row := y * dst.Stride
		leftPixel := row + dstRect.Min.X*4
		for x := 0; x < dstRect.Min.X; x++ {
			copy(dst.Pix[row+x*4:row+x*4+4], dst.Pix[leftPixel:leftPixel+4])
		}

		rightPixel := row + (dstRect.Max.X-1)*4
		for x := dstRect.Max.X; x < dst.Bounds().Dx(); x++ {
			copy(dst.Pix[row+x*4:row+x*4+4], dst.Pix[rightPixel:rightPixel+4])
		}
	}

	rowBytes := dst.Bounds().Dx() * 4
	firstRow := dstRect.Min.Y * dst.Stride
	for y := 0; y < dstRect.Min.Y; y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+rowBytes], dst.Pix[firstRow:firstRow+rowBytes])
	}

	lastRow := (dstRect.Max.Y - 1) * dst.Stride
	for y := dstRect.Max.Y; y < dst.Bounds().Dy(); y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+rowBytes], dst.Pix[lastRow:lastRow+rowBytes])
	}
}

// newUnmanagedEbitenImageFn converts a tile's pixel buffer into an
// unmanaged ebiten image. It is a package variable (rather than a direct
// call to newUnmanagedEbitenImage) purely so tests can intercept the
// buffer that would be converted: reading a real ebiten.Image's pixels
// back requires an active Ebiten game loop, which isn't running under
// `go test`, so this is the only way to verify tile pixel content in a
// regression test.
var newUnmanagedEbitenImageFn = newUnmanagedEbitenImage

func newUnmanagedEbitenImage(src image.Image) (*ebiten.Image, error) {
	return newEbitenImage(src, true)
}
