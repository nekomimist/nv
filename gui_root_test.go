package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"

	"nv/internal/imgdecode"
)

func TestGUI_NavigateSingleUsesActionSemantics(t *testing.T) {
	images := []DisplayImage{
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
	}
	manager := &stubImageManager{
		paths: []ImagePath{
			{Path: "1.png"},
			{Path: "2.png"},
			{Path: "3.png"},
			{Path: "4.png"},
		},
		images: images,
	}
	g := &Game{
		imageManager:    manager,
		bookMode:        true,
		displayContent:  &DisplayContent{LeftImage: images[0], RightImage: images[1]},
		zoomState:       NewZoomState(),
		config:          Config{AspectRatioThreshold: 1.5},
		currentLogicalW: 800,
		currentLogicalH: 600,
	}

	g.NavigateNextSingle()

	if g.idx != 1 {
		t.Fatalf("NavigateNextSingle moved to %d, want 1", g.idx)
	}
	if len(manager.preloadDirections) != 1 || manager.preloadDirections[0] != NavigationForward {
		t.Fatalf("unexpected preload directions: %v", manager.preloadDirections)
	}
}

func TestGUI_NavigateNextKeepsSpreadBehavior(t *testing.T) {
	images := []DisplayImage{
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
	}
	manager := &stubImageManager{
		paths: []ImagePath{
			{Path: "1.png"},
			{Path: "2.png"},
			{Path: "3.png"},
			{Path: "4.png"},
		},
		images: images,
	}
	g := &Game{
		imageManager:    manager,
		bookMode:        true,
		displayContent:  &DisplayContent{LeftImage: images[0], RightImage: images[1]},
		zoomState:       NewZoomState(),
		config:          Config{AspectRatioThreshold: 1.5},
		currentLogicalW: 800,
		currentLogicalH: 600,
	}

	g.calculateDisplayContent()
	g.renderer = NewRenderer(g)
	g.Draw(ebiten.NewImage(800, 600))
	g.NavigateNext()

	if g.idx != 2 {
		t.Fatalf("NavigateNext moved to %d, want 2", g.idx)
	}
}

func TestGUI_CalculateDisplayContentUsesNavigationPlan(t *testing.T) {
	tests := []struct {
		name               string
		rightToLeft        bool
		leftW, leftH       int
		rightW, rightH     int
		expectedActual     int
		expectedLeftIndex  int
		expectedRightIndex int
		expectedLeftPage   int
		expectedRightPage  int
	}{
		{"Compatible LTR spread", false, 100, 150, 100, 150, 2, 0, 1, 1, 2},
		{"Compatible RTL spread", true, 100, 150, 100, 150, 2, 1, 0, 2, 1},
		{"Incompatible fallback to single", false, 100, 150, 300, 100, 1, 0, -1, 1, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			images := []DisplayImage{
				testDisplayImage(tt.leftW, tt.leftH),
				testDisplayImage(tt.rightW, tt.rightH),
			}
			manager := &stubImageManager{
				paths: []ImagePath{
					{Path: "left.png"},
					{Path: "right.png"},
				},
				images: images,
			}
			g := &Game{
				imageManager: manager,
				bookMode:     true,
				config: Config{
					AspectRatioThreshold: 1.5,
					RightToLeft:          tt.rightToLeft,
				},
				zoomState: NewZoomState(),
			}

			g.calculateDisplayContent()

			if g.displayContent == nil {
				t.Fatal("expected display content")
			}
			if g.displayContent.Metadata.ActualImages != tt.expectedActual {
				t.Fatalf("actual images = %d, want %d", g.displayContent.Metadata.ActualImages, tt.expectedActual)
			}
			if g.displayContent.Metadata.LeftPage != tt.expectedLeftPage || g.displayContent.Metadata.RightPage != tt.expectedRightPage {
				t.Fatalf("unexpected pages: got left=%d right=%d want left=%d right=%d",
					g.displayContent.Metadata.LeftPage,
					g.displayContent.Metadata.RightPage,
					tt.expectedLeftPage,
					tt.expectedRightPage,
				)
			}

			expectedLeft := manager.images[tt.expectedLeftIndex]
			if g.displayContent.LeftImage != expectedLeft {
				t.Fatalf("unexpected left image index: got %p want %p", g.displayContent.LeftImage, expectedLeft)
			}

			if tt.expectedRightIndex < 0 {
				if g.displayContent.RightImage != nil {
					t.Fatalf("expected nil right image, got %p", g.displayContent.RightImage)
				}
			} else {
				expectedRight := manager.images[tt.expectedRightIndex]
				if g.displayContent.RightImage != expectedRight {
					t.Fatalf("unexpected right image index: got %p want %p", g.displayContent.RightImage, expectedRight)
				}
			}
		})
	}
}

func TestGUI_BuildPageNumberStringUsesScreenOrder(t *testing.T) {
	tests := []struct {
		name     string
		metadata DisplayMetadata
		expected string
	}{
		{
			name: "single page",
			metadata: DisplayMetadata{
				LeftPage:     3,
				TotalPages:   10,
				ActualImages: 1,
			},
			expected: "3 / 10",
		},
		{
			name: "ltr spread",
			metadata: DisplayMetadata{
				LeftPage:     3,
				RightPage:    4,
				TotalPages:   10,
				ActualImages: 2,
			},
			expected: "3→4 / 10",
		},
		{
			name: "rtl spread",
			metadata: DisplayMetadata{
				LeftPage:     4,
				RightPage:    3,
				TotalPages:   10,
				ActualImages: 2,
			},
			expected: "4←3 / 10",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &Game{
				displayContent: &DisplayContent{Metadata: tt.metadata},
			}
			r := NewRenderer(g)

			if got := r.buildPageNumberString(); got != tt.expected {
				t.Fatalf("buildPageNumberString() = %q, want %q", got, tt.expected)
			}
		})
	}
}

func TestGUI_ToggleReadingDirectionRecalculatesDisplayContent(t *testing.T) {
	images := []DisplayImage{
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
	}
	manager := &stubImageManager{
		paths: []ImagePath{
			{Path: "1.png"},
			{Path: "2.png"},
		},
		images: images,
	}
	g := &Game{
		imageManager: manager,
		bookMode:     true,
		config: Config{
			AspectRatioThreshold: 1.5,
			RightToLeft:          false,
		},
		zoomState: NewZoomState(),
	}

	g.calculateDisplayContent()
	if g.displayContent == nil || g.displayContent.LeftImage != images[0] || g.displayContent.RightImage != images[1] {
		t.Fatalf("unexpected initial display content: %+v", g.displayContent)
	}

	g.ToggleReadingDirection()

	if !g.config.RightToLeft {
		t.Fatal("expected RightToLeft to be enabled")
	}
	if g.displayContent == nil {
		t.Fatal("expected display content after toggling reading direction")
	}
	if g.displayContent.LeftImage != images[1] || g.displayContent.RightImage != images[0] {
		t.Fatalf("expected images to swap after toggling reading direction, got left=%p right=%p", g.displayContent.LeftImage, g.displayContent.RightImage)
	}
	if g.displayContent.Metadata.LeftPage != 2 || g.displayContent.Metadata.RightPage != 1 {
		t.Fatalf("unexpected page order after toggle: %+v", g.displayContent.Metadata)
	}
}

