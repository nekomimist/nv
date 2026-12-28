//go:build windows && cgo && native_decode

package main

/*
#cgo CXXFLAGS: -std=c++17
#cgo LDFLAGS: -ld2d1 -ldwrite -luser32 -lshell32 -lgdi32
#cgo amd64 LDFLAGS: -static-libgcc -static-libstdc++
#include "window.h"
extern void nvRedrawDPI(uintptr_t session);
*/
import "C"

import (
	"fmt"
	"image"
	"log/slog"
	"math"
	"runtime/cgo"
	"unsafe"

	"nv/internal/buildinfo"
	"nv/internal/config"
	"nv/internal/launch"
	"nv/internal/viewer"

	"golang.org/x/sys/windows"
)

type window struct {
	infoSession   *viewer.Session
	info          annotation
	bindings      bindings
	wheel         wheelState
	profile       profile
	formValues    []config.FieldValue
	log           *slog.Logger
	ptr           *C.nv_window
	title         string
	isFullscreen  bool
	fastScale     bool
	partialUpload bool
	large         [2]largePage
	inbox         *launch.Inbox
}

func openWindow(hidden bool) (*window, error) {
	return openWithProfile(hidden, profile{active: config.Defaults()})
}

func openWithProfile(hidden bool, p profile) (*window, error) {
	var hide C.int
	if hidden {
		hide = 1
	}
	ptr := C.nv_open(hide)
	if ptr == nil {
		return nil, fmt.Errorf("cannot create Direct2D window")
	}
	w := &window{ptr: ptr, partialUpload: true, profile: p, bindings: compileBindings(p.overrides)}
	w.configureMouse()
	return w, nil
}

func wide(s string) *C.uint16_t {
	p, _ := windows.UTF16PtrFromString(s)
	return (*C.uint16_t)(unsafe.Pointer(p))
}

func showMessage(message string) {
	text, _ := windows.UTF16PtrFromString(message)
	title, _ := windows.UTF16PtrFromString("NV")
	_, _ = windows.MessageBox(0, text, title, windows.MB_ICONINFORMATION)
}

func (w *window) warn(message string) { C.nv_show_panel(w.ptr, C.NV_WARNING, wide(message), 0, 0) }

func (w *window) resize(width, height int) { C.nv_resize(w.ptr, C.int(width), C.int(height)) }

func (w *window) normalSize() image.Point {
	size := C.nv_normal_size(w.ptr)
	return image.Pt(int(size.width), int(size.height))
}

func (w *window) show(fullscreen bool) {
	var start C.int
	if fullscreen {
		start = 1
	}
	w.isFullscreen = C.nv_show(w.ptr, start) != 0
}

func showError(err error) { C.nv_error(wide(err.Error())) }
func (w *window) Title(s string) {
	if w.log != nil {
		w.log.Debug("window title", "text", s)
	}
	w.title = s
	if w.fastScale {
		s += "  [Fast scaling]"
	}
	C.nv_title(w.ptr, wide(s))
}

func (w *window) ReportError(err error) {
	if w.log != nil {
		w.log.Error("viewer", "error", err)
	}
	w.Title("NV — " + err.Error())
	// In fullscreen the title bar is hidden.
	C.nv_show_panel(w.ptr, C.NV_ERROR, wide(err.Error()), 0, 0)
}

func (w *window) showPageInput(n, total int) {
	if total == 0 {
		return
	}
	if total > math.MaxInt32 || C.nv_show_panel(w.ptr, C.NV_PAGE, wide(fmt.Sprintf("&Page number (1–%d)", total)), C.int(n), C.int(total)) == 0 {
		w.Title("NV — Cannot open page input")
	}
}

func (w *window) showHelp(rows string) {
	if C.nv_show_help(w.ptr, wide("NV "+buildinfo.Label()+" - Controls"), wide(rows)) == 0 {
		w.Title("NV — Cannot open controls")
	}
}

