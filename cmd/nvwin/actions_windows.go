//go:build windows && cgo && native_decode

package main

import (
	"slices"
	"strings"

	"nv/internal/viewer"
)

// The first virtual key identifies the operation. An explicit shifted
// binding takes priority. Gestures handled by the pointer or page keys
// have no separate virtual key.
const shifted = 1 << 8

type control struct {
	keys   []int
	repeat bool
	input  string
	action string
}

var controlGroups = []struct {
	title string
	rows  []control
}{
	{"Navigation", []control{
		{[]int{'N', 0x27, 0x22, ' '}, true, "N, →, PgDn, Space", "Next page"},
		{[]int{'P', 0x25, 0x21, 0x08}, true, "P, ←, PgUp, Backspace", "Previous page"},
		{[]int{0x24, shifted | 0xbc}, false, "Home, <", "First page"},
		{[]int{0x23, shifted | 0xbe}, false, "End, >", "Last page"},
		{[]int{'G'}, false, "G", "Go to page"},
	}},
	{"Book mode", []control{
		{[]int{'B'}, false, "B", "Toggle book mode"},
		{[]int{'T', shifted | 'B'}, false, "T, Shift + B", "Reverse reading direction"},
		{nil, false, "Shift + Next or Previous", "Move by one page"},
		{[]int{'J'}, false, "J", "Mark pages as spreads"},
	}},
	{"Mouse", []control{
		{nil, false, "Wheel", "Zoom at the pointer"},
		{nil, false, "Left drag", "Pan the image"},
		{nil, false, "Drop files or folders", "Open images or archives"},
	}},
	{"Zoom", []control{
		{[]int{0xbb, 0x6b}, true, "+", "Zoom in"},
		{[]int{0xbd, 0x6d}, true, "−", "Zoom out"},
		{[]int{'0', 0x60}, false, "0", "Fit to window"},
		{[]int{'1', 0x61}, false, "1", "Actual size"},
		{[]int{'A'}, false, "A", "Toggle fast downscaling"},
	}},
	{"Orientation", []control{
		{[]int{'L'}, false, "L", "Rotate left"},
		{[]int{'R'}, false, "R", "Rotate right"},
		{[]int{'H'}, false, "H", "Flip horizontally"},
		{[]int{'V'}, false, "V", "Flip vertically"},
	}},
	{"Window", []control{
		{[]int{0x7a, 0x0d}, false, "F11, Enter", "Toggle fullscreen"},
		{[]int{0x74}, false, "F5", "Clear cache and reload"},
		{[]int{0x70, shifted | 0xbf}, false, "F1, ?", "Show controls"},
		{[]int{'Q', 0x1b}, false, "Q, Esc", "Quit"},
	}},
}

// Each heading occupies a line. A tab separates the input from its
// action, and commas separate alternatives within the input column.
func controlHelp() string {
	var b strings.Builder
	for _, g := range controlGroups {
		b.WriteString(g.title)
		b.WriteString("\r\n")
		for _, c := range g.rows {
			b.WriteString(c.input)
			b.WriteByte('\t')
			b.WriteString(c.action)
			b.WriteString("\r\n")
		}
	}
	return b.String()
}

func binding(key int) *control {
	for _, g := range controlGroups {
		for i := range g.rows {
			if slices.Contains(g.rows[i].keys, key) {
				return &g.rows[i]
			}
		}
	}
	return nil
}

func command(key int, shift, repeat bool) int {
	var c *control
	if shift {
		c = binding(key | shifted)
	}
	if c == nil {
		c = binding(key)
	}
	if c == nil || repeat && !c.repeat {
		return 0
	}
	return c.keys[0]
}

func (w *window) key(a *viewer.Session, key int, shift, repeat bool) bool {
	switch command(key, shift, repeat) {
	case 'Q':
		return false
	case 'N':
		movePage(a, 1, shift)
	case 'P':
		movePage(a, -1, shift)
	case 0x24:
		a.First()
	case 0x23:
		a.Last()
	case 'G':
		w.showPageInput(a.PageNumbers())
	case 0xbb:
		a.ZoomBy(1.25)
	case 0xbd:
		a.ZoomBy(0.8)
	case '0':
		a.Fit()
	case '1':
		a.ActualSize()
	case 0x74:
		a.Reload()
	case 'A':
		w.setFastScale(!w.fastScale)
		a.Redraw()
	case 'L':
		a.RotateLeft()
	case 'R':
		a.Rotate()
	case 'H':
		a.Flip(viewer.FlipHorizontal)
	case 'V':
		a.Flip(viewer.FlipVertical)
	case 'B':
		a.ToggleBook()
	case 'J':
		a.MarkSpread()
	case 'T':
		a.ToggleDirection()
	case 0x7a:
		w.fullscreen()
	case 0x70:
		w.showHelp(controlHelp())
	}
	return true
}
