package launch

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nv/testdata/testio"
)

type bufferedConn struct{ *bytes.Buffer }

func (bufferedConn) SetDeadline(time.Time) error { return nil }
func (bufferedConn) Close() error                { return nil }

func TestMessageLimit(t *testing.T) {
	// A valid request beyond the byte budget must never reach a frontend.
	c := bufferedConn{new(bytes.Buffer)}
	c.Grow(maxMessage + 32)
	c.WriteString(`{"args":["`)
	for c.Len() < maxMessage {
		c.WriteString("test")
	}
	c.WriteString(`"]}`)
	var m Manager
	m.handleConn(c, func(Request) Response {
		t.Fatal("oversized launch accepted")
		return Response{}
	})
	if !bytes.Contains(c.Bytes(), []byte("invalid request")) || c.Len() > 128 {
		t.Fatalf("unexpected response or unread payload: %d bytes", c.Len())
	}
}

func localEndpoint(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	return endpointName(dir)
}

func TestPureIPCListener(t *testing.T) {
	endpoint := localEndpoint(t)
	listener, err := listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer testio.Close(t, listener)
	t.Run("silent client", func(t *testing.T) {
		client, err := dial(endpoint, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer testio.Close(t, client)
		server, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer testio.Close(t, server)
		if err := server.SetDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := server.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("silent client: %v", err)
		}
	})
	// There is no active connection and Accept has not been called
	// again. Another process must still see an existing primary.
	other, err := listen(endpoint)
	if other != nil {
		defer testio.Close(t, other)
	}
	if !errors.Is(err, errEndpointInUse) {
		t.Fatalf("lost ownership between accepts: %v", err)
	}
}

func TestPureIPCReplyTimeout(t *testing.T) {
	m := &Manager{endpoint: localEndpoint(t)}
	listener, err := listen(m.endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer testio.Close(t, listener)
	// The OS accepts a small request even though the primary is stalled.
	_, err = m.send(Request{ActivateOnly: true}, 25*time.Millisecond)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("silent server: %v", err)
	}
}

func TestPureIPCIdleClose(t *testing.T) {
	endpoint := localEndpoint(t)
	listener, err := listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		conn, err := listener.Accept()
		if conn != nil {
			err = errors.Join(err, conn.Close())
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
		if !isListenerClosed(err) {
			t.Fatalf("accept after close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not interrupt Accept")
	}
}

func TestPureIPCClose(t *testing.T) {
	m := &Manager{endpoint: localEndpoint(t)}
	requests := make(chan Request, 1)
	primary, err := m.AcquireOrForward(nil, func(r Request) Response {
		requests <- r
		return Response{OK: true}
	})
	if err != nil || !primary {
		t.Fatalf("start primary: %t, %v", primary, err)
	}
	defer testio.Close(t, m)
	client, err := dial(m.endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer testio.Close(t, client)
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
	if len(requests) != 0 {
		t.Fatal("incomplete request reached UI")
	}
}

func TestPureSingleInstanceEndpointDependsOnNormalizedConfigPath(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "viewer.json")

	first := endpointName(configPath)
	second := endpointName(filepath.Clean(filepath.Join(tempDir, ".", "viewer.json")))
	third := endpointName(filepath.Join(tempDir, "other.json"))

	if first != second {
		t.Fatalf("expected same endpoint for same normalized path, got %q and %q", first, second)
	}
	if first == third {
		t.Fatalf("expected different endpoint for different config paths, got %q", first)
	}
}

func TestPureNewForwardRequestNormalizesArgs(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(dir, "sample.png")
	req, err := newForwardRequest([]string{"./sample.png"})
	if err != nil {
		t.Fatalf("newForwardRequest failed: %v", err)
	}
	if req.ActivateOnly {
		t.Fatal("expected non-activate request")
	}
	if len(req.Args) != 1 {
		t.Fatalf("args len = %d, want 1", len(req.Args))
	}
	if req.Args[0] != imagePath {
		t.Fatalf("normalized arg = %q, want %q", req.Args[0], imagePath)
	}
}