func (w *window) fullscreen() { w.isFullscreen = C.nv_fullscreen(w.ptr) != 0 }

func (w *window) AllowFitUpscale() bool { return w.isFullscreen }

func (w *window) open(a *viewer.Session, paths []string) {
	C.nv_cancel_input(w.ptr)
	C.nv_dismiss_panel(w.ptr)
	w.wheel = wheelState{}
	a.Open(paths)
}

func (w *window) setFastScale(enabled bool) {
	w.fastScale = enabled
	var fast C.int
	if enabled {
		fast = 1
	}
	C.nv_fast_scale(w.ptr, fast)
	if w.title != "" {
		w.Title(w.title)
	}
}

func (w *window) close() {
	w.large = [2]largePage{}
	C.nv_close(w.ptr)
}

func (w *window) Wake() { C.nv_wake(w.ptr) }

func (w *window) attach(inbox *launch.Inbox) {
	w.inbox = inbox
	inbox.Attach(w.Wake)
}

func (w *window) Clear(slot int) {
	w.large[slot] = largePage{}
	C.nv_clear_slot(w.ptr, C.int(slot))
}

func (w *window) Swap() {
	w.large[0], w.large[1] = w.large[1], w.large[0]
	C.nv_swap_pages(w.ptr)
}

func (w *window) Size() image.Point {
	size := C.nv_size(w.ptr)
	return image.Pt(int(size.width), int(size.height))
}

const recreateTarget = 0x8899000c // D2DERR_RECREATE_TARGET

func validBitmap(src *image.RGBA) bool {
	if src == nil {
		return false
	}
	size := src.Bounds().Size()
	return size.X > 0 && size.Y > 0 && size.Y <= 1<<30 &&
		src.Stride <= 1<<31-1 && size.X <= src.Stride/4 &&
		int64(size.Y-1)*int64(src.Stride)+int64(size.X*4) <= int64(len(src.Pix))
}

// Ordinary pages stay entirely on the surface. For large pages defer the
// transfer until Draw knows which part of the image will be visible.
func (w *window) Upload(slot int, page viewer.Page) error {
	src := page.Pixels
	if slot < 0 || slot > 1 || !validBitmap(src) {
		return fmt.Errorf("invalid bitmap or slot %d", slot)
	}
	size := src.Rect.Size()
	if w.partialUpload && size.X*size.Y*4 >= largePageBytes {
		w.Clear(slot)
		w.large[slot].pixels = src
		if prev := page.Overview; validBitmap(prev) && cap(prev.Pix) <= maxOverviewBytes {
			w.large[slot].overview = prev
		}
		return nil
	}
	w.large[slot] = largePage{}
	return w.transfer(slot, src, image.Rectangle{Max: size})
}

func (w *window) transfer(slot int, src *image.RGBA, r image.Rectangle) error {
	size := src.Rect.Size()
	hr := C.nv_upload_region(w.ptr, C.int(slot), (*C.uint8_t)(&src.Pix[0]), C.int(size.X), C.int(size.Y), C.int(src.Stride),
		C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Max.X), C.int(r.Max.Y))
	if hr == recreateTarget {
		return viewer.ErrSurfaceLost
	}
	if hr != 0 {
		return fmt.Errorf("CreateBitmap %dx%d: 0x%08x", r.Dx(), r.Dy(), uint32(hr))
	}
	return nil
}