func TestGUI_MarkCurrentAsPreJoinedSpreadBreaksCurrentPair(t *testing.T) {
	images := []DisplayImage{
		testDisplayImage(200, 150),
		testDisplayImage(210, 150),
	}
	manager := &stubImageManager{
		paths: []ImagePath{
			{Path: "left.png"},
			{Path: "right.png"},
		},
		images: images,
	}
	g := &Game{
		imageManager: manager,
		bookMode:     true,
		config: Config{
			AspectRatioThreshold: 1.5,
		},
		zoomState: NewZoomState(),
	}

	g.calculateDisplayContent()
	if g.displayContent == nil || g.displayContent.Metadata.ActualImages != 2 {
		t.Fatalf("expected initial pair, got %+v", g.displayContent)
	}

	g.MarkCurrentAsPreJoinedSpread()

	if len(g.learnedSpreadAspects) != 2 {
		t.Fatalf("expected two learned spread aspects, got %v", g.learnedSpreadAspects)
	}
	if g.displayContent == nil || g.displayContent.Metadata.ActualImages != 1 {
		t.Fatalf("expected single-page fallback after learning spread, got %+v", g.displayContent)
	}
	if g.displayContent.RightImage != nil {
		t.Fatalf("expected no right image after learning spread, got %p", g.displayContent.RightImage)
	}
}

func TestGUI_ImageManager(t *testing.T) {
	paths := []ImagePath{
		{Path: "1.jpg"},
		{Path: "2.jpg"},
		{Path: "3.jpg"},
		{Path: "4.jpg"},
		{Path: "5.jpg"},
	}

	imageManager := NewImageManager(4)
	imageManager.SetPaths(paths)

	if count := imageManager.GetPathsCount(); count != 5 {
		t.Errorf("Expected paths count 5, got %d", count)
	}

	leftImg, rightImg := imageManager.GetBookModeImages(0, false, imgdecode.Hint{}, imgdecode.Hint{})
	if leftImg != nil || rightImg != nil {
		t.Logf("Images are nil as expected (no actual image files)")
	}
}

func TestGUI_ImageManagerPreloadQueueCapacity(t *testing.T) {
	tests := []struct {
		name         string
		preloadCount int
		wantCap      int
	}{
		{name: "below_floor", preloadCount: 1, wantCap: 8},
		{name: "at_floor", preloadCount: 8, wantCap: 8},
		{name: "above_floor", preloadCount: 16, wantCap: 16},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := NewImageManagerWithPreload(4, tt.preloadCount, true).(*DefaultImageManager)
			t.Cleanup(func() {
				manager.StopPreload()
			})

			if got := cap(manager.preloadRequests); got != tt.wantCap {
				t.Fatalf("cap(preloadRequests) = %d, want %d", got, tt.wantCap)
			}
		})
	}
}

func TestGUI_ImageManagerPlainConstructorKeepsPreloadQueueFloor(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	if got, want := cap(manager.preloadRequests), 8; got != want {
		t.Fatalf("cap(preloadRequests) = %d, want %d", got, want)
	}
}

// deallocateTrackingDisplayImage wraps a DisplayImage to record whether
// Deallocate was called, so a test can observe the tiered cache's evict
// callback actually running (rather than just the entry disappearing from
// the cache).
type deallocateTrackingDisplayImage struct {
	DisplayImage
	deallocated *bool
}

func (d *deallocateTrackingDisplayImage) Deallocate() {
	*d.deallocated = true
	d.DisplayImage.Deallocate()
}

// reducedDisplayImage wraps a DisplayImage to report a SourceBounds larger
// than Bounds, simulating a genuinely reduced budget-tier decode (as a real
// JPEG/WebP native decode would produce) without needing a native-decode
// build in these tests.
type reducedDisplayImage struct {
	DisplayImage
	sourceBounds image.Rectangle
}

func (r *reducedDisplayImage) SourceBounds() image.Rectangle {
	return r.sourceBounds
}

func TestGUI_GetImageReturnsBudgetTierInsteadOfPlaceholder(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	path := ImagePath{Path: "budget-only.png"}
	manager.SetPaths([]ImagePath{path})

	budgetImg := testDisplayImage(40, 30)
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)

	got := manager.GetImage(0, imgdecode.Hint{})
	if got != budgetImg {
		t.Fatalf("GetImage() = %v, want the cached budget-tier image", got)
	}
	if got == manager.loadingPlaceholder {
		t.Fatal("GetImage() returned the loading placeholder despite a cached budget-tier image with real pixels")
	}
}

func TestGUI_GetImageTierFullWinsOverTierBudget(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	path := ImagePath{Path: "both-tiers.png"}
	manager.SetPaths([]ImagePath{path})

	budgetImg := testDisplayImage(40, 30)
	fullImg := testDisplayImage(400, 300)
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierFull}, fullImg)

	got := manager.GetImage(0, imgdecode.Hint{})
	if got != fullImg {
		t.Fatalf("GetImage() = %v, want the full-tier image to win over the budget-tier one", got)
	}
}

func TestGUI_GetImageKeepsBudgetTierWhenFullTierFailed(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	path := ImagePath{Path: "failed-refinement.png"}
	manager.SetPaths([]ImagePath{path})

	budgetImg := testDisplayImage(40, 30)
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)
	manager.storeImage(
		imgCacheKey{path: path.Path, tier: tierFull},
		newFailedDisplayImage(path.Path, fmt.Errorf("full decode failed")),
	)

	got := manager.GetImage(0, imgdecode.Hint{})
	if got != budgetImg {
		t.Fatalf("GetImage() = %v, want the usable budget-tier image", got)
	}
}

func TestGUI_FailedRefinementDoesNotEvictSingleEntryBudgetCache(t *testing.T) {
	manager := NewImageManager(1).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	path := ImagePath{Path: filepath.Join(t.TempDir(), "missing.png")}
	manager.SetPaths([]ImagePath{path})
	budgetImg := testDisplayImage(40, 30)
	budgetKey := imgCacheKey{path: path.Path, tier: tierBudget}
	manager.storeImage(budgetKey, budgetImg)

	manager.processLoadRequest(loadRequest{
		path:     path,
		cacheKey: imgCacheKey{path: path.Path, tier: tierFull},
		source:   loadSourceRefine,
	})

	got, ok := manager.cache.Peek(budgetKey)
	if !ok || got.image != budgetImg {
		t.Fatalf("budget cache entry after failed refinement = (%v, %v), want original image", got, ok)
	}
	if _, ok := manager.cache.Peek(imgCacheKey{path: path.Path, tier: tierFull}); ok {
		t.Fatal("failed refinement was cached over a usable budget image")
	}
}

