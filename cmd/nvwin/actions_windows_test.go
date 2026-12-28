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

	"nv/internal/actions"
	"nv/internal/buildinfo"
	"nv/internal/collection"
	"nv/internal/viewer"
)

func TestControls(t *testing.T) {
	b := compileBindings(actions.Overrides{})
	for _, d := range actions.Definitions() {
		if len(b.keys[d.Name]) == 0 || b.inputs[mustChord(t, b.keys[d.Name][0])].id != d.Name {
			t.Errorf("missing action %s", d.Name)
		}
	}
	help := (&window{bindings: b}).controlHelp()
	if !strings.Contains(help, "Shift + Space / N / → / PgDn\tForward one page") || strings.Count(help, "Back one page") != 1 {
		t.Fatal("unnecessary repeated aliases", help)
	}
	if err := actions.ValidateKeys(b.keys); err != nil {
		t.Fatal(err)
	}
	codes := map[string]int{}
	for key, name := range keyNames {
		if name != "" {
			codes[name] = key
		}
	}
	for _, name := range actions.KeyNames() {
		if codes[name] == 0 {
			t.Errorf("missing virtual key for %s", name)
		}
	}
	for _, g := range controlGroups {
		if !strings.Contains(help, g.title+"\r\n") {
			t.Errorf("missing section %s", g.title)
		}
		for _, c := range g.rows {
			for _, raw := range b.keys[c.id] {
				if !strings.Contains(help, strings.TrimPrefix(shortcut(raw), "Shift + ")) || !strings.Contains(help, "\t"+c.caption+"\r\n") {
					t.Errorf("missing help for %q", raw)
				}
				ch, err := actions.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				flags := 0
				if ch.Shift {
					flags |= shiftFlag
				}
				if ch.Ctrl {
					flags |= ctrlFlag
				}
				if ch.Alt {
					flags |= altFlag
				}
				if key := codes[ch.Name]; b.command(key, flags) != c.id || (b.command(key, flags|repeatFlag) != "") != c.repeat {
					t.Errorf("wrong binding or autorepeat: %s", raw)
				}
			}
		}
	}
	for _, tc := range []struct {
		key, flags int
		want       string
	}{
		{'B', shiftFlag, "toggle_reading_direction"}, {'B', 0, "toggle_book_mode"},
		{0x22, repeatFlag | shiftFlag, "next_single"}, {0x25, 0, "previous"}, {0x25, ctrlFlag, "pan_left"}, {0x0d, repeatFlag, ""},
		{0xbc, 0, ""}, {'Q', ctrlFlag, ""}, {'S', shiftFlag, "cycle_sort"}, {'F', 0, "zoom_fit"}, {0x70, 0, "help"},
	} {
		if got := b.command(tc.key, tc.flags); got != tc.want {
			t.Errorf("%v: %q", tc, got)
		}
	}
}