func (w *window) Draw(p viewer.Placement, rotation int, canvas, left, right image.Point) error {
	if w.large[0].pixels != nil || w.large[1].pixels != nil {
		screen := w.Size()
		for slot, page := range [2]image.Point{left, right} {
			if err := w.prepareLarge(slot, p, screen, rotation, canvas, page); err != nil {
				return err
			}
		}
	}
	if w.infoSession != nil {
		w.updateInfo(p, rotation)
	}
	hr := C.nv_draw(w.ptr, C.float(p.X), C.float(p.Y), C.float(p.Scale), C.int(rotation),
		C.int(canvas.X), C.int(canvas.Y), C.int(left.X), C.int(left.Y), C.int(right.X), C.int(right.Y), C.int(p.Flip))
	if hr == recreateTarget {
		return viewer.ErrSurfaceLost
	}
	if hr != 0 {
		return fmt.Errorf("Direct2D draw: 0x%08x", uint32(hr))
	}
	return nil
}

//export nvRedrawDPI
func nvRedrawDPI(session C.uintptr_t) {
	cgo.Handle(session).Value().(*viewer.Session).Redraw()
}

// The UI thread stays inside DefWindowProc while dragging a title bar.
// Give it access to the current session only for the lifetime of the loop.
func (w *window) bindDPIRepaint(a *viewer.Session) func() {
	h := cgo.NewHandle(a)
	C.nv_set_dpi_repaint(w.ptr, C.nv_repaint(C.nvRedrawDPI), C.uintptr_t(h))
	return func() {
		C.nv_set_dpi_repaint(w.ptr, nil, 0)
		h.Delete()
	}
}

func (w *window) run(a *viewer.Session) {
	defer w.bindDPIRepaint(a)()
	for w.dispatch(a) {
	}
}

// The shell owns the path list until DragFinish. Copy each name into Go
// storage, reusing a single UTF-16 buffer without a MAX_PATH truncation.
func (w *window) droppedPaths() ([]string, error) {
	defer C.nv_drop_finish(w.ptr)
	count := uint32(C.nv_drop_query(w.ptr, math.MaxUint32, nil, 0))
	var buf []uint16
	paths := make([]string, 0, count)
	for i := range count {
		index := C.uint32_t(i)
		n := C.nv_drop_query(w.ptr, index, nil, 0)
		if n == 0 || n == math.MaxUint32 {
			return nil, fmt.Errorf("cannot read dropped path %d", i+1)
		}
		if len(buf) <= int(n) {
			buf = make([]uint16, n+1)
		}
		if C.nv_drop_query(w.ptr, index, (*C.uint16_t)(&buf[0]), n+1) != n {
			return nil, fmt.Errorf("incomplete dropped path %d", i+1)
		}
		paths = append(paths, windows.UTF16ToString(buf[:n]))
	}
	return paths, nil
}

// WHEEL_DELTA is 120 units per notch. Trackpads and precision wheels can
// send fractions or several notches in a single message.
func wheelFactor(delta float64) float64 {
	return math.Pow(1.25, delta/120)
}

func (w *window) dispatch(a *viewer.Session) bool {
	e := C.nv_next(w.ptr)
	switch e.kind {
	case C.NV_QUIT:
		return false
	case C.NV_READY:
		if w.inbox != nil {
			if paths, pending := w.inbox.Take(); pending {
				if len(paths) != 0 {
					w.open(a, paths)
				}
				C.nv_activate(w.ptr)
			}
		}
		a.Receive()
	case C.NV_DROP:
		if paths, err := w.droppedPaths(); err != nil {
			w.ReportError(err)
		} else {
			w.open(a, paths)
		}
	case C.NV_JUMP:
		a.JumpToPage(int(e.x))
	case C.NV_SAVE:
		w.saveSettings(a)
	case C.NV_REDRAW:
		a.Redraw()
	case C.NV_CLICK:
		return w.click(a, int(e.x), int(e.y))
	case C.NV_WHEEL, C.NV_HWHEEL:
		return w.scroll(a, e.kind == C.NV_HWHEEL, int(e.delta), int(e.flags), image.Pt(int(e.x), int(e.y)))
	case C.NV_DRAG:
		w.drag(a, int(e.x), int(e.y))
	case C.NV_KEY:
		return w.key(a, int(e.x), int(e.y))
	}
	return true
}
