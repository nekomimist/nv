//go:build windows && cgo && native_decode

package main

import (
	"strconv"
	"strings"

	"nv/internal/actions"
	"nv/internal/collection"
	"nv/internal/viewer"
)

const (
	shiftFlag = 1 << iota
	ctrlFlag
	altFlag
	repeatFlag
)

// The extended Return key has its own name in the portable key catalog.
const numEnter = 0x10d

var keyNames = func() [numEnter + 1]string {
	names := [numEnter + 1]string{
		0x08: "Backspace", 0x09: "Tab", 0x0d: "Enter", 0x1b: "Escape", 0x20: "Space",
		0x21: "PageUp", 0x22: "PageDown", 0x23: "End", 0x24: "Home", 0x25: "ArrowLeft", 0x26: "ArrowUp",
		0x27: "ArrowRight", 0x28: "ArrowDown", 0x6b: "NumpadAdd", 0x6d: "NumpadSubtract",
		0xba: "Semicolon", 0xbb: "Equal", 0xbc: "Comma", 0xbd: "Minus", 0xbe: "Period", 0xbf: "Slash",
		0xde: "Quote", numEnter: "NumpadEnter",
	}
	for k := 'A'; k <= 'Z'; k++ {
		names[k] = "Key" + string(k)
	}
	for k := range 10 {
		names['0'+k] = "Key" + strconv.Itoa(k)
		names[0x60+k] = "Numpad" + strconv.Itoa(k)
	}
	for k := range 12 {
		names[0x70+k] = "F" + strconv.Itoa(k+1)
	}
	return names
}()

type control struct {
	id, caption string
	repeat      bool
}

type controlGroup struct {
	title string
	rows  []control
}

var controlGroups = []controlGroup{
	{"Navigation", []control{
		{"next", "Next page", true}, {"previous", "Previous page", true},
		{"jump_first", "First page", false}, {"jump_last", "Last page", false},
		{"page_input", "Go to page", false}, {"cycle_sort", "Change sort order", false},
		{"expand_directory", "Rescan image folder", false},
	}},
	{"Book mode", []control{
		{"toggle_book_mode", "Toggle book mode", false}, {"toggle_reading_direction", "Reverse reading direction", false},
		{"next_single", "Forward one page", true}, {"previous_single", "Back one page", true},
		{"mark_prejoined_spread", "Mark pages as spreads", false},
	}},
	{"Orientation", []control{
		{"rotate_left", "Rotate left", false}, {"rotate_right", "Rotate right", false},
		{"flip_horizontal", "Flip horizontally", false}, {"flip_vertical", "Flip vertically", false},
	}},
	{"Zoom", []control{
		{"zoom_in", "Zoom in", true}, {"zoom_out", "Zoom out", true}, {"fit_window", "Fit to window", false},
		{"zoom_reset", "Actual size", false}, {"zoom_fit", "Cycle fit modes and 100%", false},
		{"fast_scale", "Toggle fast downscaling", false},
	}},
	{"Pan", []control{
		{"pan_up", "Pan up", true}, {"pan_down", "Pan down", true},
		{"pan_left", "Pan left", true}, {"pan_right", "Pan right", true},
	}},
	{"Window", []control{
		{"fullscreen", "Toggle fullscreen", false}, {"reset_window_size", "Reset window size", false},
		{"info", "Toggle image information", false}, {"toggle_settings", "Settings", false},
		{"reload", "Clear cache and reload", false}, {"help", "Show controls", false}, {"exit", "Quit", false},
	}},
}

type bindings struct {
	keys, mouse map[string][]string
	inputs      map[actions.Chord]control
}

