//go:build windows && cgo && native_decode

package main

/*
#include "window.h"
*/
import "C"

import (
	"image"
	"math"

	"nv/internal/viewer"
)

var buttons = [...]string{
	C.NV_LEFT: "LeftClick", C.NV_RIGHT: "RightClick", C.NV_MIDDLE: "MiddleClick",
	C.NV_BACK: "Back", C.NV_FORWARD: "Forward",
	C.NV_DOUBLE_OFFSET + C.NV_LEFT:   "DoubleLeftClick",
	C.NV_DOUBLE_OFFSET + C.NV_RIGHT:  "DoubleRightClick",
	C.NV_DOUBLE_OFFSET + C.NV_MIDDLE: "DoubleMiddleClick",
}

func cbool(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

func (w *window) configureMouse() {
	settings := w.profile.active.MouseSettings
	var mask uint32
	for b := int(C.NV_LEFT); b <= int(C.NV_MIDDLE); b++ {
		for mods := range 8 {
			ch := gesture(buttons[b+C.NV_DOUBLE_OFFSET], mods)
			if w.bindings.inputs[ch].id != "" {
				mask |= 1 << (8*(b-1) + mods)
			}
		}
	}
	w.wheel = wheelState{}
	C.nv_mouse(w.ptr, cbool(settings.EnableMouse), cbool(settings.EnableDragPan), C.int(settings.DragThreshold), C.int(settings.DoubleClickTime), C.uint32_t(mask))
}

func (w *window) click(a *viewer.Session, button, flags int) bool {
	if !w.profile.active.MouseSettings.EnableMouse || button <= 0 || button >= len(buttons) {
		return true
	}
	return w.execute(a, w.bindings.inputs[gesture(buttons[button], flags)].id)
}

func (w *window) drag(a *viewer.Session, dx, dy int) {
	s := w.profile.active.MouseSettings
	if !s.EnableMouse || !s.EnableDragPan {
		return
	}
	scale := s.DragSensitivity
	if s.DragPanInverted {
		scale = -scale
	}
	a.Drag(float64(dx)*scale, float64(dy)*scale)
}

type wheelState struct {
	horizontal bool
	flags      int
	rest       float64
}

// Accumulate precision-wheel deltas only for discrete actions. A changed
// axis or modifier starts a new gesture. Zoom consumes even a partial notch.
func (w *window) scroll(a *viewer.Session, horizontal bool, delta, flags int, point image.Point) bool {
	s := w.profile.active.MouseSettings
	if !s.EnableMouse || delta == 0 {
		return true
	}
	if s.WheelInverted {
		delta = -delta
	}
	name := "WheelUp"
	if horizontal {
		name = "WheelRight"
		if delta < 0 {
			name = "WheelLeft"
		}
	} else if delta < 0 {
		name = "WheelDown"
	}
	c := w.bindings.inputs[gesture(name, flags)]
	if w.wheel.flags != flags || w.wheel.horizontal != horizontal {
		w.wheel = wheelState{horizontal: horizontal, flags: flags}
	}
	units := float64(delta) * s.WheelSensitivity
	switch c.id {
	case "":
		w.wheel.rest = 0
		return true
	case "zoom_in", "zoom_out":
		w.wheel.rest = 0
		amount := math.Abs(units)
		if c.id == "zoom_out" {
			amount = -amount
		}
		a.ZoomAt(wheelFactor(amount), point)
		return true
	}
	w.wheel.rest += units
	n := int(w.wheel.rest / 120)
	w.wheel.rest -= float64(n) * 120
	if n < 0 {
		n = -n
	}
	if !c.repeat {
		n = min(n, 1)
	}
	for range min(n, 16) {
		if !w.execute(a, c.id) {
			return false
		}
	}
	return true
}
