package viewer

import (
	"image"

	"nv/internal/collection"
)

// PageInfo describes pixels resident on the surface, without retaining
// the image buffers. Number is one-based and zero for an empty slot.
type PageInfo struct {
	Number          int
	Path            collection.ImagePath
	Source, Decoded image.Point
}

type ViewInfo struct {
	First, Total int
	Pages        [2]PageInfo // physical slots before canvas rotation and reflection
	Book, RTL    bool
	Order        collection.Order
}

// Info is safe to call from the UI thread during Draw, including when
// presenting a new result before the displayed index has been committed.
func (a *Session) Info() ViewInfo {
	info := ViewInfo{Total: len(a.paths), Book: a.book, RTL: a.rtl, Order: a.order}
	index := a.index
	if a.pending != idle {
		index = a.displayed
	}
	if index < 0 || index >= len(a.paths) || a.left.X == 0 {
		return info
	}
	info.First = index + 1
	for i, source := range [2]image.Point{a.left, a.right} {
		j := index + i
		if a.rtl && a.right.X != 0 {
			j = index + 1 - i
		}
		if source.X > 0 && j < len(a.paths) {
			info.Pages[i] = PageInfo{Number: j + 1, Path: a.paths[j], Source: source, Decoded: a.slots[i].decoded}
		}
	}
	return info
}

// CacheStats covers retained decoded pages only. GPU surfaces, active
// decoder scratch buffers and optional overviews are accounted separately.
type CacheStats struct {
	Used, Budget int64
	Pages, Limit int
}

func (a *Session) CacheStats() CacheStats {
	l := a.loader
	l.mu.Lock()
	defer l.mu.Unlock()
	return CacheStats{Used: l.cache.used, Budget: l.cache.budget, Pages: len(l.cache.entries), Limit: l.cache.limit()}
}
