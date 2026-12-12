package main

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

	"github.com/hajimehoshi/ebiten/v2"
)

const (
	singleInstanceRequestQueueSize = 8
	instanceIOTimeout              = 3 * time.Second
	// The reply includes the result of collecting files and archives.
	instanceReplyTimeout = 30 * time.Second
)

type singleInstanceConn interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

type singleInstanceListener interface {
	Accept() (singleInstanceConn, error)
	Close() error
}

var errSingleInstanceEndpointInUse = errors.New("single-instance endpoint already in use")

type singleInstanceRequest struct {
	ActivateOnly bool     `json:"activate_only"`
	Args         []string `json:"args,omitempty"`
	// Both endpoints use the same host clock. Older clients omit this.
	ExpiresAt int64 `json:"expires_at_ms,omitempty"`
}

func (r singleInstanceRequest) expired() bool {
	return r.ExpiresAt > 0 && time.Now().UnixMilli() >= r.ExpiresAt
}

type singleInstanceResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type pendingLaunchRequest struct {
	ActivateOnly bool
	Args         []string
	Paths        []ImagePath
}

type singleInstanceBridge struct {
	requests   chan pendingLaunchRequest
	sortMethod int
	mu         sync.RWMutex
}

func newSingleInstanceBridge(initialSortMethod int) *singleInstanceBridge {
	return &singleInstanceBridge{
		requests:   make(chan pendingLaunchRequest, singleInstanceRequestQueueSize),
		sortMethod: initialSortMethod,
	}
}

func (b *singleInstanceBridge) Requests() <-chan pendingLaunchRequest {
	return b.requests
}

func (b *singleInstanceBridge) SetSortMethod(sortMethod int) {
	b.mu.Lock()
	b.sortMethod = sortMethod
	b.mu.Unlock()
}

func (b *singleInstanceBridge) currentSortMethod() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.sortMethod
}

func (b *singleInstanceBridge) prepareRequest(req singleInstanceRequest) singleInstanceResponse {
	if req.expired() {
		return singleInstanceResponse{Error: "launch request expired"}
	}
	if req.ActivateOnly {
		return b.enqueue(pendingLaunchRequest{ActivateOnly: true})
	}

	if len(req.Args) == 0 {
		return singleInstanceResponse{OK: false, Error: "missing launch arguments"}
	}

	paths, err := collectImages(req.Args, b.currentSortMethod())
	if err != nil {
		return singleInstanceResponse{OK: false, Error: err.Error()}
	}
	if len(paths) == 0 {
		return singleInstanceResponse{OK: false, Error: "no images found"}
	}

	// Enumeration can outlast the caller's wait. Do not switch the
	// running viewer to an abandoned collection after that timeout.
	if req.expired() {
		return singleInstanceResponse{Error: "launch request expired"}
	}
	return b.enqueue(pendingLaunchRequest{
		Args:  req.Args,
		Paths: paths,
	})
}

func (b *singleInstanceBridge) enqueue(req pendingLaunchRequest) singleInstanceResponse {
	select {
	case b.requests <- req:
		return singleInstanceResponse{OK: true}
	default:
		return singleInstanceResponse{OK: false, Error: "existing instance is busy"}
	}
}

type singleInstanceManager struct {
	endpoint string
	listener singleInstanceListener
	mu       sync.Mutex
	active   singleInstanceConn
	closed   bool
}

func newSingleInstanceManager(configPath string) (*singleInstanceManager, error) {
	normalizedConfigPath, err := normalizeConfigPath(configPath)
	if err != nil {
		return nil, err
	}

	return &singleInstanceManager{
		endpoint: singleInstanceEndpoint(normalizedConfigPath),
	}, nil
}