func TestGUI_FailedDisplayImageCarriesMessageWithoutTexture(t *testing.T) {
	img := newFailedDisplayImage("broken.webp", fmt.Errorf("unsupported bitstream"))
	failure, ok := displayImageFailure(img)
	if !ok {
		t.Fatal("displayImageFailure() did not recognize failed display image")
	}
	if failure.Source != "broken.webp" || failure.Message != "unsupported bitstream" {
		t.Fatalf("unexpected failure metadata: %+v", failure)
	}
	if img.TileCount() != 0 || len(img.Tiles()) != 0 {
		t.Fatalf("failed display image allocated render tiles: count=%d tiles=%v", img.TileCount(), img.Tiles())
	}
	if got := img.Bounds(); got != image.Rect(0, 0, 400, 300) {
		t.Fatalf("failure bounds = %v, want 400x300 fallback", got)
	}
}

func TestGUI_TierFullLandingRemovesTierBudgetEntry(t *testing.T) {
	fixture := requireFixture(t, filepath.Join("test_images", "debian-logo.png"))

	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	imagePath := ImagePath{Path: fixture}
	manager.SetPaths([]ImagePath{imagePath})
	manager.SetVisiblePages(0, -1)

	deallocated := false
	budgetKey := imgCacheKey{path: imagePath.Path, tier: tierBudget}
	manager.storeImage(budgetKey, &deallocateTrackingDisplayImage{
		DisplayImage: testDisplayImage(10, 10),
		deallocated:  &deallocated,
	})

	// Simulate a tierFull decode landing, as processLoadRequest does on
	// the async load worker after a real decode succeeds.
	fullKey := imgCacheKey{path: imagePath.Path, tier: tierFull}
	manager.processLoadRequest(loadRequest{path: imagePath, cacheKey: fullKey, source: loadSourceAsync})

	if _, ok := manager.cache.Peek(budgetKey); ok {
		t.Fatal("expected the budget-tier entry to be removed once the full-tier decode landed")
	}
	if deallocated {
		t.Fatal("worker deallocated the visible budget image during refinement")
	}
	manager.SetVisiblePages(0, -1)
	if !deallocated {
		t.Fatal("budget pixels survived the switch to the full image")
	}
	if _, ok := manager.cache.Peek(fullKey); !ok {
		t.Fatal("expected the full-tier entry to be present after processLoadRequest")
	}
}

func TestGUI_VisibleSpreadSurvivesEviction(t *testing.T) {
	m := newDefaultImageManager(1, 0)
	t.Cleanup(m.StopPreload)
	pages := []ImagePath{{Path: "left"}, {Path: "right"}, {Path: "preload"}}
	m.SetPaths(pages)
	m.SetVisiblePages(0, 1)
	left, right := testDisplayImage(4, 6), testDisplayImage(4, 6)
	m.storeImage(imgCacheKey{"left", tierFull}, left)
	m.storeImage(imgCacheKey{"right", tierFull}, right)
	m.storeImage(imgCacheKey{"preload", tierFull}, testDisplayImage(4, 6))
	if m.GetImage(0, imgdecode.Hint{}) != left || m.GetImage(1, imgdecode.Hint{}) != right || left.TileCount() != 1 || right.TileCount() != 1 {
		t.Fatal("preload evicted a visible page from the spread")
	}
	m.SetVisiblePages(2, -1)
	if left.TileCount() != 0 || right.TileCount() != 0 {
		t.Fatal("displaced pages survived the move to a new spread")
	}
}

func TestGUI_BookModeSkipsUnknownNeighborOfLongStrip(t *testing.T) {
	m := queuedManager(t, []ImagePath{{Path: "strip.png"}, {Path: "unknown.jxl"}})
	m.SetVisiblePages(0, -1)
	m.publishLoadResult(loadRequest{path: m.paths[0], cacheKey: imgCacheKey{"strip.png", tierFull}}, texturePage(100, 800), nil)
	g := &Game{imageManager: m, config: defaultConfig(), bookMode: true, zoomState: NewZoomState()}
	g.calculateDisplayContent()
	if g.displayContent.Metadata.ActualImages != 1 || len(m.loadRequests) != 0 {
		t.Fatal("page that must stand alone triggered an unnecessary foreground decode")
	}
}

func TestGUI_BookModeLoadsUnknownNeighborWhenPreloadIsOff(t *testing.T) {
	m := newDefaultImageManager(1, 0)
	t.Cleanup(m.StopPreload)
	paths := []ImagePath{{Path: "one"}, {Path: "two"}}
	m.SetPaths(paths)
	m.SetVisiblePages(0, -1)
	portrait := testDisplayImage(60, 100)
	m.publishLoadResult(loadRequest{path: paths[0], cacheKey: imgCacheKey{"one", tierFull}}, portrait, nil)
	g := &Game{imageManager: m, config: defaultConfig(), bookMode: true, zoomState: NewZoomState()}
	g.calculateDisplayContent()
	if g.displayContent.Metadata.ActualImages != 1 || len(m.loadRequests) != 1 {
		t.Fatal("provisional single page failed to request the unknown neighbor")
	}
	req := <-m.loadRequests
	if req.path != paths[1] {
		t.Fatalf("requested %v, want neighbor", req.path)
	}
	neighbor := testDisplayImage(60, 100)
	m.publishLoadResult(req, neighbor, nil)
	g.calculateDisplayContent()
	if g.displayContent.LeftImage != portrait || g.displayContent.RightImage != neighbor || len(m.loadRequests) != 0 {
		t.Fatal("matching neighbor did not complete the spread with a one-entry cache")
	}
}

func TestGUI_RefinementUsesContainedSizeAndRetriesAfterQueueFills(t *testing.T) {
	m := newDefaultImageManager(1, 0)
	t.Cleanup(m.StopPreload)
	path := ImagePath{Path: "portrait.jpg"}
	m.SetPaths([]ImagePath{path})
	img := &reducedDisplayImage{DisplayImage: testDisplayImage(450, 675), sourceBounds: image.Rect(0, 0, 1200, 1800)}
	m.storeImage(imgCacheKey{path.Path, tierBudget}, img)
	m.GetImage(0, imgdecode.Hint{MaxWidth: 800, MaxHeight: 600})
	if len(m.refineRequests) != 0 {
		t.Fatal("fit-window escalated a sufficient portrait decode")
	}
	for len(m.refineRequests) < cap(m.refineRequests) {
		m.refineRequests <- loadRequest{generation: m.generation + 1}
	}
	m.GetImage(0, imgdecode.Hint{})
	m.processLoadRequest(<-m.refineRequests)
	if !m.ConsumeAsyncRefresh() {
		t.Fatal("queue space became available without waking the display")
	}
	m.GetImage(0, imgdecode.Hint{})
	if _, ok := m.inflight[imgCacheKey{path.Path, tierFull}]; !ok {
		t.Fatal("manual zoom did not retry the full-resolution request")
	}
}

