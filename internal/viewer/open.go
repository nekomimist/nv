package viewer

import (
	"context"
	"slices"

	"nv/internal/collection"
)

type openRequest struct {
	ctx  context.Context
	args []string
}

type openResult struct {
	ctx context.Context
	collection.Selection
	err error
}

// Keep only the newest pending selection. Enumeration can block on disk
// or an archive directory, so it never runs on the event thread.
type opener struct {
	pending chan openRequest
	ready   chan openResult
	done    chan struct{}
	cancel  context.CancelFunc // owned by the UI thread
}

func startOpener(open func(context.Context, []string) (collection.Selection, error), wake func()) *opener {
	o := &opener{
		pending: make(chan openRequest, 1),
		ready:   make(chan openResult, 1),
		done:    make(chan struct{}),
	}
	go func() {
		defer close(o.done)
		for r := range o.pending {
			if r.ctx.Err() != nil {
				continue
			}
			s, err := open(r.ctx, r.args)
			if r.ctx.Err() != nil {
				continue
			}
			select {
			case <-o.ready:
			default:
			}
			o.ready <- openResult{r.ctx, s, err}
			wake()
		}
	}()
	return o
}

func (o *opener) request(args []string) {
	if o.cancel != nil {
		o.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	o.cancel = cancel
	select {
	case <-o.pending:
	default:
	}
	o.pending <- openRequest{ctx, slices.Clone(args)}
}

func (o *opener) take() (openResult, bool) {
	select {
	case r := <-o.ready:
		// Another open can supersede a result already waiting for the UI.
		if r.ctx.Err() == nil {
			o.cancel()
			o.cancel = nil
			return r, true
		}
	default:
	}
	return openResult{}, false
}

func (o *opener) stop() {
	if o.cancel != nil {
		o.cancel()
	}
	close(o.pending)
}

// Open starts a new listing without disturbing the current view. A later
// open supersedes it. Receive installs a successful selection on the UI
// thread. An empty or unreadable listing leaves the existing book usable.
func (a *Session) Open(args []string) {
	if len(args) == 0 {
		return
	}
	if a.opener == nil {
		a.opener = startOpener(collection.Open, a.window.Wake)
	}
	a.window.Title("Opening…  " + args[0])
	a.opener.request(args)
}

func (a *Session) replace(s collection.Selection) {
	a.paths, a.index = s.Paths, s.Index
	a.singles, a.learned = nil, nil
	a.pair, a.backward = pairForward, false
	a.rotation, a.flip, a.zoom, a.panX, a.panY = 0, 0, 0, 0, 0
	// Leave the current bitmaps on screen until the new page is ready.
	// They no longer count as a presented spread in the new collection.
	a.displayed = -1
	a.load(openView)
}
