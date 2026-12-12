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
	mu      sync.Mutex
	current *Request
	result  *Result
	pending chan *Request
	done    chan struct{}
}

func NewLoader(paths []collection.ImagePath, wake func()) *Loader {
	cache := collection.NewArchiveCache()
	return startLoader(func(index int, hint imgdecode.Hint) (Frame, error) {
		return Decode(cache, paths[index], hint)
	}, len(paths), wake, cache.CloseAll)
}

type decodeFunc func(int, imgdecode.Hint) (Frame, error)

func startLoader(decode decodeFunc, count int, wake, closeCache func()) *Loader {
	l := &Loader{pending: make(chan *Request, 1), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		defer closeCache()
		for req := range l.pending {
			if !l.active(req) {
				continue
			}
			result := l.load(req, decode, count)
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

func (l *Loader) load(req *Request, decode decodeFunc, count int) *Result {
	r := &Result{Request: *req}
	if req.Index < 0 || req.Index >= count {
		r.Err = fmt.Errorf("page %d out of range", req.Index)
		return r
	}
	f, err := decode(req.Index, req.Hint)
	if err != nil || !l.active(req) {
		r.Err = err
		return r
	}
	r.Left = page(f)
	if !req.Book || req.Index+1 >= count || !l.active(req) {
		return r
	}
	next, err := decode(req.Index+1, req.Hint)
	if err != nil || !l.active(req) {
		return r
	}
	a := navlogic.PageMetrics{Width: f.Info.SourceWidth, Height: f.Info.SourceHeight}
	b := navlogic.PageMetrics{Width: next.Info.SourceWidth, Height: next.Info.SourceHeight}
	if navlogic.ShouldUseBookMode(a, b, 1.5, nil) {
		r.Right = page(next)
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