func TestGUI_ReopenRetriesFailedPathAndIgnoresOldRequests(t *testing.T) {
	m := newDefaultImageManager(1, 0)
	t.Cleanup(m.StopPreload)
	path := ImagePath{Path: filepath.Join(t.TempDir(), "page.png")}
	pages := []ImagePath{path}
	m.SetPaths(pages)
	m.GetImage(0, imgdecode.Hint{})
	old := <-m.loadRequests
	m.processLoadRequest(old)
	if _, failed := displayImageFailure(m.GetImage(0, imgdecode.Hint{})); !failed {
		t.Fatal("expected a cached load failure")
	}

	copyFileForTest(t, requireFixture(t, filepath.Join("test_images", "debian-logo.png")), path.Path)
	m.SetPaths(pages)
	if _, failed := displayImageFailure(m.GetImage(0, imgdecode.Hint{})); !failed {
		t.Fatal("sorting discarded the cache")
	}
	m.ReopenPaths(pages)
	if m.SourceSize(0) != (image.Point{}) || m.GetImage(0, imgdecode.Hint{}) != m.loadingPlaceholder {
		t.Fatal("explicit reopen retained the old entry")
	}
	m.processLoadRequest(old)
	stalePixels := testDisplayImage(4, 4)
	if m.publishLoadResult(old, stalePixels, nil) || stalePixels.TileCount() != 0 {
		t.Fatal("an old decode completing after reopen retained stale pixels")
	}
	if m.cache.Len() != 0 || len(m.inflight) != 1 {
		t.Fatal("stale request affected the new collection")
	}
	m.processLoadRequest(<-m.loadRequests)
	if img := m.GetImage(0, imgdecode.Hint{}); img.TileCount() == 0 || img == m.loadingPlaceholder || m.SourceSize(0) != img.SourceBounds().Size() {
		t.Fatal("reopen did not decode the replacement file")
	}
}

func TestGUI_EnsureResolutionNoopWhenAlreadyMaximal(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	path := ImagePath{Path: "already-maximal.png"}
	manager.SetPaths([]ImagePath{path})

	// SourceBounds() == Bounds() here (testDisplayImage mirrors Bounds),
	// i.e. imgdecode.Info.Reduced == false: no higher-resolution version
	// exists, so EnsureResolution must not escalate even though this
	// image is smaller than the hint below.
	budgetImg := testDisplayImage(40, 30)
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)

	manager.EnsureResolution(0, imgdecode.Hint{MaxWidth: 400, MaxHeight: 300})

	if got := len(manager.refineRequests); got != 0 {
		t.Fatalf("refineRequests queued = %d, want 0 (SourceBounds() == Bounds() must suppress escalation)", got)
	}
	manager.mu.Lock()
	_, requested := manager.fullRequested[path.Path]
	manager.mu.Unlock()
	if requested {
		t.Fatal("expected fullRequested to remain unset when nothing was escalated")
	}
}

func TestGUI_EnsureResolutionAlreadyRequestedGuardSuppressesRepeats(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	// A path that does not exist on disk: any refinement the worker
	// happens to dequeue while this test runs will fail to decode, and a
	// failed refinement must not clear the fullRequested guard (only
	// eviction does) -- see processLoadRequest.
	path := ImagePath{Path: "reduced-repeat.png"}
	manager.SetPaths([]ImagePath{path})

	budgetImg := &reducedDisplayImage{
		DisplayImage: testDisplayImage(40, 30),
		sourceBounds: image.Rect(0, 0, 400, 300),
	}
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)

	hint := imgdecode.Hint{MaxWidth: 400, MaxHeight: 300}

	manager.EnsureResolution(0, hint)
	manager.mu.Lock()
	_, requestedAfterFirst := manager.fullRequested[path.Path]
	manager.mu.Unlock()
	if !requestedAfterFirst {
		t.Fatal("expected fullRequested to be set after the first EnsureResolution call")
	}

	// ensureResolution checks fullRequested before ever touching the
	// refine queue, so repeated calls must not re-arm it.
	manager.EnsureResolution(0, hint)
	manager.EnsureResolution(0, hint)

	manager.mu.Lock()
	_, stillRequested := manager.fullRequested[path.Path]
	manager.mu.Unlock()
	if !stillRequested {
		t.Fatal("expected fullRequested guard to remain set across repeated EnsureResolution calls")
	}
}

func TestGUI_CreateDisplayImageTilesWhenOverLimit(t *testing.T) {
	manager := NewImageManager(1).(*DefaultImageManager)
	manager.SetMaxImageDimension(3)
	t.Cleanup(func() {
		manager.StopPreload()
	})

	src := image.NewNRGBA(image.Rect(0, 0, defaultTileSize+1, 4))
	info := imgdecode.Info{
		Width: defaultTileSize + 1, Height: 4,
		SourceWidth: defaultTileSize + 1, SourceHeight: 4,
	}
	img, err := manager.createEbitenImageFromDecoded(src, "large.png", info)
	if err != nil {
		t.Fatalf("createEbitenImageFromDecoded() error = %v", err)
	}
	t.Cleanup(img.Deallocate)

	if got, want := img.Bounds().Dx(), defaultTileSize+1; got != want {
		t.Fatalf("width = %d, want %d", got, want)
	}
	if got, want := img.Bounds().Dy(), 4; got != want {
		t.Fatalf("height = %d, want %d", got, want)
	}
	if img.TileCount() <= 1 {
		t.Fatalf("expected tiled image, got %d tile(s)", img.TileCount())
	}
}

