package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"nv/internal/imgdecode"
)

func queuedManager(t *testing.T, paths []ImagePath) *DefaultImageManager {
	t.Helper()
	m := newDefaultImageManager(2, 4)
	m.preloadManager = NewPreloadManager(m, 4)
	m.SetPaths(paths)
	t.Cleanup(m.StopPreload)
	t.Cleanup(m.archiveCache.CloseAll)
	return m
}

func takeRequest(t *testing.T, q <-chan loadRequest) loadRequest {
	t.Helper()
	select {
	case r := <-q:
		return r
	default:
		t.Fatal("missing queued request")
		return loadRequest{}
	}
}

func TestGUI_PreloadQueueTracksLatestView(t *testing.T) {
	paths := []ImagePath{
		{Path: "cover.jpg"},
		{Path: "a.png"},
		{Path: "b.JXL"},
		{Path: "book.7z:c.jpg", ArchivePath: "book.7z", EntryPath: "c.jpg"},
		{Path: "book.zip:d.WEBP", ArchivePath: "book.zip", EntryPath: "d.WEBP"},
		{Path: "e.jpeg"},
	}
	m := queuedManager(t, paths)
	m.StartPreload(0, NavigationForward)
	if len(m.preloadRequests) != 2 || len(m.inflight) != 2 {
		t.Fatalf("unexpected speculative work: %v", m.inflight)
	}
	// A request already taken out of the channel can miss the cancellation drain.
	stale := takeRequest(t, m.preloadRequests)
	if stale.path != paths[1] {
		t.Fatal(stale.path)
	}
	m.StartPreload(4, NavigationForward)
	m.processLoadRequest(stale)
	if len(m.preloadRequests) != 1 || len(m.inflight) != 1 || m.cache.Len() != 0 {
		t.Fatalf("obsolete prediction survived: %v", m.inflight)
	}
	if _, ok := m.inflight[cacheKeyFor(ImagePath{Path: "e.jpeg"}, tierFull)]; !ok {
		t.Fatal("new prediction dropped")
	}
	m.preloadManager.SetEnabled(false)
	if len(m.preloadRequests) != 0 || len(m.inflight) != 0 || m.GetPreloadStats().QueueSize != 0 {
		t.Fatal("disabling preloads did not release the queue")
	}
}

func TestGUI_PromoteQueuedPreload(t *testing.T) {
	m := queuedManager(t, []ImagePath{{Path: "0.png"}, {Path: "1.png"}, {Path: "2.png"}})
	m.StartPreload(0, NavigationForward)
	m.GetImage(2, imgdecode.Hint{})
	if len(m.loadRequests) != 1 {
		t.Fatal("requested page still behind older predictions")
	}
	visible := takeRequest(t, m.loadRequests)
	m.StartPreload(2, NavigationForward)
	if !m.beginLoad(&visible) || visible.path.Path != "2.png" || visible.source != loadSourceAsync {
		t.Fatalf("incorrect promotion: %+v", visible)
	}
	page := testDisplayImage(4, 3)
	if !m.publishLoadResult(visible, page, nil) || !m.ConsumeAsyncRefresh() || m.GetImage(2, imgdecode.Hint{}) != page || len(m.inflight) != 0 {
		t.Fatal("cancellation invalidated a foreground load")
	}
}

func TestGUI_PromoteRunningPreload(t *testing.T) {
	for _, mode := range []string{"finished", "skipped", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			m := queuedManager(t, []ImagePath{{Path: "0.png"}, {Path: "1.png"}})
			m.StartPreload(0, NavigationForward)
			req := takeRequest(t, m.preloadRequests)
			if !m.beginLoad(&req) {
				t.Fatal("prediction canceled too early")
			}
			if mode != "canceled" {
				m.GetImage(1, imgdecode.Hint{})
			}
			m.StartPreload(1, NavigationForward)
			if len(m.loadRequests) != 0 {
				t.Fatal("started a duplicate decode")
			}
			if mode == "skipped" {
				m.mu.Lock()
				m.discardLoad(req)
				m.mu.Unlock()
				if !m.ConsumeAsyncRefresh() || m.cache.Len() != 0 {
					t.Fatal("missing retry")
				}
				m.GetImage(1, imgdecode.Hint{})
				if len(m.loadRequests) != 1 {
					t.Fatal("pending flag prevented a foreground retry")
				}
				return
			}
			img := testDisplayImage(4, 3)
			published := m.publishLoadResult(req, img, nil)
			if (mode == "finished") != published || published != m.ConsumeAsyncRefresh() || len(m.inflight) != 0 || (img.TileCount() > 0) != published {
				t.Fatalf("published=%t slots=%d inflight=%v", published, img.TileCount(), m.inflight)
			}
		})
	}
}