// Keep native convenience keys on fresh profiles. Existing JSON assignments
// (including deliberately empty lists) take precedence over these aliases.
func compileBindings(user actions.Overrides) bindings {
	keys := actions.DefaultKeys()
	add := func(id string, aliases ...string) { keys[id] = append(keys[id], aliases...) }
	add("next", "ArrowRight", "PageDown")
	add("previous", "ArrowLeft", "PageUp")
	add("next_single", "Shift+ArrowRight", "Shift+PageDown")
	add("previous_single", "Shift+ArrowLeft", "Shift+PageUp")
	keys["pan_left"] = []string{"Ctrl+ArrowLeft"}
	keys["pan_right"] = []string{"Ctrl+ArrowRight"}
	add("toggle_reading_direction", "KeyT")
	add("fullscreen", "F11")
	add("help", "F1")
	add("zoom_in", "NumpadAdd")
	add("zoom_out", "NumpadSubtract")
	keys["zoom_reset"] = []string{"Key1", "Numpad1"}
	keys["fit_window"] = []string{"Key0", "Numpad0"}
	keys["fast_scale"] = []string{"KeyA"}
	keys["reload"] = []string{"F5"}
	mouse := actions.DefaultMouse()
	// New Windows profiles keep the preview's wheel zoom. Authored
	// mousebindings can restore wheel paging independently of keyboard input.
	mouse["next"] = []string{"LeftClick", "Forward"}
	mouse["previous"] = []string{"RightClick", "Back"}
	mouse["zoom_in"] = append(mouse["zoom_in"], "WheelUp")
	mouse["zoom_out"] = append(mouse["zoom_out"], "WheelDown")
	b := bindings{keys: actions.Resolve(keys, user.Keys), mouse: actions.Resolve(mouse, user.Mouse), inputs: make(map[actions.Chord]control)}
	for _, g := range controlGroups {
		for _, c := range g.rows {
			for _, list := range []map[string][]string{b.keys, b.mouse} {
				for _, key := range list[c.id] {
					if ch, err := actions.Parse(key); err == nil {
						b.inputs[ch] = c
					}
				}
			}
		}
	}
	return b
}

func gesture(name string, flags int) actions.Chord {
	return actions.Chord{Name: name, Shift: flags&shiftFlag != 0, Ctrl: flags&ctrlFlag != 0, Alt: flags&altFlag != 0}
}

func (b *bindings) command(key, flags int) string {
	if key < 0 || key >= len(keyNames) || keyNames[key] == "" {
		return ""
	}
	c := b.inputs[gesture(keyNames[key], flags)]
	if flags&repeatFlag != 0 && !c.repeat {
		return ""
	}
	return c.id
}

func shortcut(s string) string {
	ch, _ := actions.Parse(s)
	name := ch.Name
	switch name {
	case "Comma", "Period", "Slash", "Equal":
		if ch.Shift {
			name = map[string]string{"Comma": "<", "Period": ">", "Slash": "?", "Equal": "+"}[name]
			ch.Shift = false
		} else {
			name = map[string]string{"Comma": "Comma", "Period": ".", "Slash": "/", "Equal": "="}[name]
		}
	case "LeftClick":
		name = "Left click"
	case "RightClick":
		name = "Right click"
	case "MiddleClick":
		name = "Middle click"
	case "DoubleLeftClick":
		name = "Double left click"
	case "DoubleRightClick":
		name = "Double right click"
	case "DoubleMiddleClick":
		name = "Double middle click"
	case "WheelUp":
		name = "Wheel ↑"
	case "WheelDown":
		name = "Wheel ↓"
	case "WheelLeft":
		name = "Wheel ←"
	case "WheelRight":
		name = "Wheel →"
	case "NumpadAdd":
		name = "Num +"
	case "NumpadSubtract":
		name = "Num −"
	case "Minus":
		name = "−"
	case "Semicolon":
		name = ";"
	case "Quote":
		name = "'"
	case "PageUp":
		name = "PgUp"
	case "PageDown":
		name = "PgDn"
	case "ArrowLeft":
		name = "←"
	case "ArrowRight":
		name = "→"
	case "ArrowUp":
		name = "↑"
	case "ArrowDown":
		name = "↓"
	case "Escape":
		name = "Esc"
	default:
		name = strings.TrimPrefix(name, "Key")
		if strings.HasPrefix(name, "Numpad") {
			name = "Num " + name[6:]
		}
	}
	if ch.Shift {
		name = "Shift + " + name
	}
	if ch.Alt {
		name = "Alt + " + name
	}
	if ch.Ctrl {
		name = "Ctrl + " + name
	}
	return name
}