// TestGUI_CreateTiledDisplayImageTilesHaveDistinctContentAndGutters guards
// both the reusable scratch buffer and the sampling gutters around each tile.
//
// Reading pixels back from a real *ebiten.Image (e.g. via Image.At) requires
// an active Ebiten game loop, which isn't running under `go test` here, so
// this intercepts newUnmanagedEbitenImageFn to capture (a copy of) each
// tile's pixel buffer at the exact point production code would hand it off
// for conversion -- which is what buffer reuse and gutter generation must
// get right.
func TestGUI_CreateTiledDisplayImageTilesHaveDistinctContentAndGutters(t *testing.T) {
	const (
		tileSize = 4 + 2*tileGutterSize
		width    = 10
		height   = 6
	)
	coreTileSize := tileSize - 2*tileGutterSize
	srcBounds := image.Rect(11, 17, 11+width, 17+height)
	src := image.NewNRGBA(srcBounds)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			src.SetNRGBA(srcBounds.Min.X+x, srcBounds.Min.Y+y, color.NRGBA{
				R: uint8(17*x + 3),
				G: uint8(29*y + 5),
				B: uint8(x + 7*y),
				A: 255,
			})
		}
	}

	type capturedTile struct {
		w, h, stride int
		pix          []byte
	}
	var captured []capturedTile

	originalConverter := newUnmanagedEbitenImageFn
	newUnmanagedEbitenImageFn = func(tileSrc image.Image) (*ebiten.Image, error) {
		rgba := tileSrc.(*image.RGBA)
		b := rgba.Bounds()
		captured = append(captured, capturedTile{
			w:      b.Dx(),
			h:      b.Dy(),
			stride: rgba.Stride,
			pix:    append([]byte(nil), rgba.Pix...), // copy: scratch buffer may be reused next iteration
		})
		return originalConverter(tileSrc)
	}
	t.Cleanup(func() {
		newUnmanagedEbitenImageFn = originalConverter
	})

	result, err := createTiledDisplayImage(src, tileSize)
	if err != nil {
		t.Fatalf("createTiledDisplayImage() error = %v", err)
	}
	t.Cleanup(result.Deallocate)

	tiles := result.Tiles()
	wantTileCount := ((width + coreTileSize - 1) / coreTileSize) * ((height + coreTileSize - 1) / coreTileSize)
	if len(tiles) != wantTileCount || len(captured) != wantTileCount {
		t.Fatalf("got %d tile(s) and %d captured buffer(s), want %d each", len(tiles), len(captured), wantTileCount)
	}

	coverage := make([]int, width*height)
	for i, tile := range tiles {
		c := captured[i]

		wantW := min(coreTileSize, width-tile.X)
		wantH := min(coreTileSize, height-tile.Y)
		if tile.W != wantW || tile.H != wantH || tile.SrcX != tileGutterSize || tile.SrcY != tileGutterSize {
			t.Fatalf("tile[%d] = %+v, want W=%d H=%d Src=(%d,%d)", i, tile, wantW, wantH, tileGutterSize, tileGutterSize)
		}
		if c.w != tile.W+2*tileGutterSize || c.h != tile.H+2*tileGutterSize {
			t.Fatalf("captured tile[%d] size = %dx%d, want %dx%d", i, c.w, c.h, tile.W+2*tileGutterSize, tile.H+2*tileGutterSize)
		}
		if c.w > tileSize || c.h > tileSize {
			t.Fatalf("captured tile[%d] exceeds texture limit: %dx%d > %d", i, c.w, c.h, tileSize)
		}

		for y := 0; y < c.h; y++ {
			for x := 0; x < c.w; x++ {
				off := y*c.stride + x*4
				got := color.NRGBA{c.pix[off], c.pix[off+1], c.pix[off+2], c.pix[off+3]}
				sourceX := max(0, min(width-1, tile.X+x-tile.SrcX))
				sourceY := max(0, min(height-1, tile.Y+y-tile.SrcY))
				want := src.NRGBAAt(srcBounds.Min.X+sourceX, srcBounds.Min.Y+sourceY)
				if got != want {
					t.Fatalf("tile[%d] pixel (%d,%d) = %v, want source (%d,%d) = %v", i, x, y, got, sourceX, sourceY, want)
				}
			}
		}

		for y := tile.Y; y < tile.Y+tile.H; y++ {
			for x := tile.X; x < tile.X+tile.W; x++ {
				coverage[y*width+x]++
			}
		}
	}

	for i, count := range coverage {
		if count != 1 {
			t.Fatalf("source pixel %d covered %d times, want exactly once", i, count)
		}
	}
}

func TestGUI_SamplingTransform(t *testing.T) {
	if downscaleShader() == nil {
		t.Fatal("downscale shader failed to compile")
	}
	for _, tc := range []struct {
		scale float64
		gain  float32
	}{{0.49, 0}, {0.5, 0.5}, {0.65, 0.75}, {0.9, 1}, {1, 0}, {1.25, 0}} {
		for angle := 0; angle < 360; angle += 90 {
			var m ebiten.GeoM
			m.Scale(-tc.scale, tc.scale)
			m.Rotate(float64(angle) * math.Pi / 180)
			m.Translate(25.5, -3.25)
			got, gain := samplingTransform(m)
			x, y := got.Apply(0, 0)
			wantX, wantY := 25.5, -3.25
			if tc.scale == 1 {
				wantX, wantY = 26, -3
			}
			if gain != tc.gain || x != wantX || y != wantY {
				t.Errorf("scale %v rotation %d: gain %v at (%v,%v)", tc.scale, angle, gain, x, y)
			}
		}
	}
	// Half-size JPEG pixels are already at device resolution at 50%.
	img := &tiledDisplayImage{bounds: image.Rect(0, 0, 200, 250), sourceW: 400, sourceH: 500}
	var m ebiten.GeoM
	m.Scale(0.5, 0.5)
	m.Translate(0.5, 0.5)
	got, gain := samplingTransform(textureToScreen(img, m))
	if x, y := got.Apply(1, 1); x != 2 || y != 2 || gain != 0 {
		t.Errorf("reduced 1:1 texture got gain %v at (%v,%v)", gain, x, y)
	}
}

func TestGUI_DisplayTileVerticesShareExactTransformedEdges(t *testing.T) {
	const coreSize = defaultTileSize - 2*tileGutterSize
	topLeft := DisplayTile{X: 0, Y: 0, W: coreSize, H: coreSize, SrcX: tileGutterSize, SrcY: tileGutterSize}
	topRight := DisplayTile{X: coreSize, Y: 0, W: 500, H: coreSize, SrcX: tileGutterSize, SrcY: tileGutterSize}
	bottomLeft := DisplayTile{X: 0, Y: coreSize, W: coreSize, H: 700, SrcX: tileGutterSize, SrcY: tileGutterSize}

	tests := []struct {
		name   string
		scale  float64
		angle  int
		flipH  bool
		flipV  bool
		offset float64
	}{
		{name: "quarter_scale", scale: 0.25, angle: 0, offset: -123.25},
		{name: "identity_scale", scale: 1, angle: 90, flipH: true, offset: 17.5},
		{name: "131_percent_repro", scale: 1.31, angle: 0, offset: 635.5 - coreSize*1.31},
		{name: "rotated_and_flipped", scale: 1.31, angle: 270, flipH: true, flipV: true, offset: -911.5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			game := &Game{rotationAngle: tt.angle, flipH: tt.flipH, flipV: tt.flipV}
			renderer := &Renderer{renderState: game}
			layout := displayLayout{canvasW: 5000, canvasH: 7000, transformedW: 5000, transformedH: 7000}
			if tt.angle == 90 || tt.angle == 270 {
				layout.transformedW, layout.transformedH = layout.canvasH, layout.canvasW
			}
			page := renderer.calculateImageTransform(layout, tt.scale, 73.25, tt.offset, 19, 23)
			img := &tiledDisplayImage{bounds: image.Rect(0, 0, 2546, 2746), sourceW: 4997, sourceH: 5491}
			for _, transform := range []ebiten.GeoM{page, textureToScreen(img, page)} {
				leftVertices := displayTileVertices(topLeft, transform)
				rightVertices := displayTileVertices(topRight, transform)
				bottomVertices := displayTileVertices(bottomLeft, transform)

				assertSameVertexPosition(t, "horizontal top", leftVertices[1], rightVertices[0])
				assertSameVertexPosition(t, "horizontal bottom", leftVertices[3], rightVertices[2])
				assertSameVertexPosition(t, "vertical left", leftVertices[2], bottomVertices[0])
				assertSameVertexPosition(t, "vertical right", leftVertices[3], bottomVertices[1])

				if got, want := leftVertices[0].SrcX, float32(tileGutterSize); got != want {
					t.Fatalf("source x = %v, want %v", got, want)
				}
				if got, want := leftVertices[3].SrcY, float32(coreSize+tileGutterSize); got != want {
					t.Fatalf("source y = %v, want %v", got, want)
				}
			}
		})
	}
}

