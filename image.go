package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"nv/internal/imgdecode"

	"github.com/hajimehoshi/ebiten/v2"
	lru "github.com/hashicorp/golang-lru/v2"
)

type ImagePath struct {
	Path        string // Local file path or archive:entry format
	ArchivePath string // Empty for regular files, path to archive for entries
	EntryPath   string // Empty for regular files, path within archive for entries
}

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

// PreloadRequest represents a request to preload an image
type PreloadRequest struct {
	Index     int
	Direction NavigationDirection
}

// PreloadStats provides statistics about preloading
type PreloadStats struct {
	QueueSize     int
	LoadedCount   int
	FailedCount   int
	LastDirection NavigationDirection
}

const (
	defaultMaxImageDimension = 8192
	defaultTileSize          = 2048
	fallbackTileSize         = 1024
	tileGutterSize           = 1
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

// PreloadManager manages asynchronous image preloading
type PreloadManager struct {
	requestChan  chan PreloadRequest
	ctx          context.Context
	cancel       context.CancelFunc
	imageManager *DefaultImageManager
	mu           sync.RWMutex
	stats        PreloadStats
	maxPreload   int
	enabled      bool
}

// NewPreloadManager creates a new PreloadManager
func NewPreloadManager(imageManager *DefaultImageManager, maxPreload int) *PreloadManager {
	ctx, cancel := context.WithCancel(context.Background())
	pm := &PreloadManager{
		requestChan:  make(chan PreloadRequest, 100),
		ctx:          ctx,
		cancel:       cancel,
		imageManager: imageManager,
		maxPreload:   maxPreload,
		enabled:      true,
	}

	// Start worker goroutine
	go pm.worker()

	return pm
}

// SetEnabled enables or disables preloading
func (pm *PreloadManager) SetEnabled(enabled bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.enabled = enabled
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

// IsEnabled returns whether preloading is enabled
func (pm *PreloadManager) IsEnabled() bool {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.enabled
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

// Stop stops the preload manager
func (pm *PreloadManager) Stop() {
	pm.cancel()
	debugKV("cache", "preload_stop")
}

// StartPreload starts preloading images from the current index in the specified direction
func (pm *PreloadManager) StartPreload(currentIdx int, direction NavigationDirection) {
	if !pm.IsEnabled() {
		debugKV("cache", "preload_skip", "reason", "disabled", "idx", currentIdx, "direction", direction)
		return
	}

	// Clear the request channel to cancel any pending requests
	drained := 0
drain:
	for {
		select {
		case <-pm.requestChan:
			drained++
		default:
			break drain
		}
	}

	// Send new preload request
	select {
	case pm.requestChan <- PreloadRequest{Index: currentIdx, Direction: direction}:
		debugKV("cache", "preload_start",
			"idx", currentIdx,
			"direction", direction,
			"drained", drained,
		)
	default:
		debugKV("cache", "preload_skip",
			"reason", "request_channel_full",
			"idx", currentIdx,
			"direction", direction,
		)
	}
}

// worker runs the preload worker goroutine
func (pm *PreloadManager) worker() {
	for {
		select {
		case <-pm.ctx.Done():
			return
		case req := <-pm.requestChan:
			if pm.IsEnabled() {
				pm.processPreloadRequest(req)
			}
		}
	}
}

// processPreloadRequest processes a single preload request
func (pm *PreloadManager) processPreloadRequest(req PreloadRequest) {
	pm.mu.Lock()
	pm.stats.LastDirection = req.Direction
	pm.mu.Unlock()

	pathsCount := pm.imageManager.GetPathsCount()
	if pathsCount == 0 {
		return
	}

	indices := pm.calculatePreloadIndices(req.Index, req.Direction, pathsCount)
	debugKV("cache", "preload_plan",
		"idx", req.Index,
		"direction", req.Direction,
		"paths_count", pathsCount,
		"indices", indices,
	)

	for _, idx := range indices {
		select {
		case <-pm.ctx.Done():
			return
		default:
			pm.preloadImage(idx)
		}
	}
}

// calculatePreloadIndices calculates which image indices to preload
func (pm *PreloadManager) calculatePreloadIndices(currentIdx int, direction NavigationDirection, pathsCount int) []int {
	pm.mu.RLock()
	limit := pm.maxPreload
	pm.mu.RUnlock()
	var indices []int

	switch direction {
	case NavigationForward:
		// Preload forward
		for i := 1; i <= limit; i++ {
			idx := currentIdx + i
			if idx < pathsCount {
				indices = append(indices, idx)
			}
		}
	case NavigationBackward:
		// Preload backward
		for i := 1; i <= limit; i++ {
			idx := currentIdx - i
			if idx >= 0 {
				indices = append(indices, idx)
			}
		}
	case NavigationJump:
		// Preload both directions from jump point
		half := limit / 2

		// Forward
		for i := 1; i <= half; i++ {
			idx := currentIdx + i
			if idx < pathsCount {
				indices = append(indices, idx)
			}
		}

		// Backward
		for i := 1; i <= half; i++ {
			idx := currentIdx - i
			if idx >= 0 {
				indices = append(indices, idx)
			}
		}
	}

	return indices
}

// preloadImage loads a single image into cache if not already cached
func (pm *PreloadManager) preloadImage(idx int) {
	m := pm.imageManager
	m.mu.Lock()
	defer m.mu.Unlock()
	if idx < 0 || idx >= len(m.paths) {
		return
	}
	path := m.paths[idx]
	if _, ok := m.cachedImage(imgCacheKey{path.Path, tierFull}); ok {
		return
	}
	m.enqueueLoadRequest(path, requestTier(m.displayBudget), m.displayBudget, loadSourcePreload)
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

// imgCacheKey identifies one resolution tier of one image path in the
// cache. Keying by tier (rather than path alone) means a late-arriving
// budget-tier result can never clobber an already-cached full-resolution
// one -- they simply occupy different keys.
type imgCacheKey struct {
	path string
	tier resTier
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
	sourceSizes      map[string]image.Point
	visiblePaths     [2]string
	evictedVisible   map[imgCacheKey]DisplayImage
	cache            *lru.Cache[imgCacheKey, DisplayImage]
	mu               sync.RWMutex
	// displayBudget is the box the viewer currently shows images in,
	// published by SetDecodeBudget and read by the preload goroutine.
	// Guarded by mu.
	displayBudget     imgdecode.Hint
	preloadManager    *PreloadManager
	maxImageDimension atomic.Int64
	loadRequests      chan loadRequest
	preloadRequests   chan loadRequest
	// refineRequests carries EnsureResolution's tierFull escalations. It
	// is deliberately the lowest-priority queue (see asyncLoadWorker) and
	// small, since a refinement must never crowd out real navigation or
	// preload work.
	refineRequests chan loadRequest
	inflight       map[imgCacheKey]struct{}
	// fullRequested guards against refinement request storms: once a
	// path's tierFull load has been requested there is nothing more to
	// escalate to (tierFull is a single maximal target), so further
	// EnsureResolution calls for that path are no-ops until its cache
	// entries are evicted (see the cache's onEvicted callback).
	fullRequested      map[string]struct{}
	loadCtx            context.Context
	loadCancel         context.CancelFunc
	loadingPlaceholder DisplayImage
	asyncRefresh       atomic.Bool
	// archiveCache is owned exclusively by asyncLoadWorker; see the
	// ownership note on archiveHandleCache.
	archiveCache *archiveHandleCache
}

type loadRequest struct {
	generation uint64
	path       ImagePath
	cacheKey   imgCacheKey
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
// value in a field means that phase either didn't run (e.g. read on the
// plain-file path, which os.ReadFile inside imgdecode.DecodeFile does not
// expose separately) or hasn't been measured yet.
type loadTimings struct {
	read   time.Duration
	decode time.Duration
	upload time.Duration
}

// The caller holds mu for every cache mutation, including this callback.
func (m *DefaultImageManager) onEvict(key imgCacheKey, img DisplayImage) {
	if key.path == m.visiblePaths[0] || key.path == m.visiblePaths[1] {
		m.evictedVisible[key] = img
		return
	}
	delete(m.fullRequested, key.path)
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

// refineQueueCapacity is deliberately small: refinements are a background
// nicety, never a substitute for real navigation or preload work, so a
// backlog here should apply backpressure (via enqueueLoadRequest's
// queue-full skip) rather than accumulate.
const refineQueueCapacity = 4

func newDefaultImageManager(cacheSize, preloadCount int) *DefaultImageManager {
	loadCtx, loadCancel := context.WithCancel(context.Background())
	manager := &DefaultImageManager{
		paths:              []ImagePath{},
		loadRequests:       make(chan loadRequest, 8),
		preloadRequests:    make(chan loadRequest, preloadQueueCapacity(preloadCount)),
		refineRequests:     make(chan loadRequest, refineQueueCapacity),
		sourceSizes:        make(map[string]image.Point),
		evictedVisible:     make(map[imgCacheKey]DisplayImage),
		inflight:           make(map[imgCacheKey]struct{}),
		fullRequested:      make(map[string]struct{}),
		loadCtx:            loadCtx,
		loadCancel:         loadCancel,
		loadingPlaceholder: createLoadingPlaceholder(),
		archiveCache:       newArchiveHandleCache(),
	}
	cache, err := lru.NewWithEvict(cacheSize, manager.onEvict)
	if err != nil {
		errorKV("cache", "cache_create_failed", "requested_size", cacheSize, "error", err)
		cache, _ = lru.NewWithEvict(cacheSizeBound.def, manager.onEvict)
	}
	manager.cache = cache
	return manager
}

// SetMaxImageDimension updates the dimension threshold that switches decoded images to tiled rendering.
// A value of 0 uses the default threshold.
func (m *DefaultImageManager) SetMaxImageDimension(limit int) {
	if limit < 0 {
		limit = 0
	}
	m.maxImageDimension.Store(int64(limit))
}

// asyncLoadWorker drains loadRequests, preloadRequests, and refineRequests
// in strict priority order -- a real navigation load always wins over a
// preload, and a preload always wins over a background refinement -- by
// checking each queue non-blockingly before falling back to a blocking
// select across all of them (plus preloadRequests and loadRequests again,
// so a request that arrives while this goroutine was blocked isn't stuck
// behind a still-empty refineRequests wakeup).
func (m *DefaultImageManager) asyncLoadWorker() {
	defer m.archiveCache.closeAll()
	for {
		select {
		case <-m.loadCtx.Done():
			return
		default:
		}

		select {
		case req := <-m.loadRequests:
			m.processLoadRequest(req)
			continue
		default:
		}

		select {
		case req := <-m.loadRequests:
			m.processLoadRequest(req)
			continue
		case req := <-m.preloadRequests:
			m.processLoadRequest(req)
			continue
		default:
			select {
			case <-m.loadCtx.Done():
				return
			case req := <-m.loadRequests:
				m.processLoadRequest(req)
			case req := <-m.preloadRequests:
				m.processLoadRequest(req)
			case req := <-m.refineRequests:
				m.processLoadRequest(req)
			}
		}
	}
}

func (m *DefaultImageManager) processLoadRequest(req loadRequest) {
	start := time.Now()
	m.mu.Lock()
	if m.retryOnDequeue {
		m.asyncRefresh.Store(true)
		m.retryOnDequeue = false
	}
	current := req.generation == m.generation
	m.mu.Unlock()
	if !current {
		return
	}
	if req.generation != m.workerGeneration {
		m.archiveCache.closeAll()
		m.workerGeneration = req.generation
	}
	img, timings, err := m.loadImage(req.path, req.hint)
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

	if debugMode {
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		debugKV("cache", "cache_load_complete",
			"path", req.cacheKey.path,
			"tier", req.cacheKey.tier,
			"source", req.source,
			"cache_len", m.cache.Len(),
			"mem_mb", mem.Alloc/1024/1024,
		)
	}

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
	if req.generation != m.generation {
		if img != nil {
			img.Deallocate()
		}
		return false
	}
	delete(m.inflight, req.cacheKey)
	budgetKey := imgCacheKey{req.path.Path, tierBudget}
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
	m.sourceSizes[req.path.Path] = img.SourceBounds().Size()
	m.cache.Add(req.cacheKey, img)
	if err == nil && req.cacheKey.tier == tierFull {
		m.cache.Remove(budgetKey)
	}
	m.asyncRefresh.Store(true)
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
// in. Preloading happens on its own goroutine with no access to the viewer's
// zoom state, so without this it would warm the cache at full resolution
// while the display path asked for a budget-sized decode -- decoding the
// same page twice. The viewer updates this whenever the budget can change
// (see Game.checkDecodeBudget).
func (m *DefaultImageManager) SetDecodeBudget(hint imgdecode.Hint) {
	m.mu.Lock()
	m.displayBudget = hint
	m.mu.Unlock()
}

// queueFor picks the channel (and its debug name) a request of kind should
// be sent on. loadRequests > preloadRequests > refineRequests in priority;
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
	cacheKey := imgCacheKey{path: imagePath.Path, tier: tier}
	if _, ok := m.cachedImage(cacheKey); ok {
		debugKV("cache", "cache_enqueue_skip",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"reason", "already_cached",
		)
		return true
	}

	if _, exists := m.inflight[cacheKey]; exists {
		debugKV("cache", "cache_enqueue_skip",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"reason", "already_inflight",
		)
		return true
	}
	m.inflight[cacheKey] = struct{}{}

	req := loadRequest{generation: m.generation, path: imagePath, cacheKey: cacheKey, hint: hint, source: kind}
	queue, queueName := m.queueFor(kind)

	select {
	case <-m.loadCtx.Done():
		delete(m.inflight, cacheKey)
		debugKV("cache", "cache_enqueue_skip",
			"path", cacheKey.path,
			"tier", cacheKey.tier,
			"source", kind,
			"reason", "load_context_closed",
		)
	case queue <- req:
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
		delete(m.inflight, cacheKey)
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

func createLoadingPlaceholder() DisplayImage {
	img := ebiten.NewImage(200, 150)
	img.Fill(color.RGBA{45, 45, 45, 255})
	return createDisplayImageFromEbitenImage(img)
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
	m.mu.Unlock()
	debugKV("cache", "paths_replaced",
		"paths_count", len(paths),
		"cache_len", m.cache.Len(),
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
	if m.preloadManager != nil {
		m.preloadManager.Stop()
	}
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
	fullImg, fullOK := m.cachedImage(imgCacheKey{path: imagePath.Path, tier: tierFull})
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
	budgetImg, budgetOK := m.cachedImage(imgCacheKey{path: imagePath.Path, tier: tierBudget})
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
	if img, ok := m.cache.Get(key); ok {
		return img, true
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
	if _, ok := m.cachedImage(imgCacheKey{path.Path, tierFull}); ok {
		return
	}
	if img, ok := m.cachedImage(imgCacheKey{path.Path, tierBudget}); ok {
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
	if _, requested := m.fullRequested[path.Path]; requested {
		return
	}
	if m.enqueueLoadRequest(path, tierFull, imgdecode.Hint{}, loadSourceRefine) {
		m.fullRequested[path.Path] = struct{}{}
	}
}

func (m *DefaultImageManager) SourceSize(idx int) image.Point {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if idx < 0 || idx >= len(m.paths) {
		return image.Point{}
	}
	return m.sourceSizes[m.paths[idx].Path]
}

// SetVisiblePages runs between draws. Evicted textures stay available to both
// halves of a spread until the display moves off their pages.
func (m *DefaultImageManager) SetVisiblePages(left, right int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var paths [2]string
	for slot, idx := range [2]int{left, right} {
		if idx >= 0 && idx < len(m.paths) {
			paths[slot] = m.paths[idx].Path
		}
	}
	m.setVisiblePaths(paths)
}

func (m *DefaultImageManager) setVisiblePaths(paths [2]string) {
	m.visiblePaths = paths
	for key, img := range m.evictedVisible {
		if key.path == paths[0] || key.path == paths[1] {
			if key.tier != tierBudget {
				continue
			}
			full, ok := m.cachedImage(imgCacheKey{key.path, tierFull})
			if _, failed := displayImageFailure(full); !ok || failed {
				continue
			}
		}
		img.Deallocate()
		delete(m.evictedVisible, key)
		delete(m.fullRequested, key.path)
	}
}

// Reopening rereads pixels, failures and archive directories even when the names match.
func (m *DefaultImageManager) ReopenPaths(paths []ImagePath) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generation++
	m.setVisiblePaths([2]string{})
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

func (m *DefaultImageManager) loadImageFromBytes(data []byte, path string, hint imgdecode.Hint) (DisplayImage, loadTimings, error) {
	var timings loadTimings

	decodeStart := time.Now()
	decoded, info, err := imgdecode.DecodeBytesScaled(data, path, hint)
	timings.decode = time.Since(decodeStart)
	if err != nil {
		return nil, timings, fmt.Errorf("decoding %s: %v", path, err)
	}

	uploadStart := time.Now()
	img, err := m.createEbitenImageFromDecoded(decoded, path, info)
	timings.upload = time.Since(uploadStart)
	return img, timings, err
}

// loadImage decodes imagePath to hint -- the exact box loadRequest.hint
// carried from enqueue time (see its doc comment for the tierFull/tierBudget
// split).
func (m *DefaultImageManager) loadImage(imagePath ImagePath, hint imgdecode.Hint) (DisplayImage, loadTimings, error) {
	if imagePath.ArchivePath == "" {
		// imgdecode.DecodeFileScaled does its own os.ReadFile internally,
		// so read time isn't separable from decode time on this path;
		// read_ms stays zero here (see loadTimings doc comment).
		decodeStart := time.Now()
		decoded, info, err := imgdecode.DecodeFileScaled(imagePath.Path, hint)
		timings := loadTimings{decode: time.Since(decodeStart)}
		if err != nil {
			return nil, timings, fmt.Errorf("decoding %s: %v", imagePath.Path, err)
		}

		uploadStart := time.Now()
		img, err := m.createEbitenImageFromDecoded(decoded, imagePath.Path, info)
		timings.upload = time.Since(uploadStart)
		return img, timings, err
	}

	readStart := time.Now()
	data, err := m.archiveCache.readEntry(imagePath.ArchivePath, imagePath.EntryPath)
	readDur := time.Since(readStart)
	if err != nil {
		return nil, loadTimings{read: readDur}, err
	}

	img, timings, err := m.loadImageFromBytes(data, imagePath.EntryPath, hint)
	timings.read = readDur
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

	limit := m.preferredMaxDimension()
	bounds := src.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	if limit > 0 && (width > limit || height > limit) {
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

	img, err := newDisplayImageFromImage(src)
	if err == nil {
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

func newDisplayImageFromImage(src image.Image) (DisplayImage, error) {
	var img *ebiten.Image
	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		img = ebiten.NewImageFromImage(src)
	}()
	if recovered != nil {
		return nil, fmt.Errorf("creating ebiten image: %v", recovered)
	}
	return createDisplayImageFromEbitenImage(img), nil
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

	// tileSize is the maximum texture dimension, including a one-pixel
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
	var img *ebiten.Image
	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		img = ebiten.NewImageFromImageWithOptions(src, &ebiten.NewImageFromImageOptions{Unmanaged: true})
	}()
	if recovered != nil {
		return nil, fmt.Errorf("creating tiled ebiten image: %v", recovered)
	}
	return img, nil
}

func (m *DefaultImageManager) preferredMaxDimension() int {
	if cfg := int(m.maxImageDimension.Load()); cfg > 0 {
		return cfg
	}
	if size, ok := queryEbitenMaxImageSize(); ok && size > 0 {
		return size
	}
	return defaultMaxImageDimension
}

func queryEbitenMaxImageSize() (int, bool) {
	// Current Ebiten stable releases do not expose the texture limit.
	// Return false so that callers fall back to configuration-driven limits.
	return 0, false
}

// File collection functions

// Enumeration uses a short-lived handle independent of the decode worker.
func appendArchiveImages(images []ImagePath, archivePath string) []ImagePath {
	handle, err := openArchiveHandle(archivePath)
	if err != nil {
		warnKV("collection", "archive_skipped", "path", archivePath, "error", err)
		return images
	}
	defer handle.Close()

	start := len(images)
	for _, entry := range handle.Entries() {
		if !entry.IsDir && isSupportedExt(entry.Name) {
			images = append(images, ImagePath{
				Path:        archivePath + ":" + entry.Name,
				ArchivePath: archivePath,
				EntryPath:   entry.Name,
			})
		}
	}
	debugKV("collection", "archive_processed", "archive_path", archivePath, "entries", len(images)-start)
	return images
}

// collectImagesFromSameDirectory collects image files from the same directory as the given file
// Does not include archives or subdirectories - only image files in the same directory
func collectImagesFromSameDirectory(filePath string, sortMethod int) ([]ImagePath, error) {
	// Get the directory of the file
	dir := filepath.Dir(filePath)

	// Read directory contents
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory %s: %v", dir, err)
	}

	var images []ImagePath
	for _, entry := range entries {
		if entry.IsDir() {
			continue // Skip directories
		}

		fullPath := filepath.Join(dir, entry.Name())

		// Only collect image files, not archives
		if isSupportedExt(fullPath) {
			images = append(images, ImagePath{
				Path:        fullPath,
				ArchivePath: "",
				EntryPath:   "",
			})
		}
	}

	// Sort the images
	GetSortStrategy(sortMethod).SortInPlace(images)
	debugKV("collection", "collect_same_directory_complete",
		"file_path", filePath,
		"directory", dir,
		"sort_method", sortMethod,
		"paths_count", len(images),
	)
	return images, nil
}

func collectImages(args []string, sortMethod int) ([]ImagePath, error) {
	var list []ImagePath
	strategy := GetSortStrategy(sortMethod)
	for _, p := range args {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			start := len(list)
			archiveCount := 0
			err := filepath.Walk(p, func(path string, fi os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				if fi.IsDir() {
					return nil
				}
				if isSupportedExt(path) {
					list = append(list, ImagePath{
						Path:        path,
						ArchivePath: "",
						EntryPath:   "",
					})
				} else if isArchiveExt(path) {
					archiveCount++
					list = appendArchiveImages(list, path)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			strategy.SortInPlace(list[start:])
			debugKV("collection", "collect_directory_complete",
				"path", p,
				"sort_method", sortMethod,
				"paths_count", len(list)-start,
				"archives_seen", archiveCount,
			)
		} else {
			if isSupportedExt(p) {
				list = append(list, ImagePath{
					Path:        p,
					ArchivePath: "",
					EntryPath:   "",
				})
			} else if isArchiveExt(p) {
				start := len(list)
				list = appendArchiveImages(list, p)
				strategy.SortInPlace(list[start:])
			}
		}
	}

	debugKV("collection", "collect_complete",
		"args_count", len(args),
		"sort_method", sortMethod,
		"paths_count", len(list),
	)
	return list, nil
}
