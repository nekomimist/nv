//go:build windows && cgo && native_decode

package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"nv/internal/viewer"
)

func testWindowHandle(t *testing.T, w *window) uintptr {
	t.Helper()
	user := windows.NewLazySystemDLL("user32.dll")
	title := t.TempDir()
	w.Title(title)
	wide, err := windows.UTF16PtrFromString(title)
	if err != nil {
		t.Fatal(err)
	}
	hwnd, _, _ := user.NewProc("FindWindowW").Call(0, uintptr(unsafe.Pointer(wide)))
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil || pid != windows.GetCurrentProcessId() {
		t.Fatalf("cannot identify the test window: %v", err)
	}
	return hwnd
}

// Send a wide DROPFILES block to this test's own hidden window. Using
// SendMessage exercises the real window procedure and shell cleanup.
func dropTarget(t *testing.T, w *window) func(...string) {
	t.Helper()
	hwnd := testWindowHandle(t, w)
	user := windows.NewLazySystemDLL("user32.dll")
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	style, _, _ := user.NewProc("GetWindowLongPtrW").Call(hwnd, ^uintptr(19)) // GWL_EXSTYLE
	if style&0x10 == 0 {
		t.Fatal("missing WS_EX_ACCEPTFILES")
	}
	return func(paths ...string) {
		t.Helper()
		// Byte offset to the names, zero coordinates and fNC, fWide=TRUE.
		block := []uint16{20, 0, 0, 0, 0, 0, 0, 0, 1, 0}
		for _, path := range paths {
			text, err := windows.UTF16FromString(path)
			if err != nil {
				t.Fatal(err)
			}
			block = append(block, text...)
		}
		block = append(block, 0)
		size := uintptr(2 * len(block))
		p, _, err := kernel.NewProc("GlobalAlloc").Call(0, size)
		if p == 0 {
			t.Fatal(err)
		}
		_, _, _ = kernel.NewProc("RtlMoveMemory").Call(p, uintptr(unsafe.Pointer(&block[0])), size)
		_, _, _ = user.NewProc("SendMessageW").Call(hwnd, 0x233, p, 0) // WM_DROPFILES transfers ownership.
	}
}

func TestWindowDropPaths(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	drop := dropTarget(t, w)
	dir := t.TempDir()
	want := []string{filepath.Join(dir, "本 1.zip"),
		filepath.Join(dir, strings.Repeat("長いフォルダ名", 20), strings.Repeat("本棚", 70), "頁 📖.png"),
		filepath.Join(dir, "2.jpg")}
	drop("discard.png")
	drop(want...)
	if got, err := w.droppedPaths(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("drop = %q, %v", got, err)
	}
	if stale, err := w.droppedPaths(); err != nil || len(stale) != 0 {
		t.Fatal("replayed a completed drop")
	}
	drop("closed before dispatch.png")
}

func TestWindowDropAndOpen(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	w := &testWindow{window: raw}
	drop := dropTarget(t, raw)
	s := viewer.NewSession(w, nil, 0)
	defer s.Close()
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"画像10.png", "画像2.png"} {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 10, 20)))
		if closeErr := f.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, f.Name())
	}
	drop(paths[0])
	w.await(t, s, "[2/2]  "+paths[0], 1)
	drop(t.TempDir())
	w.await(t, s, "no supported images", 1)
	s.Move(-1)
	w.await(t, s, "[1/2]  "+paths[1], 2)
	drop(paths...)
	w.await(t, s, "[1/2]  "+paths[0], 3)
}

func (w *testWindow) await(t *testing.T, s *viewer.Session, title string, uploads int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	done := make(chan struct{})
	alarm := time.AfterFunc(time.Until(deadline), func() {
		w.Wake()
		close(done)
	})
	defer func() {
		if !alarm.Stop() {
			<-done
		}
	}()
	for !strings.Contains(w.title, title) || w.uploaded != uploads {
		if time.Now().After(deadline) || !w.dispatch(s) || w.failure != nil {
			t.Fatalf("title %q, uploads %d: %v", w.title, w.uploaded, w.failure)
		}
	}
}