func TestGUI_RoundedJPEGMapsEveryCornerToOriginalPage(t *testing.T) {
	skinny := &tiledDisplayImage{bounds: image.Rect(0, 0, 13, 1000), sourceW: 101, sourceH: 8000}
	cover := &tiledDisplayImage{bounds: image.Rect(0, 0, 500, 501), sourceW: 3999, sourceH: 4001}
	for angle := 0; angle < 360; angle += 90 {
		for flip := 0; flip < 4; flip++ {
			renderer := &Renderer{renderState: &Game{rotationAngle: angle, flipH: flip&1 != 0, flipV: flip&2 != 0}}
			layout := renderer.calculateDisplayLayout(cover, skinny)
			page := renderer.calculateImageTransform(layout, 0.125, 100.25, 9.5, layout.rightX, layout.rightY)
			decoded := textureToScreen(skinny, page)
			corners := displayTileVertices(DisplayTile{W: 13, H: 1000}, decoded)
			for i, p := range []image.Point{{0, 0}, {101, 0}, {0, 8000}, {101, 8000}} {
				x, y := page.Apply(float64(p.X), float64(p.Y))
				if math.Abs(float64(corners[i].DstX)-x) > 0.0001 || math.Abs(float64(corners[i].DstY)-y) > 0.0001 {
					t.Fatalf("angle %d flips %d corner %v at (%v,%v), want (%v,%v)", angle, flip, p, corners[i].DstX, corners[i].DstY, x, y)
				}
			}
		}
	}
}

func TestGUI_TileViewportIntersection(t *testing.T) {
	viewport := image.Rect(5, 10, 105, 210)
	for _, tc := range []struct {
		x, y    float64
		visible bool
	}{
		{-15, 15, false}, {105, 10, false}, {10, -10, false}, {10, 210, false},
		{-14.75, 15, true}, {104.75, 209.75, true}, {35, 60, true},
	} {
		var transform ebiten.GeoM
		transform.Scale(-1, 1)
		transform.Translate(tc.x+20, tc.y)
		v := displayTileVertices(DisplayTile{W: 20, H: 20}, transform)
		if got := tileIntersects(&v, viewport); got != tc.visible {
			t.Errorf("tile at (%g, %g) visible = %v, want %v", tc.x, tc.y, got, tc.visible)
		}
	}
}

func assertSameVertexPosition(t *testing.T, name string, a, b ebiten.Vertex) {
	t.Helper()
	if math.Float32bits(a.DstX) != math.Float32bits(b.DstX) || math.Float32bits(a.DstY) != math.Float32bits(b.DstY) {
		t.Fatalf("%s edge differs: (%v,%v) vs (%v,%v)", name, a.DstX, a.DstY, b.DstX, b.DstY)
	}
}

// TestGUI_BudgetToFullSwapDrawsSameOnScreenRect is the "no jump" property:
// the whole reason ZoomLevel is measured in source pixels (ZoomState's doc
// comment in game_viewport.go) is that replacing a budget-tier decode with
// its full-resolution counterpart, at a fixed ZoomLevel, must never move or
// resize the image on screen. Exercise that directly at the transform
// level: same source image, same ZoomLevel/offset, only the decoded
// texture size (and hence textureToScreen) differs.
func TestGUI_BudgetToFullSwapDrawsSameOnScreenRect(t *testing.T) {
	sourceBounds := image.Rect(0, 0, 4000, 3000)
	budgetImg := &reducedDisplayImage{
		DisplayImage: testDisplayImage(1000, 750),
		sourceBounds: sourceBounds,
	}
	fullImg := &reducedDisplayImage{
		DisplayImage: testDisplayImage(4000, 3000),
		sourceBounds: sourceBounds,
	}
	if budgetImg.Bounds() == fullImg.Bounds() {
		t.Fatal("test setup error: budget and full textures have the same Bounds()")
	}

	renderer := &Renderer{renderState: &Game{}}

	budgetLayout := renderer.calculateDisplayLayout(budgetImg, nil)
	fullLayout := renderer.calculateDisplayLayout(fullImg, nil)
	if budgetLayout != fullLayout {
		t.Fatalf("layout depends on decode tier: budget=%+v full=%+v", budgetLayout, fullLayout)
	}

	const zoomLevel = 1.7
	const offsetX, offsetY = 12.5, -7.25

	page := renderer.calculateImageTransform(budgetLayout, zoomLevel, offsetX, offsetY, budgetLayout.leftX, budgetLayout.leftY)
	budgetTransform := textureToScreen(budgetImg, page)
	fullTransform := textureToScreen(fullImg, page)

	bx0, by0 := budgetTransform.Apply(0, 0)
	bx1, by1 := budgetTransform.Apply(float64(budgetImg.Bounds().Dx()), float64(budgetImg.Bounds().Dy()))
	fx0, fy0 := fullTransform.Apply(0, 0)
	fx1, fy1 := fullTransform.Apply(float64(fullImg.Bounds().Dx()), float64(fullImg.Bounds().Dy()))

	const epsilon = 1e-9
	if math.Abs(bx0-fx0) > epsilon || math.Abs(by0-fy0) > epsilon {
		t.Fatalf("top-left corner differs after tier swap: budget=(%v,%v) full=(%v,%v)", bx0, by0, fx0, fy0)
	}
	if math.Abs(bx1-fx1) > epsilon || math.Abs(by1-fy1) > epsilon {
		t.Fatalf("bottom-right corner differs after tier swap: budget=(%v,%v) full=(%v,%v)", bx1, by1, fx1, fy1)
	}
}

