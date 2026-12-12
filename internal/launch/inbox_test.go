package launch

import (
	"slices"
	"sync"
	"testing"
)

func TestInbox(t *testing.T) {
	var q Inbox
	open := Request{Args: []string{"画像.png", "book.zip"}}
	activate := Request{ActivateOnly: true}
	for _, r := range []Request{{Args: []string{"old"}}, open, activate} {
		if resp := q.Handle(r); !resp.OK {
			t.Fatal(resp.Error)
		}
	}
	signals := 0
	q.Attach(func() { signals++ })
	if n := signals; n != 1 {
		t.Fatalf("got %d signals for requests during startup", n)
	}
	if q.Handle(Request{}).OK || q.Handle(Request{ExpiresAt: 1, Args: []string{"late"}}).OK {
		t.Fatal("accepted missing or expired paths")
	}
	if args, ok := q.Take(); !ok || !slices.Equal(args, open.Args) {
		t.Fatalf("lost most recent selection: %q, %t", args, ok)
	}
	if _, ok := q.Take(); ok {
		t.Fatal("stale event repeated the selection")
	}
	for range 20 {
		q.Handle(activate)
	}
	if args, ok := q.Take(); !ok || args != nil || signals != 2 {
		t.Fatalf("activation: %q, %t, signals=%d", args, ok, signals)
	}
	q.Handle(open)
	q.Close()
	if _, ok := q.Take(); ok || q.Handle(activate).OK || signals != 3 {
		t.Fatal("late event reached the closed window")
	}
}

func TestInboxClose(t *testing.T) {
	for range 100 {
		var q Inbox
		var closed bool
		q.Attach(func() {
			if closed {
				t.Error("signal after Close")
			}
		})
		var wg sync.WaitGroup
		wg.Go(func() { q.Handle(Request{ActivateOnly: true}) })
		q.Close()
		closed = true
		wg.Wait()
	}
}