func (m *singleInstanceManager) AcquireOrForward(args []string, bridge *singleInstanceBridge) (bool, error) {
	listener, err := listenSingleInstance(m.endpoint)
	if err == nil {
		m.listener = listener
		go m.serve(bridge)
		return true, nil
	}

	if !errors.Is(err, errSingleInstanceEndpointInUse) {
		return false, err
	}

	req, err := newForwardRequest(args)
	if err != nil {
		return false, err
	}

	resp, err := m.send(req, instanceReplyTimeout)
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

func (m *singleInstanceManager) Close() error {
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

func (m *singleInstanceManager) serve(bridge *singleInstanceBridge) {
	for {
		conn, err := m.listener.Accept()
		if err != nil {
			if isSingleInstanceListenerClosed(err) {
				return
			}
			warnKV("single_instance", "accept_failed", "error", err)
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
		m.handleConn(conn, bridge)
		m.mu.Lock()
		m.active = nil
		m.mu.Unlock()
	}
}

func (m *singleInstanceManager) handleConn(conn singleInstanceConn, bridge *singleInstanceBridge) {
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(instanceIOTimeout)); err != nil {
		warnKV("single_instance", "set_deadline_failed", "error", err)
		return
	}

	var req singleInstanceRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			_ = json.NewEncoder(conn).Encode(singleInstanceResponse{Error: "invalid request"})
		}
		return
	}

	resp := bridge.prepareRequest(req)
	if err := conn.SetDeadline(time.Now().Add(instanceIOTimeout)); err != nil {
		warnKV("single_instance", "set_deadline_failed", "error", err)
		return
	}
	if err := json.NewEncoder(conn).Encode(resp); err != nil {
		warnKV("single_instance", "encode_response_failed", "error", err)
	}
}

func (m *singleInstanceManager) send(req singleInstanceRequest, replyTimeout time.Duration) (singleInstanceResponse, error) {
	conn, err := dialSingleInstance(m.endpoint, instanceIOTimeout)
	if err != nil {
		return singleInstanceResponse{}, err
	}
	defer conn.Close()

	deadline := time.Now().Add(replyTimeout)
	req.ExpiresAt = deadline.UnixMilli()
	if err := conn.SetDeadline(time.Now().Add(instanceIOTimeout)); err != nil {
		return singleInstanceResponse{}, err
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return singleInstanceResponse{}, err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return singleInstanceResponse{}, err
	}
	var resp singleInstanceResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return singleInstanceResponse{}, err
	}
	return resp, nil
}

func newForwardRequest(args []string) (singleInstanceRequest, error) {
	if len(args) == 0 {
		return singleInstanceRequest{ActivateOnly: true}, nil
	}

	normalizedArgs := make([]string, 0, len(args))
	for _, arg := range args {
		absPath, err := filepath.Abs(arg)
		if err != nil {
			return singleInstanceRequest{}, fmt.Errorf("normalize launch arg %q: %w", arg, err)
		}
		normalizedArgs = append(normalizedArgs, filepath.Clean(absPath))
	}

	return singleInstanceRequest{
		Args: normalizedArgs,
	}, nil
}

func normalizeConfigPath(configPath string) (string, error) {
	if configPath == "" {
		configPath = getConfigPath()
	}

	absPath, err := filepath.Abs(configPath)
	if err != nil {
		return "", fmt.Errorf("resolve config path %q: %w", configPath, err)
	}
	return filepath.Clean(absPath), nil
}

func singleInstanceEndpoint(normalizedConfigPath string) string {
	sum := sha256.Sum256([]byte(normalizedConfigPath))
	return "nv-" + hex.EncodeToString(sum[:8])
}

func bestEffortActivateWindow() {
	if ebiten.IsWindowMinimized() {
		ebiten.RestoreWindow()
	}
	ebiten.RequestAttention()
}

func initSingleInstanceBridge(bridge *singleInstanceBridge, g *Game) {
	g.instanceBridge = bridge
	g.externalOpenRequests = bridge.Requests()
	bridge.SetSortMethod(g.config.SortMethod)
}
