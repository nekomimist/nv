package viewer

import (
	"fmt"
	"image"
	"image/draw"
	"sync"

	"nv/internal/collection"
	"nv/internal/imgdecode"
	"nv/navlogic"
)

// Request describes a single page or a potential spread in reading order.
type Request struct {
	Index     int
	Book, RTL bool
	Hint      imgdecode.Hint
	Reload    bool
}

type Page struct {
	Pixels *image.RGBA
	Source image.Point
}

type Result struct {
	Request
	Left, Right Page
	Err         error
}

// Loader retains only the latest pending request and result. The UI is the
// sole caller of Request, Take and Close. Wake only signals the event loop.
type Loader struct {
	cache   pageCache
	paths   []collection.ImagePath
	mu      sync.Mutex
	current *Request
	result  *Result
	pending chan *Request
	done    chan struct{}
}

func NewLoader(paths []collection.ImagePath, wake func(), cacheBytes int64) *Loader {
	archives := collection.NewArchiveCache()
	return startLoader(paths, cacheBytes, func(index int, hint imgdecode.Hint) (Frame, error) {
		return Decode(archives, paths[index], hint)
	}, wake, archives.CloseAll)
}

type decodeFunc func(int, imgdecode.Hint) (Frame, error)

func startLoader(paths []collection.ImagePath, cacheBytes int64, decode decodeFunc, wake, closeCache func()) *Loader {
	l := &Loader{paths: paths, cache: pageCache{budget: cacheBytes}, pending: make(chan *Request, 1), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		defer closeCache()
		for req := range l.pending {
			if !l.active(req) {
				continue
			}
			if req.Reload {
				l.cache = pageCache{budget: l.cache.budget}
				closeCache()
			}
			result := l.load(req, decode)
			l.mu.Lock()
			publish := l.current == req
			if publish {
				l.result = result
			}
			l.mu.Unlock()
			if publish {
				wake()
			}
		}
	}()
	return l
}

func (l *Loader) Request(req Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.current = &req
	l.result = nil
	select {
	case <-l.pending:
	default:
	}
	l.pending <- &req
}

func (l *Loader) Take() *Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.result
	l.result = nil
	return r
}

func (l *Loader) Close() {
	l.mu.Lock()
	l.current = nil
	l.result = nil
	close(l.pending)
	l.mu.Unlock()
	<-l.done
}

func (l *Loader) active(req *Request) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current == req
}

func (l *Loader) read(req *Request, index int, decode decodeFunc) (Page, error) {
	var version fileVersion
	if l.cache.budget > 0 {
		var err error
		version, err = versionOf(l.paths[index])
		if err != nil {
			return Page{}, err
		}
		if p, ok := l.cache.get(index, version, req.Hint); ok {
			return p, nil
		}
	}
	f, err := decode(index, req.Hint)
	if err != nil || !l.active(req) {
		return Page{}, err
	}
	p := page(f)
	l.cache.put(index, version, p)
	return p, nil
}

func (l *Loader) load(req *Request, decode decodeFunc) *Result {
	count := len(l.paths)
	r := &Result{Request: *req}
	if req.Index < 0 || req.Index >= count {
		r.Err = fmt.Errorf("page %d out of range", req.Index)
		return r
	}
	first, err := l.read(req, req.Index, decode)
	if err != nil || !l.active(req) {
		r.Err = err
		return r
	}
	r.Left = first
	if !req.Book || req.Index+1 >= count {
		return r
	}
	next, err := l.read(req, req.Index+1, decode)
	if err != nil || !l.active(req) {
		return r
	}
	a := navlogic.PageMetrics{Width: first.Source.X, Height: first.Source.Y}
	b := navlogic.PageMetrics{Width: next.Source.X, Height: next.Source.Y}
	if navlogic.ShouldUseBookMode(a, b, 1.5, nil) {
		r.Right = next
		if req.RTL {
			r.Left, r.Right = r.Right, r.Left
		}
	}
	return r
}

func page(f Frame) Page {
	rgba, ok := f.Pixels.(*image.RGBA)
	if !ok {
		b := f.Pixels.Bounds()
		rgba = image.NewRGBA(image.Rectangle{Max: b.Size()})
		draw.Draw(rgba, rgba.Bounds(), f.Pixels, b.Min, draw.Src)
	}
	return Page{Pixels: rgba, Source: image.Pt(f.Info.SourceWidth, f.Info.SourceHeight)}
}