// Each heading occupies a line. A tab separates the shortcut and action.
// Split long alias lists so custom assignments remain legible on small screens.
func writeShortcuts(out *strings.Builder, names []string, caption string) {
	var line, prefix string
	for _, name := range names {
		key := shortcut(name)
		chord := ""
		if i := strings.LastIndex(key, " + "); i >= 0 {
			chord = key[:i+3]
		}
		// Use a single modifier cap for alternatives such as
		// Shift + Space / N / → / PgDn.
		if prefix != "" && prefix == chord && len(line)+len(key)-len(chord) <= 31 {
			line += " / " + key[len(chord):]
			continue
		}
		if line != "" && len(line)+len(key) > 25 {
			out.WriteString(line + "\t" + caption + "\r\n")
			line = ""
		}
		prefix = chord
		if line != "" {
			line += ", "
			prefix = ""
		}
		line += key
	}
	if line != "" {
		out.WriteString(line + "\t" + caption + "\r\n")
	}
}

func (w *window) controlHelp() string {
	b := &w.bindings
	var out strings.Builder
	for _, g := range controlGroups {
		heading := false
		for _, c := range g.rows {
			if len(b.keys[c.id]) == 0 {
				continue
			}
			if !heading {
				out.WriteString(g.title + "\r\n")
				heading = true
			}
			writeShortcuts(&out, b.keys[c.id], c.caption)
		}
	}
	out.WriteString("Mouse and files\r\n")
	if w.profile.active.MouseSettings.EnableMouse {
		if w.profile.active.MouseSettings.EnableDragPan {
			out.WriteString("Left drag\tPan the image\r\n")
		}
		for _, g := range controlGroups {
			for _, c := range g.rows {
				caption := c.caption
				if c.id == "zoom_in" || c.id == "zoom_out" {
					for _, binding := range b.mouse[c.id] {
						if strings.Contains(binding, "Wheel") {
							caption += " at pointer"
							break
						}
					}
				}
				writeShortcuts(&out, b.mouse[c.id], caption)
			}
		}
	}
	out.WriteString("Drop files or folders\tOpen images or archives\r\n")
	return out.String()
}

func (w *window) key(a *viewer.Session, key, flags int) bool {
	return w.execute(a, w.bindings.command(key, flags))
}

func (w *window) execute(a *viewer.Session, id string) bool {
	cfg := &w.profile.active
	switch id {
	case "exit":
		return false
	case "next":
		a.Move(1)
	case "previous":
		a.Move(-1)
	case "next_single":
		a.MoveOne(1)
	case "previous_single":
		a.MoveOne(-1)
	case "jump_first":
		a.First()
	case "jump_last":
		a.Last()
	case "page_input":
		w.showPageInput(a.PageNumbers())
	case "zoom_in":
		a.ZoomBy(1.25)
	case "zoom_out":
		a.ZoomBy(.8)
	case "fit_window":
		a.Fit()
	case "zoom_reset":
		a.ActualSize()
	case "zoom_fit":
		a.CycleZoom()
	case "pan_left":
		a.Pan(-1, 0)
	case "pan_right":
		a.Pan(1, 0)
	case "pan_up":
		a.Pan(0, -1)
	case "pan_down":
		a.Pan(0, 1)
	case "info":
		w.toggleInfo(a)
	case "reload":
		a.Reload()
	case "fast_scale":
		w.setFastScale(!w.fastScale)
		a.Redraw()
	case "rotate_left":
		a.RotateLeft()
	case "rotate_right":
		a.Rotate()
	case "flip_horizontal":
		a.Flip(viewer.FlipHorizontal)
	case "flip_vertical":
		a.Flip(viewer.FlipVertical)
	case "toggle_book_mode":
		cfg.BookMode = !cfg.BookMode
		a.ToggleBook()
		if w.infoSession != nil && !cfg.BookMode && w.info.Book {
			a.Redraw()
		}
	case "mark_prejoined_spread":
		a.MarkSpread()
	case "toggle_reading_direction":
		cfg.RightToLeft = !cfg.RightToLeft
		a.ToggleDirection()
		if w.infoSession != nil && w.info.Book && w.info.RTL != cfg.RightToLeft {
			a.Redraw()
		}
	case "cycle_sort":
		cfg.SortMethod = (cfg.SortMethod + 1) % 3
		a.SetOrder(collection.Order(cfg.SortMethod))
	case "expand_directory":
		a.RefreshDirectory()
	case "fullscreen":
		w.fullscreen()
	case "reset_window_size":
		w.resetWindow()
	case "help":
		w.showHelp(w.controlHelp())
	case "toggle_settings":
		w.showSettings()
	}
	return true
}
