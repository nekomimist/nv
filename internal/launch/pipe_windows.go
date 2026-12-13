//go:build windows

package launch

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

type pipeListener struct {
	name    string
	accept  sync.Mutex // one owner of ConnectNamedPipe and its OVERLAPPED
	mu      sync.Mutex // protects pending, closed and the start of a connect
	pending windows.Handle
	closed  bool
}

func listen(endpoint string) (listener, error) {
	listener := &pipeListener{name: pipeName(endpoint)}

	handle, err := listener.newPipe(true)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, errEndpointInUse
		}
		return nil, err
	}

	listener.pending = handle
	return listener, nil
}

func dial(endpoint string, timeout time.Duration) (connection, error) {
	name := pipeName(endpoint)
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(timeout)
	for {
		handle, err := windows.CreateFile(
			path,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			// Forwarding paths only requires identification by the peer.
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION,
			0,
		)
		if err == nil {
			return os.NewFile(uintptr(handle), name), nil
		}

		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, err
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, os.ErrDeadlineExceeded
		}
		time.Sleep(min(remaining, 10*time.Millisecond))
	}
}

func isListenerClosed(err error) bool {
	return errors.Is(err, os.ErrClosed)
}

func (l *pipeListener) Accept() (connection, error) {
	l.accept.Lock()
	defer l.accept.Unlock()

	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(event) }()
	ov := windows.Overlapped{HEvent: event}
	var pin runtime.Pinner
	pin.Pin(&ov)
	defer pin.Unpin()

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, os.ErrClosed
	}
	handle := l.pending
	// Start before releasing mu so Close cannot miss the pending I/O.
	err = windows.ConnectNamedPipe(handle, &ov)
	l.mu.Unlock()
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		var n uint32
		err = windows.GetOverlappedResult(handle, &ov, &n, true)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, os.ErrClosed // Close owns the handle
	}

	// A pipe name disappears with its last handle. Reserve the next
	// instance before handing this one to a client or releasing it.
	next, createErr := l.newPipe(false)
	if createErr != nil {
		_ = windows.DisconnectNamedPipe(handle)
		return nil, createErr
	}
	l.pending = next
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		_ = windows.CloseHandle(handle)
		return nil, err
	}

	return os.NewFile(uintptr(handle), l.name), nil
}

func (l *pipeListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	handle := l.pending
	err := windows.CancelIoEx(handle, nil)
	l.mu.Unlock()
	// A completed connect can win the cancellation race. In both cases
	// wait for GetOverlappedResult to finish before closing the handle.
	l.accept.Lock()
	defer l.accept.Unlock()
	if errors.Is(err, windows.ERROR_NOT_FOUND) {
		err = nil
	}
	return errors.Join(err, windows.CloseHandle(handle))
}

func (l *pipeListener) newPipe(firstInstance bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(l.name)
	if err != nil {
		return 0, err
	}

	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if firstInstance {
		openMode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}

	return windows.CreateNamedPipe(
		name,
		openMode,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES,
		4096,
		4096,
		0,
		nil,
	)
}

func pipeName(endpoint string) string {
	return `\\.\pipe\` + endpoint
}
