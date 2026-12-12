package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func localEndpoint(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	return singleInstanceEndpoint(dir)
}

func TestPureIPCListener(t *testing.T) {
	endpoint := localEndpoint(t)
	listener, err := listenSingleInstance(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := dialSingleInstance(endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.SetDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("silent client: %v", err)
	}
	client.Close()
	server.Close()
	// There is no active connection and Accept has not been called
	// again. Another process must still see an existing primary.
	other, err := listenSingleInstance(endpoint)
	if other != nil {
		defer other.Close()
	}
	if !errors.Is(err, errSingleInstanceEndpointInUse) {
		t.Fatalf("lost ownership between accepts: %v", err)
	}
}

func TestPureIPCReplyTimeout(t *testing.T) {
	m := &singleInstanceManager{endpoint: localEndpoint(t)}
	listener, err := listenSingleInstance(m.endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	// The OS accepts a small request even though the primary is stalled.
	_, err = m.send(singleInstanceRequest{ActivateOnly: true}, 25*time.Millisecond)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("silent server: %v", err)
	}
}

func TestPureIPCIdleClose(t *testing.T) {
	endpoint := localEndpoint(t)
	listener, err := listenSingleInstance(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		conn, err := listener.Accept()
		if conn != nil {
			conn.Close()
		}
		done <- err
	}()
	<-started
	// Exercise the idle server path as well as Close racing with startup.
	time.Sleep(5 * time.Millisecond)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !isSingleInstanceListenerClosed(err) {
			t.Fatalf("accept after close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not interrupt Accept")
	}
}

func TestPureIPCBurst(t *testing.T) {
	endpoint := localEndpoint(t)
	m := &singleInstanceManager{endpoint: endpoint}
	bridge := newSingleInstanceBridge(SortNatural)
	primary, err := m.AcquireOrForward(nil, bridge)
	if err != nil || !primary {
		t.Fatalf("start primary: %t, %v", primary, err)
	}
	defer m.Close()
	done := make(chan error, cap(bridge.requests))
	for range cap(done) {
		go func() {
			other := &singleInstanceManager{endpoint: endpoint}
			primary, err := other.AcquireOrForward(nil, bridge)
			if primary {
				other.Close()
				err = errors.New("started a second primary")
			}
			done <- err
		}()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	resp, err := m.send(singleInstanceRequest{ActivateOnly: true}, time.Second)
	if err != nil || resp.OK || resp.Error != "existing instance is busy" || len(bridge.requests) != cap(done) {
		t.Fatalf("full queue: %v, %v, len=%d", resp, err, len(bridge.requests))
	}
}

func TestPureIPCClose(t *testing.T) {
	m := &singleInstanceManager{endpoint: localEndpoint(t)}
	bridge := newSingleInstanceBridge(SortNatural)
	primary, err := m.AcquireOrForward(nil, bridge)
	if err != nil || !primary {
		t.Fatalf("start primary: %t, %v", primary, err)
	}
	defer m.Close()
	client, err := dialSingleInstance(m.endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err = client.Write([]byte("{")); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		active := m.active != nil
		m.mu.Unlock()
		if active {
			break
		}
		if time.Now().After(until) {
			t.Fatal("no active connection")
		}
		time.Sleep(time.Millisecond)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("server did not release the incomplete request on close: %v", err)
	}
	if len(bridge.requests) != 0 {
		t.Fatal("incomplete request reached UI")
	}
}

func TestPureIPCForward(t *testing.T) {
	endpoint := localEndpoint(t)
	m := &singleInstanceManager{endpoint: endpoint}
	bridge := newSingleInstanceBridge(SortNatural)
	primary, err := m.AcquireOrForward(nil, bridge)
	if err != nil || !primary {
		t.Fatalf("start primary: %t, %v", primary, err)
	}
	defer m.Close()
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
		other := &singleInstanceManager{endpoint: endpoint}
		primary, err := other.AcquireOrForward(args, bridge)
		if err != nil || primary {
			other.Close()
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
	next, err := listenSingleInstance(endpoint)
	if err != nil {
		t.Fatalf("could not start a new primary after close: %v", err)
	}
	next.Close()
}

func TestPureIPCExpiration(t *testing.T) {
	b := newSingleInstanceBridge(SortNatural)
	req := singleInstanceRequest{ActivateOnly: true, ExpiresAt: time.Now().Add(-time.Second).UnixMilli()}
	if b.prepareRequest(req).OK || len(b.requests) != 0 {
		t.Fatal("expired request reached the viewer")
	}
	req.ExpiresAt = 0
	if !b.prepareRequest(req).OK || len(b.requests) != 1 {
		t.Fatal("rejected a client that predates request expiration")
	}
}
