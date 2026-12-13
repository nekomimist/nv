package viewer

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"nv/internal/collection"
	"nv/testdata/testio"
)

func TestOpenerLatestRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resume := make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		var opened []string
		var wakeups int
		o := startOpener(func(ctx context.Context, args []string, _ collection.Order) (collection.Selection, error) {
			name := args[0]
			opened = append(opened, name)
			if name == "busy" {
				<-resume // Simulate an uninterruptible file read.
			}
			return collection.Selection{Paths: []collection.ImagePath{{Path: name}}}, nil
		}, func() { wakeups++ })
		defer func() { o.stop(); <-o.done }()
		defer release()
		o.request([]string{"ready"}, collection.Natural, false)
		synctest.Wait()
		o.request([]string{"busy"}, collection.Natural, false)
		synctest.Wait()
		if _, ok := o.take(); ok {
			t.Fatal("published an already superseded listing")
		}
		o.request([]string{"discard"}, collection.Natural, false)
		args := []string{"last"}
		o.request(args, collection.Natural, false)
		args[0] = "changed"
		release()
		synctest.Wait()
		r, ok := o.take()
		if !ok || r.err != nil || r.Paths[0].Path != "last" || wakeups != 2 ||
			!slices.Equal(opened, []string{"ready", "busy", "last"}) {
			t.Fatalf("result %+v, opened %v, wakeups %d", r, opened, wakeups)
		}
	})
}

func TestCloseDuringOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		w.ready = make(chan struct{}, 1)
		a := NewSession(w, nil, 0)
		started, stopped := false, false
		a.opener = startOpener(func(ctx context.Context, _ []string, _ collection.Order) (collection.Selection, error) {
			started = true
			<-ctx.Done()
			stopped = true
			return collection.Selection{}, ctx.Err()
		}, w.Wake)
		a.Open([]string{"pending"})
		synctest.Wait()
		a.Close()
		if !started || !stopped || len(w.ready) != 0 {
			t.Fatal("shutdown did not cancel the active walk cleanly")
		}
	})
}

func TestSessionOpen(t *testing.T) {
	dir := t.TempDir()
	empty := t.TempDir()
	write := func(name string, width int) string {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer testio.Close(t, f)
		if err := png.Encode(f, image.NewGray(image.Rect(0, 0, width, 16))); err != nil {
			t.Fatal(err)
		}
		return f.Name()
	}
	first, second := write("2.png", 13), write("10.png", 15)
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		w.size, w.ready = image.Pt(800, 600), make(chan struct{}, 8)
		a := NewSession(w, nil, 0)
		defer a.Close()
		a.Open(nil)
		if n, total := a.PageNumbers(); n != 0 || total != 0 {
			t.Fatalf("empty session offers %d/%d", n, total)
		}
		a.JumpToPage(1)
		a.Move(1)
		a.Last()
		a.Reload()
		a.ToggleBook()
		a.Redraw()
		if len(w.ready) != 0 || len(a.paths) != 0 {
			t.Fatal("performed a load with no input")
		}
		a.Open([]string{second})
		receiveView(t, a, w) // List ready.
		receiveView(t, a, w) // Pixels ready.
		if !a.showingCurrent() || a.index != 1 || len(a.paths) != 2 || a.left.X != 15 || !a.book {
			t.Fatalf("incorrect initial page, title %q", w.title)
		}
		a.ToggleDirection()
		a.MarkSpread()
		a.Rotate()
		a.Flip(FlipHorizontal)
		previous := w.slots[0]
		a.Open([]string{empty})
		if n, total := a.PageNumbers(); n != 0 || total != 0 {
			t.Fatalf("pending replacement offers %d/%d", n, total)
		}
		a.JumpToPage(1)
		receiveView(t, a, w)
		if n, total := a.PageNumbers(); n != 2 || total != 2 {
			t.Fatalf("failed open left page selection at %d/%d", n, total)
		}
		if !strings.Contains(w.title, "no supported images") || !a.showingCurrent() || w.slots[0] != previous || a.flip != FlipHorizontal {
			t.Fatalf("failed open disrupted previous page, title %q", w.title)
		}
		a.Open([]string{first, second})
		receiveView(t, a, w)
		if w.slots[0] != previous || a.displayed != -1 || a.pending != openView {
			t.Fatal("old page counted toward the new view or disappeared too early")
		}
		receiveView(t, a, w)
		if a.index != 0 || a.rotation != 0 || a.flip != 0 || w.drawn.Flip != 0 || a.learned != nil ||
			!a.rtl || !a.book || a.left.X != 15 || a.right.X != 13 {
			t.Fatalf("unexpected state after replacement, title %q, pages %v %v", w.title, a.left, a.right)
		}
	})
}

func TestSortRetainsDuplicateArchiveMember(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for i, name := range []string{"10.png", "2.png", "10.png", "1.png"} {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 10+i, 16))); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "duplicates.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		w.size, w.ready = image.Pt(800, 600), make(chan struct{}, 16)
		opts := DefaultOptions()
		opts.Preload = false
		a := NewSessionWithOptions(w, nil, 0, opts)
		defer a.Close()
		a.Open([]string{path})
		receiveView(t, a, w)
		receiveView(t, a, w)
		a.Last()
		receiveView(t, a, w)
		a.Rotate()
		a.Flip(FlipVertical)
		a.ActualSize()
		for _, tc := range []struct {
			order        collection.Order
			index, first int
		}{
			{collection.Simple, 2, 4}, {collection.Entry, 2, 1}, {collection.Natural, 3, 4},
		} {
			a.SetOrder(tc.order)
			receiveView(t, a, w)
			receiveView(t, a, w)
			if a.index != tc.index || a.paths[0].EntryNumber != tc.first || a.paths[a.index].EntryNumber != 3 || a.left.X != 12 ||
				a.rotation != 90 || a.flip != FlipVertical || a.zoom != 1 {
				t.Fatalf("%v: index %d paths %v size %v, title %s", tc, a.index, a.paths, a.left, w.title)
			}
		}
	})
}