// TestGUI_GetTransformedImageSizeUnaffectedByDecodeTier confirms the
// upstream half of the no-jump property: the source-space canvas size that
// drives updateZoomLevelForFitMode and clampPanToLimits must be identical
// whether the currently cached image is a reduced budget-tier decode or the
// full-resolution one.
func TestGUI_GetTransformedImageSizeUnaffectedByDecodeTier(t *testing.T) {
	sourceBounds := image.Rect(0, 0, 4000, 3000)
	budgetImg := &reducedDisplayImage{DisplayImage: testDisplayImage(1000, 750), sourceBounds: sourceBounds}
	fullImg := &reducedDisplayImage{DisplayImage: testDisplayImage(4000, 3000), sourceBounds: sourceBounds}

	gBudget := &Game{displayContent: &DisplayContent{LeftImage: budgetImg}}
	gFull := &Game{displayContent: &DisplayContent{LeftImage: fullImg}}

	wBudget, hBudget := gBudget.getTransformedImageSize()
	wFull, hFull := gFull.getTransformedImageSize()
	if wBudget != wFull || hBudget != hFull {
		t.Fatalf("getTransformedImageSize depends on decode tier: budget=(%d,%d) full=(%d,%d)", wBudget, hBudget, wFull, hFull)
	}
	if wBudget != 4000 || hBudget != 3000 {
		t.Fatalf("getTransformedImageSize() = (%d,%d), want the source size (4000,3000)", wBudget, hBudget)
	}
}

// TestGUI_ClampPanToLimitsUsesSourceBoundsForReducedImage confirms pan
// clamping uses the source-space canvas (via getTransformedImageSize),
// not the smaller decoded texture, once an image has been budget-decoded.
func TestGUI_ClampPanToLimitsUsesSourceBoundsForReducedImage(t *testing.T) {
	img := &reducedDisplayImage{
		DisplayImage: testDisplayImage(500, 375),   // decoded (texture) size
		sourceBounds: image.Rect(0, 0, 4000, 3000), // true source size
	}
	g := &Game{
		zoomState:       NewZoomState(),
		displayContent:  &DisplayContent{LeftImage: img},
		currentLogicalW: 800,
		currentLogicalH: 600,
	}
	g.zoomState.Mode = ZoomModeManual
	g.zoomState.Level = 1.0
	g.zoomState.PanOffsetX = 1e9
	g.zoomState.PanOffsetY = 1e9

	g.clampPanToLimits()

	deviceScale := ebiten.Monitor().DeviceScaleFactor()
	w := float64(g.currentLogicalW) * deviceScale
	h := float64(g.currentLogicalH) * deviceScale
	sw := float64(img.SourceBounds().Dx()) * g.zoomState.Level
	sh := float64(img.SourceBounds().Dy()) * g.zoomState.Level
	wantMaxPanX := sw/2 - w/2
	wantMaxPanY := sh/2 - h/2

	if g.zoomState.PanOffsetX != wantMaxPanX {
		t.Fatalf("PanOffsetX = %v, want %v (clamp must use SourceBounds, not the smaller decoded Bounds)", g.zoomState.PanOffsetX, wantMaxPanX)
	}
	if g.zoomState.PanOffsetY != wantMaxPanY {
		t.Fatalf("PanOffsetY = %v, want %v", g.zoomState.PanOffsetY, wantMaxPanY)
	}

	// Sanity: clamping against the smaller decoded Bounds instead would
	// have produced a different limit, so this test actually distinguishes
	// the two rather than passing vacuously.
	boundsMaxPanX := float64(img.Bounds().Dx())*g.zoomState.Level/2 - w/2
	if wantMaxPanX == boundsMaxPanX {
		t.Fatal("test setup error: source-space and texture-space pan limits coincide")
	}
}

// TestGUI_CheckDecodeBudgetRequestsRefinementWhenZoomedPastDecodedSize covers
// checkDecodeBudget's trigger condition: drawn size (ZoomLevel *
// SourceBounds) exceeds the decoded size, and a higher-resolution decode
// exists to escalate to.
func TestGUI_CheckDecodeBudgetRequestsRefinementWhenZoomedPastDecodedSize(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() { manager.StopPreload() })

	path := ImagePath{Path: "zoomed-in-refine-trigger.png"}
	manager.SetPaths([]ImagePath{path})

	budgetImg := &reducedDisplayImage{
		DisplayImage: testDisplayImage(100, 75),
		sourceBounds: image.Rect(0, 0, 1000, 750),
	}
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)

	g := &Game{
		imageManager: manager,
		zoomState:    NewZoomState(),
		displayContent: &DisplayContent{
			LeftImage: budgetImg,
			Metadata:  DisplayMetadata{LeftPage: 1, ActualImages: 1},
		},
	}
	g.zoomState.Level = 2.0 // drawn at 2.0*1000=2000px, decoded at only 100px

	g.checkDecodeBudget()

	manager.mu.Lock()
	_, requested := manager.fullRequested[path.Path]
	manager.mu.Unlock()
	if !requested {
		t.Fatal("expected checkDecodeBudget to request a full-resolution refinement when zoomed past the decoded size")
	}
}

// TestGUI_CheckDecodeBudgetSkipsRefinementWhenNotYetZoomedPastDecodedSize
// covers the other half of the trigger condition: a higher-resolution
// decode exists, but the image isn't currently drawn beyond its decoded
// size, so no refinement should be requested yet.
func TestGUI_CheckDecodeBudgetSkipsRefinementWhenNotYetZoomedPastDecodedSize(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() { manager.StopPreload() })

	path := ImagePath{Path: "still-within-budget.png"}
	manager.SetPaths([]ImagePath{path})

	budgetImg := &reducedDisplayImage{
		DisplayImage: testDisplayImage(1000, 750),
		sourceBounds: image.Rect(0, 0, 2000, 1500),
	}
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, budgetImg)

	g := &Game{
		imageManager: manager,
		zoomState:    NewZoomState(),
		displayContent: &DisplayContent{
			LeftImage: budgetImg,
			Metadata:  DisplayMetadata{LeftPage: 1, ActualImages: 1},
		},
	}
	g.zoomState.Level = 0.4 // drawn at 0.4*2000=800px, comfortably within the 1000px decode

	g.checkDecodeBudget()

	manager.mu.Lock()
	_, requested := manager.fullRequested[path.Path]
	manager.mu.Unlock()
	if requested {
		t.Fatal("expected checkDecodeBudget not to request a refinement while still drawn within the decoded size")
	}
}

