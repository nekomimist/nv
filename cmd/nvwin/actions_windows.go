//go:build windows && cgo && native_decode

package main

import (
	"slices"
	"strings"

	"nv/internal/viewer"
)

// Keep aliases, autorepeat and the help text together. The first virtual
// key identifies the operation. An explicit shifted binding takes priority.
const shifted = 1 << 8

var controls = []struct {
	keys   []int
	repeat bool
	help   string
}{
	{[]int{'N', 0x27, 0x22, ' '}, true, "N, Right, Page Down, Space    Next"},
	{[]int{'P', 0x25, 0x21, 0x08}, true, "P, Left, Page Up, Backspace    Previous"},
	{[]int{0x24, shifted | 0xbc}, false, "Home, <    First page"},
	{[]int{0x23, shifted | 0xbe}, false, "End, >    Last page"},
	{[]int{'G'}, false, "G    Go to page"},
	{[]int{'B'}, false, "B    Book mode"},
	{[]int{'T', shifted | 'B'}, false, "T, Shift+B    Reading direction"},
	{[]int{'J'}, false, "J    Remember the visible pages as joined spreads"},
	{[]int{0xbb, 0x6b}, true, "+    Zoom in"},
	{[]int{0xbd, 0x6d}, true, "−    Zoom out"},
	{[]int{'0', 0x60}, false, "0    Fit to window"},
	{[]int{'1', 0x61}, false, "1    Actual size"},
	{[]int{'L'}, false, "L    Rotate left"},
	{[]int{'R'}, false, "R    Rotate right"},
	{[]int{'H'}, false, "H    Flip horizontally"},
	{[]int{'V'}, false, "V    Flip vertically"},
	{[]int{'A'}, false, "A    Toggle fast downscaling"},
	{[]int{0x74}, false, "F5    Clear the page cache and reload"},
	{[]int{0x7a, 0x0d}, false, "F11, Enter    Fullscreen"},
	{[]int{0x70, shifted | 0xbf}, false, "F1, ?    Controls"},
	{[]int{'Q', 0x1b}, false, "Q, Escape    Quit"},
}

func controlHelp() string {
	var b strings.Builder
	for _, c := range controls {
		b.WriteString(c.help)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\nHold Shift with Next or Previous to move just one page.\r\n" +
		"Wheel to zoom at the pointer. Drag with the left button to pan.\r\n" +
		"Drop images, folders or archives onto the main window to open them.")
	return b.String()
}

func command(key int, shift, repeat bool) int {
	if shift {
		for _, c := range controls {
			if slices.Contains(c.keys, shifted|key) {
				if repeat && !c.repeat {
					return 0
				}
				return c.keys[0]
			}
		}
	}
	for _, c := range controls {
		if (!repeat || c.repeat) && slices.Contains(c.keys, key) {
			return c.keys[0]
		}
	}
	return 0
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
		w.showHelp()
	}
	return true
}