func TestGUI_PreloadingNeverPublishesASkipOrFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "image.png")
	paths := []ImagePath{{Path: "0.png"}, {Path: path}}
	m := queuedManager(t, paths)
	for _, data := range [][]byte{nil, {0xff, 0x0a, 1, 2, 3}} {
		if data != nil {
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		m.StartPreload(0, NavigationForward)
		m.processLoadRequest(takeRequest(t, m.preloadRequests))
		if m.ConsumeAsyncRefresh() || len(m.inflight) != 0 || m.cache.Len() != 0 || m.SourceSize(1).X != 0 {
			t.Fatal("a speculative error became visible")
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	m.StartPreload(0, NavigationForward)
	m.processLoadRequest(takeRequest(t, m.preloadRequests))
	if m.ConsumeAsyncRefresh() || m.cache.Len() != 1 || m.GetImage(1, imgdecode.Hint{}).SourceBounds().Size() != image.Pt(3, 2) || len(m.loadRequests) != 0 {
		t.Fatal("preload should fill cache without redrawing the current page")
	}
}

func TestGUI_PreloadPriorityAndObsoleteTurns(t *testing.T) {
	paths := []ImagePath{{Path: "0.jpg"}, {Path: "1.jpg"}, {Path: "2.jpg"}, {Path: "3.jpg"}, {Path: "4.jpg"}, {Path: "5.jpg"}}
	m := queuedManager(t, paths)
	m.SetVisiblePages(0, 1)
	m.StartPreload(1, NavigationForward)
	m.mu.Lock()
	m.enqueueLoadRequest(paths[0], tierFull, imgdecode.Hint{}, loadSourceRefine)
	m.fullRequested[pageIDOf(paths[0])] = struct{}{}
	m.enqueueLoadRequest(paths[1], tierFull, imgdecode.Hint{}, loadSourceAsync)
	m.mu.Unlock()
	for i, kind := range []loadSourceKind{loadSourceAsync, loadSourceRefine, loadSourcePreload} {
		req, ok := m.nextLoad()
		if !ok || req.source != kind {
			t.Fatalf("step %d got %v, want %v", i, req.source, kind)
		}
	}

	m = queuedManager(t, paths)
	m.SetVisiblePages(0, 1)
	m.GetImage(0, imgdecode.Hint{MaxWidth: 100})
	m.GetImage(1, imgdecode.Hint{})
	m.mu.Lock()
	m.enqueueLoadRequest(paths[0], tierFull, imgdecode.Hint{}, loadSourceRefine)
	m.fullRequested[pageIDOf(paths[0])] = struct{}{}
	m.mu.Unlock()
	m.SetVisiblePages(1, 2)
	m.GetImage(2, imgdecode.Hint{})
	if len(m.loadRequests) != 2 || len(m.inflight) != 2 || len(m.fullRequested) != 0 {
		t.Fatal("obsolete view kept queued work")
	}
	for i := 1; i <= 2; i++ {
		req, ok := m.nextLoad()
		if !ok || req.path != paths[i] {
			t.Fatal("overlapping view lost reading order")
		}
	}
}

func TestGUI_PreloadPromotionWithSaturatedForegroundQueue(t *testing.T) {
	m := queuedManager(t, []ImagePath{{Path: "0.png"}, {Path: "1.png"}})
	m.StartPreload(0, NavigationForward)
	for len(m.loadRequests) < cap(m.loadRequests) {
		m.loadRequests <- loadRequest{generation: m.generation + 1}
	}
	m.GetImage(1, imgdecode.Hint{})
	m.StartPreload(1, NavigationForward)
	if !m.ConsumeAsyncRefresh() || len(m.inflight) != 0 {
		t.Fatal("canceled promotion did not request retry")
	}
	m.SetVisiblePages(1, -1)
	m.GetImage(1, imgdecode.Hint{})
	req, ok := m.nextLoad()
	if !ok || req.source != loadSourceAsync || req.path.Path != "1.png" {
		t.Fatal("visible page did not recover")
	}
}

func TestGUI_RetireHiddenReads(t *testing.T) {
	for _, stage := range []string{"dequeued", "reading", "refining", "promoted"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "old.png")
			if err := os.WriteFile(path, []byte("invalid PNG"), 0600); err != nil {
				t.Fatal(err)
			}
			m := queuedManager(t, []ImagePath{{Path: "0.jpg"}, {Path: path}, {Path: "2.jpg"}})
			m.SetVisiblePages(1, 2)
			var req loadRequest
			switch stage {
			case "refining":
				m.enqueueLoadRequest(m.paths[1], tierFull, imgdecode.Hint{}, loadSourceRefine)
				m.fullRequested[pageIDOf(m.paths[1])] = struct{}{}
				req = takeRequest(t, m.refineRequests)
			case "promoted":
				m.StartPreload(0, NavigationForward)
				req = takeRequest(t, m.preloadRequests)
			default:
				m.GetImage(1, imgdecode.Hint{})
				req = takeRequest(t, m.loadRequests)
			}
			if stage != "dequeued" && !m.beginLoad(&req) {
				t.Fatal("could not start read")
			}
			if stage == "promoted" {
				m.GetImage(1, imgdecode.Hint{})
			}
			m.SetVisiblePages(0, 1)
			if !m.owns(req) {
				t.Fatal("lost the shared page of an overlapping spread")
			}
			m.SetVisiblePages(2, -1)
			if m.owns(req) || len(m.fullRequested) != 0 {
				t.Fatal("hidden read still owned a request or blocked refinement")
			}
			if stage == "dequeued" && m.beginLoad(&req) {
				t.Fatal("started an obsolete request")
			}
			m.SetVisiblePages(1, -1)
			m.GetImage(1, imgdecode.Hint{})
			fresh := takeRequest(t, m.loadRequests)
			if img, timing, err := m.loadImage(req); img != nil || err != nil || timing.decode != 0 {
				t.Fatalf("obsolete input reached the decoder: %v, %v, %v", img, timing, err)
			}
			stale := testDisplayImage(3, 4)
			if m.publishLoadResult(req, stale, nil) || !m.owns(fresh) || stale.TileCount() != 0 {
				t.Fatal("late result replaced or invalidated new work")
			}
		})
	}
}
