package main

import (
	"image"
	"runtime"
	"testing"

	"nv/internal/imgdecode"
)

// Exercise the retention policy using texture descriptors. No proportional
// Go pixel storage or GPU allocations are needed for these large pages.
func texturePage(width, height int) *tiledDisplayImage {
	return &tiledDisplayImage{
		bounds: image.Rect(0, 0, width, height), sourceW: width, sourceH: height,
		tiles: []DisplayTile{{W: width, H: height}},
	}
}

func TestGUI_TextureBudget(t *testing.T) {
	m := newDefaultImageManager(16, 0)
	t.Cleanup(m.StopPreload)
	var want int64
	if runtime.GOOS == "windows" {
		want = windowsTextureBudget
	}
	if m.cacheLimit != want {
		t.Fatalf("unexpected platform budget %d, want %d", m.cacheLimit, want)
	}
	m.cacheLimit = windowsTextureBudget
	keys := []imgCacheKey{{"a", tierFull}, {"b", tierFull}, {"c", tierFull}}
	a, b, c := texturePage(8192, 8192), texturePage(8192, 8192), texturePage(8192, 8192)
	m.storeImage(keys[0], a)
	m.storeImage(keys[1], b)
	duplicate := texturePage(1024, 1024)
	m.storeImage(keys[0], duplicate)
	if duplicate.TileCount() != 0 || m.cacheBytes != 512<<20 {
		t.Fatal("duplicate result replaced an immutable page or inflated accounting")
	}
	m.storeImage(keys[2], c)
	if m.cacheBytes != 512<<20 || m.cache.Len() != 2 || b.TileCount() != 0 || a.TileCount() != 1 {
		t.Fatalf("incorrect LRU eviction, bytes %d, count %d", m.cacheBytes, m.cache.Len())
	}
	m.storeImage(imgCacheKey{"bad", tierFull}, newFailedDisplayImage("bad", nil))
	if m.cacheBytes != 512<<20 || m.cache.Len() != 3 {
		t.Fatal("failure metadata displaced pixels")
	}
	m.storeImage(imgCacheKey{"d", tierFull}, texturePage(16384, 8192))
	if m.cacheBytes != 512<<20 || m.cache.Len() != 2 || a.TileCount()+c.TileCount() != 0 ||
		!m.cache.Contains(imgCacheKey{"bad", tierFull}) {
		t.Fatal("large insertion should release both old textures and retain newer failure metadata")
	}
	m.ReopenPaths(nil)
	if m.cacheBytes != 0 || m.cache.Len() != 0 {
		t.Fatalf("purge retained %d bytes", m.cacheBytes)
	}
}

func BenchmarkRetainedHit(b *testing.B) {
	m := newDefaultImageManager(16, 4)
	defer m.StopPreload()
	path := ImagePath{Path: "2048.png"}
	m.SetPaths([]ImagePath{path})
	m.SetVisiblePages(0, -1)
	img := texturePage(2048, 2048)
	m.publishLoadResult(loadRequest{path: path, cacheKey: imgCacheKey{path.Path, tierFull}}, img, nil)
	b.ReportAllocs()
	for b.Loop() {
		if m.GetImage(0, imgdecode.Hint{}) != img {
			b.Fatal("cache miss")
		}
	}
}

func TestGUI_TextureBudgetPinsVisiblePages(t *testing.T) {
	m := newDefaultImageManager(16, 0)
	t.Cleanup(m.StopPreload)
	m.cacheLimit = 64 << 20
	m.SetPaths([]ImagePath{{Path: "left"}, {Path: "right"}, {Path: "next"}})
	m.SetVisiblePages(0, 1)
	left, right := texturePage(4096, 4096), texturePage(8192, 8192)
	m.storeImage(imgCacheKey{"left", tierFull}, left)
	m.storeImage(imgCacheKey{"right", tierFull}, right)
	if m.cache.Len() != 1 || m.cacheBytes != m.cacheLimit || len(m.evictedVisible) != 1 {
		t.Fatal("oversized page displaced a cacheable page")
	}
	m.storeImage(imgCacheKey{"next", tierFull}, texturePage(1024, 1024))
	if m.GetImage(0, imgdecode.Hint{}) != left || m.GetImage(1, imgdecode.Hint{}) != right ||
		m.cacheBytes != 4<<20 || len(m.evictedVisible) != 2 {
		t.Fatal("lost visible pages under memory pressure")
	}
	m.SetVisiblePages(2, -1)
	if left.TileCount()+right.TileCount() != 0 || len(m.evictedVisible) != 0 {
		t.Fatal("displaced pages outlived the spread")
	}
}

func TestGUI_TextureBudgetCountsGuttersAndRoundedEdges(t *testing.T) {
	img := &tiledDisplayImage{tiles: []DisplayTile{
		{W: 2032, H: 1000, SrcX: 8, SrcY: 8},
		{W: 17, H: 1000, SrcX: 8, SrcY: 8},
	}}
	if got, want := textureBytes(img), int64((2048+64)*1024*4); got != want {
		t.Fatalf("estimated %d, want %d", got, want)
	}
}

func TestGUI_RefinementReusesItsCacheSlot(t *testing.T) {
	m := queuedManager(t, []ImagePath{{Path: "old"}, {Path: "page"}})
	m.cacheLimit = 20 << 20
	old, small, full := texturePage(1024, 1024), texturePage(512, 512), texturePage(2048, 2048)
	m.storeImage(imgCacheKey{"old", tierFull}, old)
	m.storeImage(imgCacheKey{"page", tierBudget}, small)
	m.SetVisiblePages(1, -1)
	m.publishLoadResult(loadRequest{path: m.paths[1], cacheKey: imgCacheKey{"page", tierFull}, source: loadSourceRefine}, full, nil)
	if m.cache.Len() != 2 || old.TileCount() != 1 || small.TileCount() != 1 || m.cacheBytes != m.cacheLimit {
		t.Fatal("refinement displaced an unrelated page or freed the current preview early")
	}
	m.SetVisiblePages(1, -1)
	if small.TileCount() != 0 || m.GetImage(1, imgdecode.Hint{}) != full {
		t.Fatal("failed to hand over the preview to the full-resolution page")
	}
}

func TestGUI_FullPreloadSatisfiesVisibleBudgetMiss(t *testing.T) {
	m := queuedManager(t, []ImagePath{{Path: "old.jpg"}, {Path: "page.jpg"}})
	m.StartPreload(0, NavigationForward)
	req := takeRequest(t, m.preloadRequests)
	if !m.beginLoad(&req) || req.cacheKey.tier != tierFull {
		t.Fatal("missing full-resolution prediction")
	}
	m.SetVisiblePages(1, -1)
	hint := imgdecode.Hint{MaxWidth: 640, MaxHeight: 480}
	m.GetImage(1, hint)
	full := texturePage(1024, 768)
	m.publishLoadResult(req, full, nil)
	budget := takeRequest(t, m.loadRequests)
	if !m.ConsumeAsyncRefresh() || m.beginLoad(&budget) || m.GetImage(1, hint) != full || len(m.inflight) != 0 {
		t.Fatal("full-resolution result did not supersede the pending smaller decode")
	}
}
