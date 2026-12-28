package viewer

import (
	"context"
	"slices"

	"nv/internal/collection"
)

type openRequest struct {
	ctx     context.Context
	args    []string
	order   collection.Order
	refresh bool
}

type openResult struct {
	openRequest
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
	active  openRequest
}

func startOpener(open func(context.Context, []string, collection.Order) (collection.Selection, error), wake func()) *opener {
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
			s, err := open(r.ctx, r.args, r.order)
			if r.ctx.Err() != nil {
				continue
			}
			select {
			case <-o.ready:
			default:
			}
			o.ready <- openResult{r, s, err}
			wake()
		}
	}()
	return o
}

func (o *opener) request(args []string, order collection.Order, refresh bool) {
	if o.cancel != nil {
		o.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	o.cancel = cancel
	select {
	case <-o.pending:
	default:
	}
	o.active = openRequest{ctx, slices.Clone(args), order, refresh}
	o.pending <- o.active
}

func (o *opener) take() (openResult, bool) {
	select {
	case r := <-o.ready:
		// Another open can supersede a result already waiting for the UI.
		if r.ctx.Err() == nil {
			o.cancel()
			o.cancel = nil
			o.active = openRequest{}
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
		a.opener = startOpener(collection.OpenOrdered, a.window.Wake)
	}
	a.window.Title("Opening…  " + args[0])
	a.opener.request(args, a.order, false)
}

// SetOrder re-enumerates the source on the opener worker. A fresh listing
// is necessary to recover archive order and argument boundaries. Leave
// immutable paths in use by the current loader until the new list arrives.
func (a *Session) SetOrder(order collection.Order) {
	if a.order == order {
		return
	}
	a.order = order
	if a.opener == nil {
		return
	}
	if a.opener.cancel != nil {
		pending := a.opener.active
		a.opener.request(pending.args, order, pending.refresh)
	} else if len(a.args) != 0 {
		a.refresh()
	}
}

func (a *Session) RefreshDirectory() {
	if len(a.args) == 1 && collection.IsImage(a.args[0]) && a.opener.cancel == nil {
		a.refresh()
	}
}

func (a *Session) refresh() {
	a.window.Title("Reading…  " + a.order.String() + "  " + a.args[0])
	a.opener.request(a.args, a.order, true)
}

func (a *Session) replace(s openResult) {
	if s.refresh && a.index >= 0 && a.index < len(a.paths) {
		// Navigation may have continued while the worker was reading. Use
		// archive position as well as member name for duplicate entries.
		if i := slices.Index(s.Paths, a.paths[a.index]); i >= 0 {
			s.Index = i
		}
	} else {
		a.learned = nil
		a.rotation, a.flip = 0, 0
		a.resetZoom()
	}
	a.args = s.args
	a.paths, a.index = s.Paths, s.Index
	a.singles = nil
	a.pair, a.backward = pairForward, false
	// Leave the current bitmaps on screen until the new page is ready.
	// They no longer count as a presented spread in the new collection.
	a.displayed = -1
	a.load(openView)
}
