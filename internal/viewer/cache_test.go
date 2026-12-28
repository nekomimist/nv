package viewer

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func TestReuseSupersededPage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		target    int
		wantFirst bool
		wantCalls int
	}{
		{"return", 0, true, 1},
		{"partner becomes primary", 1, true, 1},
		{"file changed", 0, true, 2},
		{"reload", 0, false, 2},
		{"new listing", 0, false, 2},
		{"new resolution", 0, false, 2},
		{"disabled", 0, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := preloadPaths(t)
			started, resume, ready := make(chan struct{}), make(chan struct{}), make(chan struct{}, 4)
			release := sync.OnceFunc(func() { close(resume) })
			budget := int64(32)
			if tc.name == "disabled" {
				budget = 0
			}
			var calls int
			var firstWanted bool
			l := startLoader(paths, budget, func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
				f := syntheticPage()
				if ref.index == tc.target {
					calls++
					if calls == 1 {
						close(started)
						<-resume
						firstWanted = wanted()
					}
					f.Pixels.(*image.RGBA).Pix[0] = byte(calls)
				}
				return f, nil
			}, func() { ready <- struct{}{} }, func() {})
			defer l.Close()
			defer release()
			l.Request(Request{Book: tc.target == 1})
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("decode did not start")
			}
			l.Request(Request{Index: 4})
			req := Request{Index: tc.target}
			var replace []collection.ImagePath
			switch tc.name {
			case "reload":
				req.Reload = true
			case "new listing":
				replace = preloadPaths(t)
			case "new resolution":
				req.Hint.MaxWidth = 1
			case "file changed":
				if err := os.WriteFile(paths[tc.target].Path, []byte("new version of the file"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			l.request(req, replace)
			release()
			r := nextResult(t, l, ready)
			if r.Index != tc.target || r.Book || r.First.Pixels == nil || len(ready) != 0 {
				t.Fatalf("unexpected presentation: %+v", r)
			}
			if firstWanted != tc.wantFirst || calls != tc.wantCalls || r.First.Pixels.Pix[0] != byte(tc.wantCalls) {
				t.Fatalf("first wanted=%v, decoded %d times, showing #%d", firstWanted, calls, r.First.Pixels.Pix[0])
			}
		})
	}
}

func TestSpreadDoesNotEvictItsNeighborBeforeUse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		slots   int64
		warm    []int
		request Request
		miss    int
	}{
		{"only neighbor fits", 1, []int{1}, Request{Index: 0, Book: true}, 0},
		{"forward", 3, []int{3, 0, 1}, Request{Index: 2, Book: true}, 2},
		{"backward", 3, []int{0, 2, 3}, Request{Index: 1, Book: true, pair: pairBackward}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ready := make(chan struct{}, 1)
			var decoded []int
			l := startLoader(preloadPaths(t), 16*tc.slots, func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
				i := ref.index
				decoded = append(decoded, i)
				return syntheticPage(), nil
			}, func() { ready <- struct{}{} }, func() {})
			defer l.Close()
			for _, i := range tc.warm {
				l.Request(Request{Index: i})
				nextResult(t, l, ready)
			}
			decoded = nil
			l.Request(tc.request)
			r := nextResult(t, l, ready)
			if r.Second.Pixels == nil || r.First.revision == 0 || r.Second.revision == 0 || !slices.Equal(decoded, []int{tc.miss}) {
				t.Fatalf("decoded %v, want only %d, revisions %d and %d", decoded, tc.miss, r.First.revision, r.Second.revision)
			}
			if l.cache.used > 16*tc.slots {
				t.Fatal("cache exceeded its budget")
			}
		})
	}
}

