package main

import (
	"fmt"
	"path/filepath"
	"sync"

	"github.com/hajimehoshi/ebiten/v2"

	"nv/internal/launch"
)

const singleInstanceRequestQueueSize = 8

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

func (b *singleInstanceBridge) prepareRequest(req launch.Request) launch.Response {
	if req.Expired() {
		return launch.Response{Error: "launch request expired"}
	}
	if req.ActivateOnly {
		return b.enqueue(pendingLaunchRequest{ActivateOnly: true})
	}

	if len(req.Args) == 0 {
		return launch.Response{OK: false, Error: "missing launch arguments"}
	}

	paths, err := collectImages(req.Args, b.currentSortMethod())
	if err != nil {
		return launch.Response{OK: false, Error: err.Error()}
	}
	if len(paths) == 0 {
		return launch.Response{OK: false, Error: "no images found"}
	}

	// Enumeration can outlast the caller's wait. Do not switch the
	// running viewer to an abandoned collection after that timeout.
	if req.Expired() {
		return launch.Response{Error: "launch request expired"}
	}
	return b.enqueue(pendingLaunchRequest{
		Args:  req.Args,
		Paths: paths,
	})
}

func (b *singleInstanceBridge) enqueue(req pendingLaunchRequest) launch.Response {
	select {
	case b.requests <- req:
		return launch.Response{OK: true}
	default:
		return launch.Response{OK: false, Error: "existing instance is busy"}
	}
}

func newSingleInstanceManager(configPath string) (*launch.Manager, error) {
	normalized, err := normalizeConfigPath(configPath)
	if err != nil {
		return nil, err
	}
	return launch.New(normalized, func(event string, err error) {
		warnKV("single_instance", event, "error", err)
	}), nil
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
