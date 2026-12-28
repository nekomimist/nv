package viewer

import (
	"image"
	"slices"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

// The budget covers retained Go pixel buffers, not decoder scratch, a
// pending result, or the frontend's GPU resources.
const (
	DefaultCacheBytes = 128 << 20
	maxCachedPages    = 32
)

// An index identifies a page within one immutable listing. Replacing that
// listing flushes the cache. A version identifies the file or archive.
type fileVersion = collection.FileVersion

type cachedPage struct {
	index   int
	version fileVersion
	page    Page
}

// Entries run from oldest to newest. Only small page descriptors move.
// The small count limit also bounds lookup time for collections of icons.
type pageCache struct {
	entries      []cachedPage
	budget, used int64
	pages        int
}

func (c *pageCache) limit() int {
	if c.pages > 0 {
		return c.pages
	}
	return maxCachedPages
}

func (c *pageCache) resize(budget int64, pages int) {
	c.budget, c.pages = max(0, budget), pages
	for c.used > c.budget || len(c.entries) > c.limit() {
		c.remove(0)
	}
}

func (c *pageCache) find(index int) int {
	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].index == index {
			return i
		}
	}
	return -1
}

func (c *pageCache) remove(i int) {
	c.used -= c.entries[i].page.bytes()
	c.entries = slices.Delete(c.entries, i, i+1)
}

func (p Page) bytes() int64 { return int64(cap(p.Pixels.Pix)) }

func (p Page) satisfies(hint imgdecode.Hint) bool {
	width, height := imgdecode.ContainTarget(p.Source.X, p.Source.Y, hint)
	b := p.Pixels.Bounds()
	return b.Dx() >= width && b.Dy() >= height
}

func (c *pageCache) get(index int, version fileVersion, hint imgdecode.Hint) (Page, bool) {
	i := c.find(index)
	if i < 0 {
		return Page{}, false
	}
	item := c.entries[i]
	if !item.version.Equal(version) {
		c.remove(i)
		return Page{}, false
	}
	if !item.page.satisfies(hint) {
		return Page{}, false
	}
	c.touch(i)
	return item.page, true
}

func (c *pageCache) touch(i int) {
	if i == len(c.entries)-1 {
		return
	}
	item := c.entries[i]
	copy(c.entries[i:], c.entries[i+1:])
	c.entries[len(c.entries)-1] = item
}

// A prediction follows a contiguous run of visible and already predicted
// pages in the direction of travel. Only protect the pages actually cached.
// Probing a rejected partner can have made an unrelated entry more recent.
func (c *pageCache) preloadSpace(index, step, keep int) int64 {
	limit := c.budget
	available := c.limit()
	for k := keep; k > 0; k-- {
		if i := c.find(index - k*step); i >= 0 {
			available--
			if available == 0 {
				return 0
			}
			limit -= c.entries[i].page.bytes()
			c.touch(i)
		}
	}
	return limit
}

// Return a compatible preview to the presenter, even when the refined
// page itself exceeds the cache budget. Never charge or chain it twice.
func (c *pageCache) put(index int, version fileVersion, p Page) (overview *image.RGBA) {
	cost := p.bytes()
	i := c.find(index)
	if i >= 0 {
		old := c.entries[i]
		if old.version.Equal(version) && old.page.Source == p.Source &&
			old.page.Pixels.Rect.Dx() < p.Pixels.Rect.Dx() && old.page.Pixels.Rect.Dy() < p.Pixels.Rect.Dy() {
			overview = old.page.Pixels
		}
	}
	if cost > c.budget {
		return overview
	}
	if i >= 0 {
		c.remove(i)
	}
	for c.used > c.budget-cost || len(c.entries) >= c.limit() {
		c.remove(0)
	}
	p.Overview = nil
	c.entries = append(c.entries, cachedPage{index, version, p})
	c.used += cost
	return overview
}
