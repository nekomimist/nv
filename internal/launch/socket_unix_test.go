//go:build !windows

package launch

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"

	"nv/testdata/testio"
)

func TestPureIPCStaleSocket(t *testing.T) {
	endpoint := localEndpoint(t)
	path, err := socketPath(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := listen(endpoint); !errors.Is(err, syscall.EADDRINUSE) {
		if l != nil {
			testio.Close(t, l)
		}
		t.Fatalf("unexpected error for occupied path: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("treated a regular file as an abandoned socket")
	}
}
