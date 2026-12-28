package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"nv/internal/launch"
	"nv/testdata/testio"
)

func localEndpoint(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	return dir
}

func TestPureIPCBurst(t *testing.T) {
	endpoint := localEndpoint(t)
	m := launch.New(endpoint, nil)
	bridge := newSingleInstanceBridge(SortNatural)
	primary, err := m.AcquireOrForward(nil, bridge.prepareRequest)
	if err != nil || !primary {
		t.Fatalf("start primary: %t, %v", primary, err)
	}
	defer testio.Close(t, m)
	done := make(chan error, cap(bridge.requests))
	for range cap(done) {
		go func() {
			other := launch.New(endpoint, nil)
			primary, err := other.AcquireOrForward(nil, bridge.prepareRequest)
			if primary {
				err = errors.Join(errors.New("started a second primary"), other.Close())
			}
			done <- err
		}()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	other := launch.New(endpoint, nil)
	defer testio.Close(t, other)
	primary, err = other.AcquireOrForward(nil, bridge.prepareRequest)
	if primary || err == nil || err.Error() != "existing instance is busy" || len(bridge.requests) != cap(done) {
		t.Fatalf("full queue: primary=%v, %v, len=%d", primary, err, len(bridge.requests))
	}
}

func TestPureIPCForward(t *testing.T) {
	endpoint := localEndpoint(t)
	m := launch.New(endpoint, nil)
	bridge := newSingleInstanceBridge(SortNatural)
	primary, err := m.AcquireOrForward(nil, bridge.prepareRequest)
	if err != nil || !primary {
		t.Fatalf("start primary: %t, %v", primary, err)
	}
	defer testio.Close(t, m)
	path := filepath.Join(t.TempDir(), "第 1 話.png")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// Exceed the pipe's 4096-byte buffer.
	var paths []string
	for len(paths)*len(path) < 5000 {
		paths = append(paths, path)
	}
	for _, args := range [][]string{nil, paths, nil} {
		other := launch.New(endpoint, nil)
		primary, err := other.AcquireOrForward(args, bridge.prepareRequest)
		if err != nil || primary {
			testio.Close(t, other)
			t.Fatalf("forward: primary=%t, err=%v", primary, err)
		}
		select {
		case got := <-bridge.Requests():
			if got.ActivateOnly != (len(args) == 0) || !slices.Equal(got.Args, args) ||
				len(got.Paths) != len(args) {
				t.Fatalf("forwarded %d args and %d paths, want %d", len(got.Args), len(got.Paths), len(args))
			}
		default:
			t.Fatal("forward acknowledged before the request was queued")
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	next := launch.New(endpoint, nil)
	defer testio.Close(t, next)
	if ok, err := next.AcquireOrForward(nil, bridge.prepareRequest); err != nil || !ok {
		t.Fatalf("could not start a new primary after close: %v", err)
	}
}

func TestPureIPCExpiration(t *testing.T) {
	b := newSingleInstanceBridge(SortNatural)
	req := launch.Request{ActivateOnly: true, ExpiresAt: time.Now().Add(-time.Second).UnixMilli()}
	if b.prepareRequest(req).OK || len(b.requests) != 0 {
		t.Fatal("expired request reached the viewer")
	}
	req.ExpiresAt = 0
	if !b.prepareRequest(req).OK || len(b.requests) != 1 {
		t.Fatal("rejected a client that predates request expiration")
	}
}
