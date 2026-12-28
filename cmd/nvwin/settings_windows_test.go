//go:build windows && cgo && native_decode

package main

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"nv/internal/collection"
	"nv/internal/config"
	"nv/internal/viewer"
)

// Exercise real Win32 controls even on a desktop without a swap chain.
type settingsSurface struct{ *window }

func (*settingsSurface) Draw(viewer.Placement, int, image.Point, image.Point, image.Point) error {
	return nil
}

func TestSettingsDialog(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := t.TempDir()
	path := filepath.Join(dir, "設定.json")
	opt, _, err := parseOptions([]string{"-c", path, "-cache-mib=35"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := openWithProfile(true, opt.profile)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	w.resize(460, 340)
	s := viewer.NewSessionWithOptions(&settingsSurface{w}, nil, 0, opt.Options)
	defer s.Close()

	user := windows.NewLazySystemDLL("user32.dll")
	send := user.NewProc("SendMessageW")
	post := user.NewProc("PostMessageW")
	get := user.NewProc("GetDlgItem")
	var dlg uintptr
	open := func() {
		t.Helper()
		if !w.key(s, 'O', 0) {
			t.Fatal("settings closed NV")
		}
		dlg = findPanel("Settings")
		if dlg == 0 {
			t.Fatal("missing settings")
		}
	}
	child := func(id int) uintptr {
		t.Helper()
		h, _, _ := get.Call(dlg, uintptr(id))
		if h == 0 {
			t.Fatalf("missing control %d", id)
		}
		return h
	}
	ids := map[string]int{}
	defaults := config.Defaults()
	for _, sec := range config.Sections(&defaults) {
		for _, field := range sec.Fields {
			ids[field.Label] = 300 + len(ids)
		}
	}
	edit := func(name, value string) {
		t.Helper()
		text, _ := windows.UTF16PtrFromString(value)
		if ok, _, _ := user.NewProc("SetWindowTextW").Call(child(ids[name]), uintptr(unsafe.Pointer(text))); ok == 0 {
			t.Fatal("set", name)
		}
	}
	read := func(id int) string {
		buf := [1024]uint16{}
		if n, _, err := user.NewProc("GetWindowTextW").Call(child(id), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n == 0 {
			t.Fatalf("empty field %d: %v", id, err)
		}
		return windows.UTF16ToString(buf[:])
	}
	command := func(id uintptr) { _, _, _ = send.Call(dlg, 0x111, id, 0) }
	save := func() {
		t.Helper()
		command(1)
		if !w.dispatch(s) {
			t.Fatal("save closed NV")
		}
	}
	const cache = "Decoded page cache (MiB)"
	open()
	if read(ids[cache]) != "35" {
		t.Fatal("missing CLI override")
	}
	edit(cache, "2")
	command(2)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || s.CacheStats().Budget != 35<<20 || findPanel("Settings") != 0 {
		t.Fatal("Cancel applied changes")
	}
	open()
	command(203) // Memory
	edit(cache, "12")
	edit("Maximum cached pages", "5")
	edit("Wheel sensitivity", "0.001")
	edit("Window height", "330")
	_, _, _ = send.Call(child(ids["Page order"]), 0x14e, 2, 0) // CB_SETCURSEL
	_, _, _ = send.Call(child(ids["Initial zoom"]), 0x14e, 1, 0)
	_, _, _ = send.Call(child(ids["Show facing pages in book mode"]), 0xf1, 1, 0) // BM_SETCHECK
	_, _, _ = send.Call(child(ids["Use fast downscaling"]), 0xf1, 1, 0)
	w.resize(470, 350)
	w.key(s, 'T', 0)
	w.showSettings()
	if findPanel("Settings") != dlg || read(ids[cache]) != "12" {
		t.Fatal("opening settings lost pending edits")
	}
	save()
	if !strings.Contains(read(105), "Wheel sensitivity") || s.Info().Book || s.CacheStats().Budget != 35<<20 {
		t.Fatal("invalid setting committed", read(105))
	}
	style, _, _ := user.NewProc("GetWindowLongW").Call(child(ids["Wheel sensitivity"]), ^uintptr(15))
	if style&0x10000000 == 0 {
		t.Fatal("did not reveal invalid field")
	}
	edit("Wheel sensitivity", strings.Repeat("0", 77)+"1")
	save()
	if !strings.Contains(read(105), "Wheel sensitivity") {
		t.Fatal("accepted long value")
	}
	edit("Wheel sensitivity", "1.25")
	w.profile.path = dir
	save()
	if !strings.Contains(read(105), "Save failed") || s.Info().Book || w.fastScale || read(ids[cache]) != "12" {
		t.Fatal("failed save discarded or enabled edits", read(105))
	}
	w.profile.path = path
	save()
	if findPanel("Settings") != 0 {
		t.Fatal(read(105))
	}
	c := config.Load(path)
	if c.HasError || c.Config.CacheMiB != 12 || c.Config.MouseSettings.WheelSensitivity != 1.25 || c.Config.InitialZoomMode != "fit_width" || c.Config.WindowWidth != 470 || c.Config.WindowHeight != 330 || !c.Config.BookMode || !c.Config.RightToLeft || !c.Config.FastScale || !w.fastScale || w.normalSize() != image.Pt(470, 330) {
		t.Fatalf("saved basic settings %+v, size %v", c, w.normalSize())
	}
	if r := s.Info(); !r.RTL || !r.Book || r.Order != collection.Entry {
		t.Fatalf("live viewer %+v", r)
	}
	if c := s.CacheStats(); c.Budget != 12<<20 || c.Limit != 5 {
		t.Fatal(c)
	}

	open()
	edit(cache, "10")
	// Exercise dialog keyboard handling and consume any older wakeups.
	if ok, _, err := post.Call(child(ids[cache]), 0x100, 0x1b, 1); ok == 0 {
		t.Fatal(err)
	}
	for range 20 {
		w.Wake()
		if !w.dispatch(s) {
			t.Fatal("Escape quit the viewer")
		}
		if findPanel("Settings") == 0 {
			break
		}
	}
	if findPanel("Settings") != 0 || s.CacheStats().Budget != 12<<20 {
		t.Fatal("Escape did not cancel")
	}
}
