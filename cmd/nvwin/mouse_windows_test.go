//go:build windows && cgo && native_decode

package main

import (
	"image"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"nv/internal/actions"
	"nv/internal/config"
	"nv/internal/viewer"
)

func TestNativePointerMessages(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	c := config.Defaults()
	c.MouseSettings.DoubleClickTime = 100
	p := profile{active: c, overrides: actions.Overrides{Mouse: map[string][]string{
		"toggle_book_mode":         {"LeftClick", "Ctrl+RightClick", "Back", "WheelDown"},
		"toggle_reading_direction": {"DoubleLeftClick", "Shift+LeftClick", "Forward", "WheelRight"},
	}}}
	w, err := openWithProfile(true, p)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	s := viewer.NewSession(w, nil, 0)
	defer s.Close()
	hwnd := testWindowHandle(t, w)
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
	send := func(msg, wp, lp uintptr) { _, _, _ = proc.Call(hwnd, msg, wp, lp) }
	drain := func() {
		t.Helper()
		send(0x10, 0, 0) // WM_CLOSE is a FIFO sentinel, not DestroyWindow.
		for w.dispatch(s) {
		}
	}
	const x = uintptr(0x00100010)
	left := func(mods uintptr) { send(0x201, mods|1, x); send(0x202, mods, x) }
	expect := func(book, rtl bool) {
		t.Helper()
		if got := w.profile.active; got.BookMode != book || got.RightToLeft != rtl {
			t.Fatalf("book=%v, RTL=%v; wanted %v, %v", got.BookMode, got.RightToLeft, book, rtl)
		}
	}
	left(0)
	left(0)
	drain()
	expect(false, true) // no first or trailing single click
	left(4)             // MK_SHIFT has no double-click mapping, no waiting
	drain()
	expect(false, false)
	send(0x201, 1, x)
	send(0x200, 1, x+10)
	send(0x202, 0, x)
	drain()
	expect(false, false)
	send(0x204, 10, x) // MK_CONTROL + right
	send(0x205, 0, x)
	drain()
	expect(true, false)
	for i := uintptr(1); i <= 2; i++ {
		send(0x20b, i<<16, x)
		send(0x20c, i<<16, x)
	}
	drain()
	expect(false, true)
	send(0x20a, 0xffc40000, 0) // half a negative notch
	drain()
	expect(false, true)
	send(0x20a, 0xffc40000, 0)
	send(0x20e, 120<<16, 0) // WM_MOUSEHWHEEL
	drain()
	expect(true, false)
	left(0)
	drain()
	expect(true, false) // deferred single
	done := make(chan struct{})
	timer := time.AfterFunc(3*time.Second, func() { w.Wake(); close(done) })
	defer func() {
		if !timer.Stop() {
			<-done
		}
	}()
	for w.profile.active.BookMode {
		if !w.dispatch(s) {
			t.Fatal("unexpected quit")
		}
		select {
		case <-done:
			t.Fatal("missing single click")
		default:
		}
	}
	expect(false, false)
	left(0)
	send(0x1f, 0, 0) // WM_CANCELMODE cancels an outstanding single
	left(0)
	left(0)
	drain()
	expect(false, true)
	w.profile.active.MouseSettings.EnableMouse = false
	w.configureMouse()
	left(0)
	send(0x20e, 120<<16, 0)
	drain()
	expect(false, true)
	if help := w.controlHelp(); strings.Contains(help, "Left drag") || strings.Contains(help, "Wheel ↑") {
		t.Fatal("showed disabled mouse input")
	}
}

func TestWheelBindings(t *testing.T) {
	c := config.Defaults()
	c.MouseSettings.WheelInverted = true
	c.MouseSettings.WheelSensitivity = .5
	w := &window{profile: profile{active: c}, bindings: compileBindings(actions.Overrides{Mouse: map[string][]string{"exit": {"WheelDown", "Shift+WheelUp"}}})}
	scroll := func(delta, flags int) bool { return w.scroll(nil, false, delta, flags, image.Point{}) }
	if !scroll(120, 0) || !scroll(-120, shiftFlag) || scroll(-120, shiftFlag) {
		t.Fatal("wheel inversion, sensitivity or modifier isolation lost")
	}
	d := compileBindings(actions.Overrides{})
	if err := actions.ValidateMouse(d.mouse); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"LeftClick": "next", "RightClick": "previous", "DoubleLeftClick": "fullscreen", "WheelUp": "zoom_in", "WheelDown": "zoom_out", "MiddleClick": "toggle_book_mode"} {
		if got := d.inputs[gesture(name, 0)].id; got != id {
			t.Errorf("%s=%s want %s", name, got, id)
		}
	}
}
