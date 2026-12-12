//go:build windows && cgo && native_decode

package main

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"nv/internal/collection"
	"nv/internal/viewer"
)

func TestControls(t *testing.T) {
	help := controlHelp()
	seen := map[int]bool{}
	for _, c := range controls {
		if !strings.Contains(help, c.help) {
			t.Errorf("help is missing %q", c.help)
		}
		for _, k := range c.keys {
			if seen[k] {
				t.Fatalf("duplicate binding %#x", k)
			}
			seen[k] = true
			key, shift := k&255, k&shifted != 0
			if command(key, shift, false) != c.keys[0] || (command(key, shift, true) != 0) != c.repeat {
				t.Errorf("wrong binding or autorepeat for %#x", k)
			}
		}
	}
	if command('B', true, false) != 'T' || command('B', false, false) != 'B' ||
		command(0x22, true, true) != 'N' || command(0x25, true, true) != 'P' ||
		command(0x0d, false, true) != 0 || command(0xbc, false, false) != 0 {
		t.Fatal("modifier or repeat handling changed")
	}
}

// Locate only dialogs belonging to the current UI thread. Tests may run
// while an independent copy of the viewer is on the desktop.
func findPanel(title string) uintptr {
	user := windows.NewLazySystemDLL("user32.dll")
	name, _ := windows.UTF16PtrFromString("NV - " + title)
	var hwnd uintptr
	for {
		hwnd, _, _ = user.NewProc("FindWindowExW").Call(0, hwnd, 0, uintptr(unsafe.Pointer(name)))
		if hwnd == 0 {
			return 0
		}
		if thread, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), nil); err == nil && thread == windows.GetCurrentThreadId() {
			return hwnd
		}
	}
}

func panelField(t *testing.T, title string) (uintptr, uintptr, string) {
	t.Helper()
	user := windows.NewLazySystemDLL("user32.dll")
	p := findPanel(title)
	if p == 0 {
		t.Fatalf("missing %s panel", title)
	}
	edit, _, _ := user.NewProc("GetDlgItem").Call(p, 101)
	buf := make([]uint16, 2048)
	if n, _, _ := user.NewProc("GetWindowTextW").Call(edit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n == 0 {
		t.Fatalf("missing %s content", title)
	}
	return p, edit, windows.UTF16ToString(buf)
}

func TestWindowPageDialog(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	w := &testWindow{window: raw}
	p := filepath.Join(t.TempDir(), "page.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, image.NewGray(image.Rect(0, 0, 5, 6)))
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]collection.ImagePath, 70001)
	paths[0].Path, paths[70000].Path = p, p
	s := viewer.NewSession(w, paths, 0)
	defer s.Close()
	w.await(t, s, "[1/70001]", 1)
	w.key(s, 'G', false, false)
	dlg, edit, text := panelField(t, "Go to page")
	if text != "1" {
		t.Fatalf("initial page %q", text)
	}
	user := windows.NewLazySystemDLL("user32.dll")
	send := user.NewProc("SendMessageW")
	set := func(value string) {
		n, _ := windows.UTF16PtrFromString(value)
		if ok, _, _ := user.NewProc("SetWindowTextW").Call(edit, uintptr(unsafe.Pointer(n))); ok == 0 {
			t.Fatalf("setting page %q failed", value)
		}
	}
	for _, value := range []string{"", "0", "70002", "12a", "000000000012", "4294967297"} {
		set(value)
		send.Call(dlg, 0x111, 1, 0) // WM_COMMAND, IDOK
		if findPanel("Go to page") != dlg {
			t.Fatalf("accepted %q", value)
		}
	}
	set("70001")
	// Let IsDialogMessage dispatch Enter to the default button.
	user.NewProc("PostMessageW").Call(edit, 0x100, 0x0d, 1)
	w.await(t, s, "[70001/70001]", 2)
	if findPanel("Go to page") != 0 {
		t.Fatal("accepted page left the dialog open")
	}
	w.showPageInput(s.PageNumbers())
	dlg, _, text = panelField(t, "Go to page")
	if text != "70001" {
		t.Fatalf("wrong preselected page %q", text)
	}
	send.Call(dlg, 0x111, 2, 0) // IDCANCEL
	if findPanel("Go to page") != 0 {
		t.Fatal("cancel did not dismiss the dialog")
	}
	w.key(s, 0x70, false, false)
	help, _, text := panelField(t, "Controls")
	if text != controlHelp() {
		t.Fatalf("native help text: %q", text)
	}
	s.First()
	w.await(t, s, "[1/70001]", 3)
	if findPanel("Controls") != help {
		t.Fatal("unexpectedly closed help on a load completion")
	}
	w.showPageInput(s.PageNumbers())
	w.open(s, []string{p})
	w.await(t, s, "[1/1]", 4)
	if findPanel("Controls") != 0 || findPanel("Go to page") != 0 {
		t.Fatal("a dialog survived a collection change")
	}
}

// Check the native controls independently of a Direct2D swap chain.
func TestDialogControls(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	w.showPageInput(0, 0)
	if findPanel("Go to page") != 0 {
		t.Fatal("offered a jump with no collection")
	}
	w.showPageInput(91023, 123456)
	dlg, _, text := panelField(t, "Go to page")
	if text != "91023" {
		t.Fatalf("page input: %q", text)
	}
	windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW").Call(dlg, 0x10, 0, 0) // WM_CLOSE
	if findPanel("Go to page") != 0 {
		t.Fatal("failed to close page input")
	}
	w.showHelp()
	if _, _, text := panelField(t, "Controls"); text != controlHelp() {
		t.Fatalf("help text: %q", text)
	}
}

func TestWindowFullscreenError(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	failure := errors.New("failed to open 本 📖.png")
	w.ReportError(failure)
	if findPanel("Error") != 0 || !strings.Contains(w.title, failure.Error()) {
		t.Fatal("windowed errors should appear in the title")
	}
	w.fullscreen()
	w.ReportError(failure)
	if _, _, text := panelField(t, "Error"); text != failure.Error() {
		t.Fatalf("fullscreen error text %q", text)
	}
	w.Title("NV")
	if findPanel("Error") != 0 {
		t.Fatal("stale error survived a successful status")
	}
}