// TestGUI_CheckDecodeBudgetSkipsRefinementAtSourceResolution is the PNG
// case: SourceBounds() mirrors Bounds() (imgdecode.Info.Reduced is always
// false), so there is no higher-resolution decode to escalate to no matter
// how far zoomed in.
func TestGUI_CheckDecodeBudgetSkipsRefinementAtSourceResolution(t *testing.T) {
	manager := NewImageManager(4).(*DefaultImageManager)
	t.Cleanup(func() { manager.StopPreload() })

	path := ImagePath{Path: "already-full-refine-skip.png"}
	manager.SetPaths([]ImagePath{path})

	img := testDisplayImage(1000, 750)
	manager.storeImage(imgCacheKey{path: path.Path, tier: tierBudget}, img)

	g := &Game{
		imageManager: manager,
		zoomState:    NewZoomState(),
		displayContent: &DisplayContent{
			LeftImage: img,
			Metadata:  DisplayMetadata{LeftPage: 1, ActualImages: 1},
		},
	}
	g.zoomState.Level = 4.0

	g.checkDecodeBudget()

	manager.mu.Lock()
	_, requested := manager.fullRequested[path.Path]
	manager.mu.Unlock()
	if requested {
		t.Fatal("expected checkDecodeBudget not to request a refinement when no higher-resolution decode exists")
	}
}

func TestGUI_PageMetricsUsesSourceSizeWithoutLoading(t *testing.T) {
	images := []DisplayImage{&reducedDisplayImage{DisplayImage: testDisplayImage(20, 10), sourceBounds: image.Rect(0, 0, 200, 100)}}
	manager := &stubImageManager{
		paths:  []ImagePath{{Path: "solo.png"}},
		images: images,
	}
	g := &Game{
		imageManager:    manager,
		zoomState:       NewZoomState(),
		currentLogicalW: 1200,
		currentLogicalH: 800,
	}
	g.zoomState.Mode = ZoomModeFitWindow

	metrics := g.pageMetricsAt(0)
	if metrics.Width != 200 || metrics.Height != 100 {
		t.Fatalf("pageMetricsAt() = %+v, want the stub image's own bounds", metrics)
	}
	if len(manager.getImageHints) != 0 {
		t.Fatalf("pageMetricsAt caused %d image loads", len(manager.getImageHints))
	}
}

// TestGUI_CalculateDisplayContentUsesBookSlotBudgetInBookMode confirms a
// two-up spread threads each page's share of the decode budget through to
// GetImage for both sides, not the full-window single-slot budget.
func TestGUI_CalculateDisplayContentUsesBookSlotBudgetInBookMode(t *testing.T) {
	images := []DisplayImage{
		testDisplayImage(100, 150),
		testDisplayImage(100, 150),
	}
	manager := &stubImageManager{
		paths:  []ImagePath{{Path: "1.png"}, {Path: "2.png"}},
		images: images,
	}
	g := &Game{
		imageManager:    manager,
		bookMode:        true,
		config:          Config{AspectRatioThreshold: 1.5},
		zoomState:       NewZoomState(),
		currentLogicalW: 1600,
		currentLogicalH: 900,
	}
	g.zoomState.Mode = ZoomModeFitWidth

	g.calculateDisplayContent()

	if g.displayContent == nil || g.displayContent.Metadata.ActualImages != 2 {
		t.Fatalf("expected a book-mode spread, got %+v", g.displayContent)
	}

	if len(manager.getImageHints) != 2 {
		t.Fatalf("GetImage hints = %v, want one per displayed page", manager.getImageHints)
	}
	deviceScale := ebiten.Monitor().DeviceScaleFactor()
	wantHint := imgdecode.Hint{MaxWidth: int(math.Ceil(float64(int(1600*deviceScale)) * 100 / 210))}
	count := 0
	for _, got := range manager.getImageHints {
		if got == wantHint {
			count++
		}
	}
	if count < 2 {
		t.Fatalf("book-slot budget %+v requested %d times in %v, want at least 2 (displayImageAt for LeftIndex and RightIndex)",
			wantHint, count, manager.getImageHints)
	}

	singleSlotHint := decodeBudgetHint(ZoomModeFitWidth, devicePixels(1600, 900, deviceScale), 0, false)
	if wantHint.MaxWidth >= singleSlotHint.MaxWidth {
		t.Fatalf("book-slot budget MaxWidth = %d, want less than the single-slot budget %d (must split the window width)",
			wantHint.MaxWidth, singleSlotHint.MaxWidth)
	}
}

func requireFixture(t *testing.T, path string) string {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("fixture %s not available: %v", path, err)
	}
	return path
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("reading %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("writing %s: %v", dst, err)
	}
}

func TestGUI_NavigateNextUsesPresentedPages(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			want int
		}{
			{"neighbor finished", 1},
			{"new plan not drawn", 1},
			{"loading placeholder", 1},
			{"failure card", 2},
			{"pair split after draw", 2},
			{"collection replaced", 1},
			{"repeat before draw", 3},
		} {
			t.Run(fmt.Sprintf("%s/rtl=%v", tc.name, rtl), func(t *testing.T) {
				img := testDisplayImage(40, 30)
				m := &stubImageManager{paths: make([]ImagePath, 5), images: []DisplayImage{img, img, img, img, img}}
				g := &Game{imageManager: m, bookMode: true, config: defaultConfig(), zoomState: NewZoomState(), currentLogicalW: 180, currentLogicalH: 120}
				g.config.RightToLeft = rtl
				g.config.BookMode = true
				g.renderer = NewRenderer(g)
				switch tc.name {
				case "neighbor finished", "new plan not drawn":
					m.images[0] = testDisplayImage(70, 100)
					m.images[1] = nil
				case "loading placeholder":
					m.images[1] = createLoadingPlaceholder()
				case "failure card":
					m.images[1] = newFailedDisplayImage("broken", fmt.Errorf("invalid image"))
				}
				g.calculateDisplayContent()
				g.Draw(ebiten.NewImage(180, 120))
				switch tc.name {
				case "neighbor finished":
					m.images[1] = m.images[0]
				case "new plan not drawn":
					m.images[1] = m.images[0]
					g.calculateDisplayContent()
				case "pair split after draw":
					m.images[1] = testDisplayImage(70, 100)
					g.calculateDisplayContent()
				case "collection replaced":
					g.replaceCollectionFromArgs([]string{"a", "b"}, m.paths)
					g.bookMode = true
				case "repeat before draw":
					g.NavigateNext()
				}
				g.NavigateNext()
				if g.idx != tc.want {
					t.Fatalf("advanced to %d, want %d", g.idx, tc.want)
				}
			})
		}
	}
}

func TestGUI_NavigatePreviousUnknownPair(t *testing.T) {
	img := testDisplayImage(40, 30)
	m := &stubImageManager{paths: make([]ImagePath, 4), images: []DisplayImage{nil, nil, img, img}}
	g := &Game{imageManager: m, idx: 2, bookMode: true, config: defaultConfig(), zoomState: NewZoomState()}
	g.NavigatePrevious()
	if g.idx != 1 || !g.tempSingleMode {
		t.Fatalf("speculative previous pair skipped a page: %d, single=%v", g.idx, g.tempSingleMode)
	}
}