func TestCacheEvictsByCapacityAndRecency(t *testing.T) {
	p := Page{Pixels: image.NewRGBA(image.Rect(0, 0, 2, 2)), Source: image.Pt(2, 2)}
	version := fileVersion{Size: 1}
	c := pageCache{budget: 2 * p.bytes()}
	c.put(0, version, p)
	c.put(1, version, p)
	if got, ok := c.get(0, version, imgdecode.Hint{}); !ok || got.Pixels != p.Pixels {
		t.Fatal("missed or copied cached pixels")
	}
	c.put(2, version, p)
	if c.find(1) >= 0 || c.find(0) < 0 || c.find(2) < 0 || c.used != c.budget {
		t.Fatal("did not evict least recently used page")
	}
	large := image.NewRGBA(image.Rect(0, 0, 8, 8))
	small := large.SubImage(p.Pixels.Bounds()).(*image.RGBA)
	c.put(3, version, Page{Pixels: small, Source: p.Source})
	if c.find(3) >= 0 || len(c.entries) != 2 || c.used != c.budget {
		t.Fatal("a view retaining an oversized buffer must not displace anything")
	}
	c.put(0, version, p)
	if c.used != c.budget || len(c.entries) != 2 {
		t.Fatal("replacement counted twice")
	}
	if _, ok := c.get(0, fileVersion{Size: 2}, imgdecode.Hint{}); ok || c.used != p.bytes() {
		t.Fatal("stale page retained")
	}
	if c.entries[:cap(c.entries)][len(c.entries)].page.Pixels != nil {
		t.Fatal("removed page remains reachable through backing array")
	}
	c.budget = 1 << 20
	for i := range 2 * maxCachedPages {
		c.put(i, version, p)
	}
	if len(c.entries) != maxCachedPages || c.used != int64(maxCachedPages)*p.bytes() || c.find(maxCachedPages-1) >= 0 {
		t.Fatal("count limit did not evict oldest pages")
	}
}

func TestCachePreloadSpace(t *testing.T) {
	for _, step := range []int{-1, 1} {
		c := pageCache{budget: 1 << 20}
		page := func(width int) Page { return Page{Pixels: image.NewRGBA(image.Rect(0, 0, width, 1))} }
		// Make the spread and the first prediction the three oldest entries.
		const target = 50
		for i := 1; i <= maxCachedPages; i++ {
			c.put(target-i*step, fileVersion{}, page(i))
		}
		want := c.budget - 4*(1+2+3)
		if got := c.preloadSpace(target, step, 3); got != want {
			t.Fatalf("direction %d: %d bytes available, want %d", step, got, want)
		}
		c.put(target, fileVersion{}, page(1))
		for i := 1; i <= 3; i++ {
			if c.find(target-i*step) < 0 {
				t.Fatal("page count limit evicted a protected page")
			}
		}
		if c.preloadSpace(300, step, 2) != c.budget {
			t.Fatal("reserved space for uncached pages")
		}
	}
}

func TestOverviewDuringRefinement(t *testing.T) {
	size := image.Pt(16, 32)
	small := Page{Source: size, Pixels: image.NewRGBA(image.Rect(0, 0, 4, 8))}
	full := Page{Source: size, Pixels: image.NewRGBA(image.Rectangle{Max: size})}
	v := fileVersion{Size: 100}
	for _, tc := range []struct {
		name    string
		budget  int64
		version fileVersion
		input   Page
		want    *image.RGBA
	}{
		{"refine", full.bytes(), v, full, small.Pixels},
		{"uncached full", small.bytes(), v, full, small.Pixels},
		{"changed file", full.bytes(), fileVersion{Size: 200}, full, nil},
		{"changed canvas", full.bytes(), v, Page{Pixels: full.Pixels, Source: image.Pt(17, 32)}, nil},
		{"same resolution", full.bytes(), v, small, nil},
		{"disabled", 0, v, full, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := Loader{cache: pageCache{budget: tc.budget}}
			prev, p := small, tc.input
			l.storePage(0, v, &prev)
			l.storePage(0, tc.version, &p)
			if p.Overview != tc.want || l.cache.used > tc.budget {
				t.Fatalf("overview %p, want %p, used %d", p.Overview, tc.want, l.cache.used)
			}
			for _, item := range l.cache.entries {
				if item.page.Overview != nil {
					t.Fatal("unaccounted overview in cache")
				}
			}
		})
	}
}

