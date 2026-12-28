// Package actions defines the portable controls used by all frontends.
package actions

import "slices"

// Definition defines an action with its default keybindings, mouse bindings, and description
type Definition struct {
	Name         string
	Keys         []string
	MouseActions []string
	Description  string
}

// definitions contains all action definitions with default keybindings, mouse bindings, and descriptions
var definitions = []Definition{
	{"exit", []string{"Escape", "KeyQ"}, []string{}, "Quit application"},
	{"help", []string{"Shift+Slash"}, []string{"Alt+RightClick"}, "Show/hide help"},
	{"info", []string{"KeyI"}, []string{}, "Show/hide info display"},
	{"next", []string{"Space", "KeyN"}, []string{"LeftClick", "WheelDown"}, "Next image (or 2 images in book mode)"},
	{"previous", []string{"Backspace", "KeyP"}, []string{"RightClick", "WheelUp"}, "Previous image (or 2 images in book mode)"},
	{"next_single", []string{"Shift+Space", "Shift+KeyN"}, []string{"Shift+LeftClick", "Shift+WheelDown"}, "Single page forward (fine adjustment)"},
	{"previous_single", []string{"Shift+Backspace", "Shift+KeyP"}, []string{"Shift+RightClick", "Shift+WheelUp"}, "Single page backward (fine adjustment)"},
	{"toggle_book_mode", []string{"KeyB"}, []string{"MiddleClick"}, "Toggle book mode (dual image view)"},
	{"toggle_reading_direction", []string{"Shift+KeyB"}, []string{"Ctrl+MiddleClick"}, "Toggle reading direction (LTR ↔ RTL)"},
	{"fullscreen", []string{"Enter"}, []string{"DoubleLeftClick"}, "Toggle fullscreen"},
	{"reset_window_size", []string{"Ctrl+KeyD"}, []string{}, "Reset to default window size"},
	{"page_input", []string{"KeyG"}, []string{"Ctrl+LeftClick"}, "Go to page (enter page number)"},
	{"jump_first", []string{"Home", "Shift+Comma"}, []string{}, "Jump to first page"},
	{"jump_last", []string{"End", "Shift+Period"}, []string{}, "Jump to last page"},
	{"rotate_left", []string{"KeyL"}, []string{}, "Rotate left 90 degrees"},
	{"rotate_right", []string{"KeyR"}, []string{}, "Rotate right 90 degrees"},
	{"flip_horizontal", []string{"KeyH"}, []string{}, "Flip horizontally"},
	{"flip_vertical", []string{"KeyV"}, []string{}, "Flip vertically"},
	{"mark_prejoined_spread", []string{"KeyJ"}, []string{}, "Mark current image(s) as pre-joined spread"},
	{"cycle_sort", []string{"Shift+KeyS"}, []string{"Alt+MiddleClick"}, "Cycle sort method (Natural/Simple/Entry)"},
	{"expand_directory", []string{"KeyS"}, []string{}, "Scan directory images (single file mode)"},
	{"toggle_settings", []string{"KeyO"}, []string{}, "Open/close settings"},

	// Zoom and pan actions
	{"zoom_in", []string{"Equal", "Shift+Equal"}, []string{"Ctrl+WheelUp"}, "Zoom in"},
	{"zoom_out", []string{"Minus"}, []string{"Ctrl+WheelDown"}, "Zoom out"},
	{"zoom_reset", []string{"Key0"}, []string{"Shift+MiddleClick"}, "Reset to 100% zoom"},
	{"zoom_fit", []string{"KeyF"}, []string{"Alt+LeftClick"}, "Cycle zoom modes (Window/Width/Height/Manual)"},

	// Pan actions (for manual zoom mode)
	{"pan_up", []string{"ArrowUp"}, []string{}, "Pan up"},
	{"pan_down", []string{"ArrowDown"}, []string{}, "Pan down"},
	{"pan_left", []string{"ArrowLeft"}, []string{}, "Pan left"},
	{"pan_right", []string{"ArrowRight"}, []string{}, "Pan right"},
}

// Definitions returns an independent copy so frontends may extend the catalog.
func Definitions() []Definition {
	result := slices.Clone(definitions)
	for i := range result {
		result[i].Keys = slices.Clone(result[i].Keys)
		result[i].MouseActions = slices.Clone(result[i].MouseActions)
	}
	return result
}

func DefaultKeys() map[string][]string {
	keys := make(map[string][]string, len(definitions))
	for _, d := range definitions {
		keys[d.Name] = slices.Clone(d.Keys)
	}
	return keys
}

func DefaultMouse() map[string][]string {
	mouse := make(map[string][]string, len(definitions))
	for _, d := range definitions {
		mouse[d.Name] = slices.Clone(d.MouseActions)
	}
	return mouse
}
