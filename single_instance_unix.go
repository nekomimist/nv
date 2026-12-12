//go:build !windows

package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type unixSingleInstanceListener struct {
	net.Listener
}

func listenSingleInstance(endpoint string) (singleInstanceListener, error) {
	socketPath, err := unixSingleInstanceSocketPath(endpoint)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("unix", socketPath)
	if err == nil {
		return &unixSingleInstanceListener{Listener: listener}, nil
	}

	if !errors.Is(err, syscall.EADDRINUSE) {
		return nil, err
	}

	if err := checkStaleSocket(socketPath); err != nil {
		return nil, err
	}

	listener, err = net.Listen("unix", socketPath)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return nil, errSingleInstanceEndpointInUse
		}
		return nil, err
	}
	return &unixSingleInstanceListener{Listener: listener}, nil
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
		return errSingleInstanceEndpointInUse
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
		return errSingleInstanceEndpointInUse
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func dialSingleInstance(endpoint string, timeout time.Duration) (singleInstanceConn, error) {
	socketPath, err := unixSingleInstanceSocketPath(endpoint)
	if err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", socketPath, timeout)
}

func isSingleInstanceListenerClosed(err error) bool {
	return errors.Is(err, net.ErrClosed)
}

func (l *unixSingleInstanceListener) Accept() (singleInstanceConn, error) {
	return l.Listener.Accept()
}

func unixSingleInstanceSocketPath(endpoint string) (string, error) {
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
