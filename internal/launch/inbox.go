package launch

import "sync"

// Inbox hands off the latest open request to an event-driven frontend.
// Its zero value accepts requests even before the window is created.
type Inbox struct {
	mu      sync.Mutex
	wake    func()
	pending bool
	args    []string
	closed  bool
}

// Attach installs a nonblocking signal. It must not reenter the inbox.
// We hold the lock while signaling so Close can safely detach the window.
func (q *Inbox) Attach(wake func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed {
		q.wake = wake
		if q.pending {
			q.wake()
		}
	}
}

func (q *Inbox) Handle(req Request) Response {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.closed:
		return Response{Error: "existing instance is closing"}
	case req.Expired():
		return Response{Error: "launch request expired"}
	case !req.ActivateOnly && len(req.Args) == 0:
		return Response{Error: "missing launch arguments"}
	}
	// An activation must not displace a pending file selection.
	if !req.ActivateOnly {
		q.args = req.Args
	}
	if !q.pending {
		q.pending = true
		if q.wake != nil {
			q.wake()
		}
	}
	return Response{OK: true}
}

// Take returns nil, true when only activation was requested.
func (q *Inbox) Take() ([]string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	args, pending := q.args, q.pending
	q.args, q.pending = nil, false
	return args, pending
}

func (q *Inbox) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.args, q.pending, q.wake = nil, false, nil
}
