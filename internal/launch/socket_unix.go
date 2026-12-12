//go:build !windows

package launch

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type socketListener struct {
	net.Listener
}

func listen(endpoint string) (listener, error) {
	path, err := socketPath(endpoint)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("unix", path)
	if err == nil {
		return &socketListener{Listener: listener}, nil
	}

	if !errors.Is(err, syscall.EADDRINUSE) {
		return nil, err
	}

	if err := checkStaleSocket(path); err != nil {
		return nil, err
	}

	listener, err = net.Listen("unix", path)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return nil, errEndpointInUse
		}
		return nil, err
	}
	return &socketListener{Listener: listener}, nil
}

// Only a refused connection to the same socket indicates an abandoned
// endpoint. A timeout can also mean the current primary is just busy.
func checkStaleSocket(path string) error {
	before, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if before.Mode()&os.ModeSocket == 0 {
		return &os.PathError{Op: "listen", Path: path, Err: syscall.EADDRINUSE}
	}
	conn, err := net.DialTimeout("unix", path, 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return errEndpointInUse
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}
	after, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) {
		return errEndpointInUse
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func dial(endpoint string, timeout time.Duration) (connection, error) {
	path, err := socketPath(endpoint)
	if err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", path, timeout)
}

func isListenerClosed(err error) bool {
	return errors.Is(err, net.ErrClosed)
}

func (l *socketListener) Accept() (connection, error) {
	return l.Listener.Accept()
}

func socketPath(endpoint string) (string, error) {
	runtimeDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}

	dir := filepath.Join(runtimeDir, "nekomimist", "nv")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, endpoint+".sock"), nil
}