func mustChord(t *testing.T, name string) actions.Chord {
	t.Helper()
	ch, err := actions.Parse(name)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func TestCustomKeys(t *testing.T) {
	b := compileBindings(actions.Overrides{Keys: map[string][]string{
		"next": {"Ctrl+Alt+KeyY"}, "previous": {}, "rotate_left": {"F1"}, "zoom_reset": {"Key0"}, "fullscreen": {"NumpadEnter"},
	}})
	if b.command('Y', ctrlFlag|altFlag) != "next" || b.command('Y', ctrlFlag) != "" || b.command('N', 0) != "" || b.command(0x25, 0) != "" ||
		b.command(0x70, 0) != "rotate_left" || b.command('0', 0) != "zoom_reset" || b.command(numEnter, 0) != "fullscreen" || b.command(0xd, 0) != "" {
		t.Fatal("incorrect custom bindings")
	}
	help := (&window{bindings: b}).controlHelp()
	if !strings.Contains(help, "Ctrl + Alt + Y\tNext page") || strings.Contains(help, "\tPrevious page") || !strings.Contains(help, "F1\tRotate left") {
		t.Fatal(help)
	}
	if n := testing.AllocsPerRun(1000, func() { b.command('Y', ctrlFlag|altFlag) }); n != 0 {
		t.Fatalf("allocated %g per event", n)
	}
}

// Locate only dialogs belonging to the current UI thread. Tests may run
// while an independent copy of the viewer is on the desktop.
func findPanel(title string) uintptr {
	user := windows.NewLazySystemDLL("user32.dll")
	prefix := "NV"
	if title == "Controls" {
		prefix += " " + buildinfo.Label()
	}
	name, _ := windows.UTF16PtrFromString(prefix + " - " + title)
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

// Read the underlying native list text, including any off-screen rows.
func checkHelp(t *testing.T, want string) uintptr {
	t.Helper()
	dlg := findPanel("Controls")
	if dlg == 0 {
		t.Fatal("missing controls dialog")
	}
	user := windows.NewLazySystemDLL("user32.dll")
	send := user.NewProc("SendMessageW")
	var text strings.Builder
	for _, id := range []uintptr{101, 102} {
		list, _, _ := user.NewProc("GetDlgItem").Call(dlg, id)
		count, _, _ := send.Call(list, 0x18b, 0, 0) // LB_GETCOUNT
		if list == 0 || count > uintptr(strings.Count(want, "\n")) {
			t.Fatalf("unexpected list %#x, count %d", list, count)
		}
		for i := range count {
			n, _, _ := send.Call(list, 0x18a, i, 0) // LB_GETTEXTLEN
			if n == 0 || n > 1024 {
				t.Fatalf("unexpected length %d in row %d", n, i)
			}
			buf := make([]uint16, n+1)
			if got, _, _ := send.Call(list, 0x189, i, uintptr(unsafe.Pointer(&buf[0]))); got != n { // LB_GETTEXT
				t.Fatalf("row %d returned %d characters, want %d", i, got, n)
			}
			text.WriteString(windows.UTF16ToString(buf))
			text.WriteString("\r\n")
		}
	}
	if text.String() != want {
		t.Fatalf("native help content: %q", text.String())
	}
	return dlg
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
	w.key(s, 'G', 0)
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
		_, _, _ = send.Call(dlg, 0x111, 1, 0) // WM_COMMAND, IDOK
		if findPanel("Go to page") != dlg {
			t.Fatalf("accepted %q", value)
		}
	}
	set("70001")
	// Let IsDialogMessage dispatch Enter to the default button.
	if ok, _, err := user.NewProc("PostMessageW").Call(edit, 0x100, 0x0d, 1); ok == 0 {
		t.Fatalf("posting Enter: %v", err)
	}
	w.await(t, s, "[70001/70001]", 2)
	if findPanel("Go to page") != 0 {
		t.Fatal("accepted page left the dialog open")
	}
	w.showPageInput(s.PageNumbers())
	dlg, _, text = panelField(t, "Go to page")
	if text != "70001" {
		t.Fatalf("wrong preselected page %q", text)
	}
	_, _, _ = send.Call(dlg, 0x111, 2, 0) // IDCANCEL
	if findPanel("Go to page") != 0 {
		t.Fatal("cancel did not dismiss the dialog")
	}
	w.key(s, 0x70, 0)
	help := checkHelp(t, w.controlHelp())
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
	_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW").Call(dlg, 0x10, 0, 0) // WM_CLOSE
	if findPanel("Go to page") != 0 {
		t.Fatal("failed to close page input")
	}
	w.showHelp(w.controlHelp())
	checkHelp(t, w.controlHelp())
}

// Exercise the narrow layout independently of the test machine's screen
// dimensions. A long sheet has to use a single, scrollable list.
func TestHelpNavigation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	s := viewer.NewSession(w, nil, 0)
	defer s.Close()
	user := windows.NewLazySystemDLL("user32.dll")
	send := user.NewProc("SendMessageW")
	post := user.NewProc("PostMessageW")
	field := user.NewProc("GetDlgItem")
	content := strings.Repeat(w.controlHelp(), 12)
	w.showHelp(content)
	dlg := checkHelp(t, content)
	list, _, _ := field.Call(dlg, 101)
	closeButton, _, _ := field.Call(dlg, 1)
	count, _, _ := send.Call(list, 0x18b, 0, 0) // LB_GETCOUNT
	if count != uintptr(strings.Count(content, "\n")) {
		t.Fatalf("long help split across multiple lists: %d", count)
	}
	input := func(message, value uintptr) {
		t.Helper()
		// Send input to the button that normally has focus. The wake
		// message returns control after the dialog has handled the key.
		if ok, _, _ := post.Call(closeButton, message, value, 1); ok == 0 {
			t.Fatalf("posting input %#x", message)
		}
		w.Wake()
		if !w.dispatch(s) {
			t.Fatal("closed the viewer")
		}
	}
	key := func(vk uintptr) { input(0x100, vk) }
	top := func() int {
		pos, _, _ := send.Call(list, 0x18e, 0, 0) // LB_GETTOPINDEX
		return int(pos)
	}
	key(0x22) // Page Down
	page := top()
	if page <= 0 {
		t.Fatal("Page Down did not scroll help")
	}
	_, _, _ = send.Call(dlg, 0x1a, 0, 0) // WM_SETTINGCHANGE posts a layout update
	w.Wake()
	if !w.dispatch(s) || top() != page {
		t.Fatalf("recomputing help layout moved row %d to %d", page, top())
	}
	key(0x23) // End
	if top() != int(count)-page {
		t.Fatalf("last help page starts at %d, want %d", top(), int(count)-page)
	}
	key(0x24) // Home
	if top() != 0 {
		t.Fatal("Home did not return to the first row")
	}
	var wheelLines uint32
	if ok, _, _ := user.NewProc("SystemParametersInfoW").Call(0x68, 0, uintptr(unsafe.Pointer(&wheelLines)), 0); ok != 0 && wheelLines > 0 {
		input(0x20a, 0xff880000) // WM_MOUSEWHEEL, one notch down
		if top() == 0 {
			t.Fatal("wheel did not scroll help")
		}
	}
	for _, k := range []uintptr{0x1b, 0x70, 0x0d} { // Escape, F1, Enter
		key(k)
		if findPanel("Controls") != 0 {
			t.Fatalf("key %#x did not dismiss help", k)
		}
		w.showHelp(w.controlHelp())
		dlg = checkHelp(t, w.controlHelp())
		closeButton, _, _ = field.Call(dlg, 1)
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
