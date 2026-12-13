// Package launch forwards viewer requests over local named pipes or Unix sockets.
package launch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"time"
)

const (
	ioTimeout = 3 * time.Second
	// The regular viewer also collects files and archives before replying.
	replyTimeout = 30 * time.Second
	// Do not let a broken local peer feed a decoder unbounded JSON.
	maxMessage = 8 << 20
)

type connection interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

type listener interface {
	Accept() (connection, error)
	Close() error
}

var errEndpointInUse = errors.New("single-instance endpoint already in use")

type Request struct {
	ActivateOnly bool     `json:"activate_only"`
	Args         []string `json:"args,omitempty"`
	// Both endpoints use the same host clock. Older clients omit this.
	ExpiresAt int64 `json:"expires_at_ms,omitempty"`
}

func (r Request) Expired() bool {
	return r.ExpiresAt > 0 && time.Now().UnixMilli() >= r.ExpiresAt
}

type Response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type Manager struct {
	endpoint string
	warn     func(event string, err error)
	listener listener
	mu       sync.Mutex
	active   connection
	closed   bool
}

// A Handler runs on the listener goroutine. Each response acknowledges
// that the primary accepted or rejected the request.
type Handler func(Request) Response

// New derives a stable endpoint from the identity of the desired instance.
// Call AcquireOrForward once. The primary must close the manager on exit.
func New(identity string, warn func(event string, err error)) *Manager {
	return &Manager{endpoint: endpointName(identity), warn: warn}
}

func (m *Manager) report(event string, err error) {
	if m.warn != nil {
		m.warn(event, err)
	}
}

// AcquireOrForward returns true for the new primary. Otherwise it forwards
// absolute paths (or an activation request) and waits for acknowledgement.
func (m *Manager) AcquireOrForward(args []string, handle Handler) (bool, error) {
	listener, err := listen(m.endpoint)
	if err == nil {
		m.listener = listener
		go m.serve(handle)
		return true, nil
	}

	if !errors.Is(err, errEndpointInUse) {
		return false, err
	}

	req, err := newForwardRequest(args)
	if err != nil {
		return false, err
	}

	resp, err := m.send(req, replyTimeout)
	if err != nil {
		return false, err
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "request rejected by existing instance"
		}
		return false, errors.New(resp.Error)
	}
	return false, nil
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed || m.listener == nil {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	active := m.active
	m.mu.Unlock()
	if active != nil {
		_ = active.Close()
	}
	return m.listener.Close()
}

func (m *Manager) serve(handle Handler) {
	for {
		conn, err := m.listener.Accept()
		if err != nil {
			if isListenerClosed(err) {
				return
			}
			m.report("accept_failed", err)
			continue
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			_ = conn.Close()
			return
		}
		m.active = conn
		m.mu.Unlock()
		m.handleConn(conn, handle)
		m.mu.Lock()
		m.active = nil
		m.mu.Unlock()
	}
}

// Shutdown may have already closed an active connection. The response
// determines whether a launch was accepted, even if teardown fails.
func closeConnection(conn connection) { _ = conn.Close() }

func (m *Manager) handleConn(conn connection, handle Handler) {
	defer closeConnection(conn)
	if err := conn.SetDeadline(time.Now().Add(ioTimeout)); err != nil {
		m.report("set_deadline_failed", err)
		return
	}

	var req Request
	if err := json.NewDecoder(io.LimitReader(conn, maxMessage)).Decode(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			_ = json.NewEncoder(conn).Encode(Response{Error: "invalid request"})
		}
		return
	}

	resp := handle(req)
	if err := conn.SetDeadline(time.Now().Add(ioTimeout)); err != nil {
		m.report("set_deadline_failed", err)
		return
	}
	if err := json.NewEncoder(conn).Encode(resp); err != nil {
		m.report("encode_response_failed", err)
	}
}

func (m *Manager) send(req Request, wait time.Duration) (Response, error) {
	conn, err := dial(m.endpoint, ioTimeout)
	if err != nil {
		return Response{}, err
	}
	defer closeConnection(conn)

	deadline := time.Now().Add(wait)
	req.ExpiresAt = deadline.UnixMilli()
	if err := conn.SetDeadline(time.Now().Add(ioTimeout)); err != nil {
		return Response{}, err
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.NewDecoder(io.LimitReader(conn, maxMessage)).Decode(&resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}

func newForwardRequest(args []string) (Request, error) {
	if len(args) == 0 {
		return Request{ActivateOnly: true}, nil
	}

	normalizedArgs := make([]string, 0, len(args))
	for _, arg := range args {
		absPath, err := filepath.Abs(arg)
		if err != nil {
			return Request{}, fmt.Errorf("normalize launch arg %q: %w", arg, err)
		}
		normalizedArgs = append(normalizedArgs, filepath.Clean(absPath))
	}

	return Request{
		Args: normalizedArgs,
	}, nil
}

func endpointName(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return "nv-" + hex.EncodeToString(sum[:8])
}