func TestCacheResolution(t *testing.T) {
	c := pageCache{budget: 16 << 20}
	p := Page{Pixels: image.NewRGBA(image.Rect(0, 0, 501, 751)), Source: image.Pt(1001, 1501)}
	c.put(0, fileVersion{}, p)
	for _, tc := range []struct {
		hint imgdecode.Hint
		hit  bool
	}{
		{imgdecode.Hint{MaxWidth: 1200, MaxHeight: 750}, true},
		{imgdecode.Hint{MaxWidth: 500}, true},
		{imgdecode.Hint{MaxHeight: 752}, false},
		{imgdecode.Hint{}, false},
	} {
		if _, ok := c.get(0, fileVersion{}, tc.hint); ok != tc.hit {
			t.Fatalf("hint %+v got hit=%v", tc.hint, ok)
		}
	}
	full := Page{Pixels: image.NewRGBA(image.Rectangle{Max: p.Source}), Source: p.Source}
	c.put(0, fileVersion{}, full)
	if got, ok := c.get(0, fileVersion{}, imgdecode.Hint{MaxWidth: 1}); !ok || got.Pixels != full.Pixels || c.used != full.bytes() {
		t.Fatal("full resolution did not replace the preview")
	}
}

func TestLoaderCacheInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		budget  int64
		archive bool
	}{
		{"file", DefaultCacheBytes, false},
		{"archive", DefaultCacheBytes, true},
		{"disabled", 0, false},
		{"too small", 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pages")
			write := func(content string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("initial")
			entry := collection.ImagePath{Path: path}
			if tc.archive {
				entry = collection.ImagePath{Path: path + ":1.png", ArchivePath: path, EntryPath: "1.png"}
			}
			ready := make(chan struct{}, 1)
			closed := 0
			l := startLoader([]collection.ImagePath{entry}, tc.budget, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
				return Frame{Pixels: image.NewRGBA(image.Rect(0, 0, 1, 1)), Info: imgdecode.Info{SourceWidth: 1, SourceHeight: 1}}, nil
			}, func() { ready <- struct{}{} }, func() { closed++ })
			defer l.Close()
			load := func(reload bool) *image.RGBA {
				l.Request(Request{Reload: reload})
				return nextResult(t, l, ready).First.Pixels
			}
			first := load(false)
			if (first == load(false)) != (tc.budget >= 4) {
				t.Fatal("wrong hit behavior for budget")
			}
			write("updated contents")
			updated := load(false)
			if first == updated {
				t.Fatal("used stale pixels after file changed")
			}
			if tc.budget >= 4 {
				// Preserve both the file length and the timestamp. Only
				// the filesystem identity distinguishes these revisions.
				when := time.Now().Add(-time.Hour).Truncate(time.Second)
				if err := os.Chtimes(path, when, when); err != nil {
					t.Fatal(err)
				}
				old := load(false)
				if err := os.Rename(path, path+".previous"); err != nil {
					t.Fatal(err)
				}
				write("changed contents")
				if err := os.Chtimes(path, when, when); err != nil {
					t.Fatal(err)
				}
				updated = load(false)
				if updated == old || updated != load(false) {
					t.Fatal("failed to distinguish same-size replacements from cache hits")
				}
			}
			if updated == load(true) || closed != 1 {
				t.Fatal("explicit reload did not reset pixels and archive handles")
			}
		})
	}
}

func TestConfigurableRetention(t *testing.T) {
	c := pageCache{}
	c.resize(1024, 2)
	f := syntheticPage()
	p := f.page()
	for i := range 3 {
		c.put(i, fileVersion{}, p)
	}
	if c.find(0) >= 0 || len(c.entries) != 2 || c.preloadSpace(3, 1, 2) != 0 {
		t.Fatal("prediction would evict the visible pair")
	}
	c.resize(p.bytes(), 4)
	if c.used != p.bytes() || len(c.entries) != 1 {
		t.Fatal("shrinking byte budget did not evict")
	}
	c.resize(0, 0)
	if c.used != 0 || len(c.entries) != 0 {
		t.Fatal("zero did not disable retention")
	}
}
