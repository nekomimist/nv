package viewer

import (
	"os"
	"slices"
	"time"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

// The budget covers retained Go pixel buffers, not decoder scratch, a
// pending result, or the frontend's GPU resources.
const (
	DefaultCacheBytes = 128 << 20
	maxCachedPages    = 32
)

// A loader owns one immutable collection. An index identifies the entry
// within it, and a version identifies the underlying file or archive.
type fileVersion struct {
	size     int64
	modified time.Time
}

func versionOf(path collection.ImagePath) (fileVersion, error) {
	name := path.Path
	if path.ArchivePath != "" {
		name = path.ArchivePath
	}
	info, err := os.Stat(name)
	if err != nil {
		return fileVersion{}, err
	}
	return fileVersion{size: info.Size(), modified: info.ModTime()}, nil
}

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
	if item.version != version {
		c.remove(i)
		return Page{}, false
	}
	if !item.page.satisfies(hint) {
		return Page{}, false
	}
	copy(c.entries[i:], c.entries[i+1:])
	c.entries[len(c.entries)-1] = item
	return item.page, true
}

func (c *pageCache) put(index int, version fileVersion, p Page) {
	cost := p.bytes()
	if cost > c.budget {
		return
	}
	if i := c.find(index); i >= 0 {
		c.remove(i)
	}
	for c.used > c.budget-cost || len(c.entries) >= maxCachedPages {
		c.remove(0)
	}
	c.entries = append(c.entries, cachedPage{index, version, p})
	c.used += cost
}
