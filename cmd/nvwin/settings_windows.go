//go:build windows && cgo && native_decode

package main

/*
#include "window.h"
*/
import "C"

import (
	"strings"

	"golang.org/x/sys/windows"

	"nv/internal/config"
	"nv/internal/viewer"
)

func (w *window) showSettings() {
	draft := w.currentSettings()
	switch C.nv_settings_begin(w.ptr) {
	case 0:
		return
	case 1:
		w.formValues = w.formValues[:0]
		if w.fillSettings(config.Sections(&draft)) && C.nv_settings_show(w.ptr) != 0 {
			return
		}
		C.nv_settings_close(w.ptr)
	}
	w.Title("NV — Cannot open settings")
}

func (w *window) fillSettings(sections []config.Section) bool {
	for _, section := range sections {
		if C.nv_settings_section(w.ptr, wide(section.Title), wide(section.Hint)) == 0 {
			return false
		}
		for _, f := range section.Fields {
			kind, text := C.NV_NUMBER, f.Value.Text
			switch {
			case f.Checkbox:
				kind = C.NV_CHECK
			case len(f.Choices) != 0:
				kind, text = C.NV_CHOICE, strings.Join(f.Choices, "\t")
			}
			if C.nv_settings_field(w.ptr, C.int(kind), wide(f.Label), wide(text), C.int(f.Value.Index)) == 0 {
				return false
			}
			w.formValues = append(w.formValues, f.Value)
		}
	}
	return true
}

// The form is modeless. Start from the live settings so a resize or a
// keyboard command made while editing survives a save of unrelated fields.
func (w *window) saveSettings(a *viewer.Session) {
	before := w.currentSettings()
	draft := before
	var buf [65]uint16
	id := 0
	for _, s := range config.Sections(&draft) {
		for _, f := range s.Fields {
			buf[0] = 0
			index := C.nv_settings_read(w.ptr, C.int(id), (*C.uint16_t)(&buf[0]), C.int(len(buf)))
			if index < 0 || id >= len(w.formValues) {
				C.nv_settings_error(w.ptr, C.int(id), wide("Check the value for "+f.Label+"."))
				return
			}
			v := config.FieldValue{Index: int(index), Text: windows.UTF16ToString(buf[:])}
			if v != w.formValues[id] {
				if err := f.Apply(v); err != nil {
					C.nv_settings_error(w.ptr, C.int(id), wide(err.Error()))
					return
				}
			}
			id++
		}
	}
	if err := w.profile.save(draft); err != nil {
		if w.log != nil {
			w.log.Error("settings", "error", err)
		}
		msg := strings.TrimPrefix(err.Error(), "save "+w.profile.path+": ")
		C.nv_settings_error(w.ptr, -1, wide("Save failed. "+msg))
		return
	}
	C.nv_settings_close(w.ptr)
	w.applySettings(a, before, draft)
}

func (w *window) applySettings(a *viewer.Session, before, next config.Config) {
	if before.WindowWidth != next.WindowWidth || before.WindowHeight != next.WindowHeight {
		if w.isFullscreen {
			w.fullscreen()
		}
		w.resize(next.WindowWidth, next.WindowHeight)
	}
	if w.isFullscreen != next.Fullscreen {
		w.fullscreen()
	}
	if before.MouseSettings != next.MouseSettings {
		w.configureMouse()
	}
	if before.FastScale != next.FastScale {
		w.setFastScale(next.FastScale)
	}
	var o viewer.Options
	applyPreferences(&o, next)
	if before.CacheMiB != next.CacheMiB || before.CacheSize != next.CacheSize || before.PreloadEnabled != next.PreloadEnabled || before.PreloadCount != next.PreloadCount {
		a.SetCacheOptions(o)
	}
	if before.BookMode != next.BookMode {
		a.ToggleBook()
	}
	if before.RightToLeft != next.RightToLeft {
		a.ToggleDirection()
	}
	a.SetViewSettings(o.View)
	if before.SortMethod != next.SortMethod {
		a.SetOrder(o.Order)
	}
	if before.FastScale != next.FastScale || w.infoSession != nil && (before.FontSize != next.FontSize || before.BookMode != next.BookMode || before.RightToLeft != next.RightToLeft) {
		a.Redraw()
	}
}
