//go:build windows && cgo && native_decode

package main

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"nv/internal/launch"
	"nv/internal/viewer"
	"nv/testdata/testio"
)

// Give every test its own endpoint, even when the user is running NV.
func testIdentity(t *testing.T, suffix string) string {
	t.Helper()
	key, err := instanceIdentity()
	if err != nil || !strings.HasPrefix(key, "nv-win32\x00") {
		t.Fatalf("preview identity: %v", err)
	}
	return key + "\x00test\x00" + suffix
}

func startTestInstance(t *testing.T, key string) *launch.Inbox {
	t.Helper()
	q := &launch.Inbox{}
	m := launch.New(key, nil)
	t.Cleanup(func() {
		q.Close()
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	if primary, err := m.AcquireOrForward(nil, q.Handle); err != nil || !primary {
		t.Fatalf("listener: primary=%v, err=%v", primary, err)
	}
	return q
}

func forward(t *testing.T, key string, args ...string) {
	t.Helper()
	m := launch.New(key, nil)
	defer testio.Close(t, m)
	if primary, err := m.AcquireOrForward(args, new(launch.Inbox).Handle); err != nil || primary {
		t.Fatalf("forward: primary=%v, err=%v", primary, err)
	}
}

// The child runs with a different working directory. Verify that the
// selected order and sender-relative paths survive the real pipe.
func TestPreviewForward(t *testing.T) {
	const child = "NV_TEST_FORWARD_CHILD"
	names := []string{"画像 10📖.png", "画像 2.png"}
	if dir := os.Getenv(child); dir != "" {
		forward(t, testIdentity(t, dir), names...)
		return
	}
	dir := t.TempDir()
	key := testIdentity(t, dir)
	q := startTestInstance(t, key)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPreviewForward$")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), child+"="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("launch: %v, %s", err, out)
	}
	forward(t, key) // activation cannot discard the pending paths
	got, ok := q.Take()
	if !ok || !slices.Equal(got, []string{filepath.Join(dir, names[0]), filepath.Join(dir, names[1])}) {
		t.Fatalf("received %q, pending=%t", got, ok)
	}
}

func TestWindowForward(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "本 1.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, image.NewGray(image.Rect(0, 0, 32, 33)))
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	key := testIdentity(t, dir)
	q := startTestInstance(t, key)
	forward(t, key, "old.png")
	forward(t, key, path)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	w := &testWindow{window: raw}
	s := viewer.NewSession(w, nil, 0)
	defer s.Close()
	w.attach(q)
	defer q.Close()
	w.await(t, s, "[1/1]  "+path, 1)
	forward(t, key, path)
	w.await(t, s, "[1/1]  "+path, 2)
}
