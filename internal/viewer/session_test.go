package viewer

import (
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func TestZoomAtKeepsCanvasPoint(t *testing.T) {
	for _, right := range []image.Point{{}, {X: 1000, Y: 1000}} {
		for _, angle := range []int{0, 90, 180, 270} {
			w := &testSurface{size: image.Pt(800, 600)}
			a := &Session{window: w, left: image.Pt(1600, 1200), right: right,
				rotation: angle, zoom: 1, panX: 70, panY: -50}
			at := image.Pt(240, 165)
			a.Redraw()
			old := w.drawn
			a.ZoomAt(1.25, at)
			p := w.drawn
			x, y := float64(at.X), float64(at.Y)
			if p.Scale != 1.25 || math.Abs((x-p.X)/p.Scale-(x-old.X)) > 1e-9 ||
				math.Abs((y-p.Y)/p.Scale-(y-old.Y)) > 1e-9 {
				t.Errorf("right %v, rotation %d: point moved from %+v to %+v", right, angle, old, p)
			}
			a.ZoomAt(.8, at)
			if got := w.drawn; got.Scale != old.Scale || math.Abs(got.X-old.X) > 1e-9 || math.Abs(got.Y-old.Y) > 1e-9 {
				t.Errorf("right %v, rotation %d: round trip %+v -> %+v", right, angle, old, got)
			}
		}
	}
}

func TestZoomBoundsAndFallback(t *testing.T) {
	w := &testSurface{size: image.Pt(800, 600)}
	a := &Session{window: w, left: image.Pt(1600, 1200), panX: 70, panY: -50, zoom: 1}
	a.ZoomBy(1.25)
	if a.panX != 87.5 || a.panY != -62.5 {
		t.Fatalf("keyboard zoom moved the center, pan = %v, %v", a.panX, a.panY)
	}
	a.ZoomAt(.8, image.Pt(-1, 20))
	// ARM64 can fuse the multiply by 0.8 and the addition of the center.
	// Use the same subpixel tolerance as the pointer round trip above.
	if a.zoom != 1 || math.Abs(a.panX-70) > 1e-9 || math.Abs(a.panY+50) > 1e-9 {
		t.Fatalf("outside client: got zoom %v, pan (%v, %v), want 1, (70, -50)", a.zoom, a.panX, a.panY)
	}
	for _, factor := range []float64{1, 0, -1, math.NaN()} {
		a.ZoomBy(factor)
	}
	w.size = image.Point{}
	a.ZoomAt(2, image.Point{})
	if a.zoom != 1 {
		t.Fatalf("invalid input or minimized window changed zoom to %v", a.zoom)
	}
	w.size = image.Pt(200, 100)
	a.left = image.Pt(32769, 1000)
	a.Fit()
	fit := w.drawn
	a.ZoomBy(.8)
	if a.zoom != 0 || w.drawn != fit {
		t.Fatal("zooming out increased panorama scale or lost fit mode")
	}
	a.ZoomBy(1.25)
	if a.zoom != fit.Scale*1.25 {
		t.Fatalf("small scale jumped to %v", a.zoom)
	}
	a.ZoomBy(.5)
	if w.drawn != fit {
		t.Fatalf("cannot return to panorama fit: %+v, want %+v", w.drawn, fit)
	}
}

func TestSessionFitUpscale(t *testing.T) {
	w := &testSurface{size: image.Pt(1200, 800)}
	a := &Session{window: w, left: image.Pt(200, 100)}
	check := func(want Placement) {
		t.Helper()
		if w.drawn != want {
			t.Fatalf("upscale=%v zoom=%g got %+v, want %+v", w.upscale, a.zoom, w.drawn, want)
		}
	}
	a.Fit()
	check(Placement{Scale: 1, X: 500, Y: 350})
	w.upscale = true
	a.Redraw()
	check(Placement{Scale: 6, Y: 100})
	a.ActualSize()
	check(Placement{Scale: 1, X: 500, Y: 350})
	a.ZoomBy(2)
	w.upscale = false
	a.Redraw()
	check(Placement{Scale: 2, X: 400, Y: 300})
	w.upscale = true
	a.Redraw()
	check(Placement{Scale: 2, X: 400, Y: 300})

	// The page gap belongs to the canvas before scaling and rotation.
	a.right = image.Pt(190, 160)
	a.Fit()
	check(Placement{Scale: 3, Y: 160})
	a.Rotate()
	check(Placement{Scale: 2, X: 440})
	w.size = image.Pt(240, 300)
	a.Redraw()
	check(Placement{Scale: .75, X: 60})
	w.upscale = false
	w.size = image.Pt(1200, 800)
	a.Redraw()
	check(Placement{Scale: 1, X: 520, Y: 200})
}

func TestZoomFromTinyFullscreenFit(t *testing.T) {
	w := &testSurface{size: image.Pt(1200, 800), upscale: true}
	a := &Session{window: w, left: image.Pt(40, 40)}
	a.Fit()
	a.ZoomBy(1.25)
	if w.drawn.Scale != 20 || a.zoom != 0 {
		t.Fatalf("zoom in shrank a tiny page or left fit: %+v", w.drawn)
	}
	a.ZoomBy(.8)
	if w.drawn.Scale != 16 {
		t.Fatalf("zoom out jumped to the manual cap: %+v", w.drawn)
	}
	a.ZoomBy(1.25)
	if w.drawn.Scale != 20 {
		t.Fatalf("could not return to the fit scale: %+v", w.drawn)
	}
	w.upscale = false
	a.ZoomBy(1.25)
	if w.drawn.Scale != 20 {
		t.Fatalf("zoom in shrank a manual view on exit: %+v", w.drawn)
	}
	a.ActualSize()
	a.ZoomBy(100)
	if w.drawn.Scale != 8 {
		t.Fatalf("windowed zoom limit changed: %+v", w.drawn)
	}
}

func TestDragOnlyDrawsWhenPixelsMove(t *testing.T) {
	for _, angle := range []int{0, 90, 180, 270} {
		w := &testSurface{size: image.Pt(800, 600)}
		// Only the screen's X axis can pan at actual size.
		a := &Session{window: w, left: RotatedSize(image.Pt(1200, 480), angle), rotation: angle}
		a.Fit()
		a.Drag(10, -10)
		if w.draws != 1 || a.panX != 0 || a.panY != 0 {
			t.Errorf("fit at %d°: %d draws, pan %v %v", angle, w.draws, a.panX, a.panY)
		}
		a.ActualSize()
		w.draws = 0
		a.Drag(0, 0)
		a.Drag(0, 20)
		a.Drag(500, 30)
		a.Drag(40, 30)
		if w.draws != 1 || w.drawn.X != 0 || w.drawn.Y != 60 {
			t.Errorf("edge at %d°: %d draws, placement %+v", angle, w.draws, w.drawn)
		}
		// Reversing direction should move immediately, even while a
		// refinement is pending and the previous drag overshot the edge.
		a.pending = refineView
		w.draws = 0
		a.Drag(-500, -30)
		a.Drag(-200, 0)
		a.Drag(3, 0)
		if w.draws != 2 || w.drawn.X != -397 || w.drawn.Y != 60 {
			t.Errorf("pending at %d°: %d draws, placement %+v", angle, w.draws, w.drawn)
		}
		prev := w.drawn
		w.size = image.Point{}
		a.Drag(5, 8)
		w.size = image.Pt(800, 600)
		a.Redraw()
		if w.draws != 3 || w.drawn != prev {
			t.Errorf("restore at %d°: %d draws, placement %+v", angle, w.draws, w.drawn)
		}
	}
}

type faultSurface struct {
	testSurface
	title               string
	failRight, failDraw int
}

func (w *faultSurface) Title(s string)        { w.title = s }
func (w *faultSurface) ReportError(err error) { w.title = err.Error() }
func (w *faultSurface) Upload(slot int, page Page) error {
	if slot == 1 && w.failRight > 0 {
		w.failRight--
		return ErrSurfaceLost
	}
	return w.testSurface.Upload(slot, page)
}
func (w *faultSurface) Draw(p Placement, r int, c, l, right image.Point) error {
	if w.failDraw > 0 {
		w.failDraw--
		return ErrSurfaceLost
	}
	return w.testSurface.Draw(p, r, c, l, right)
}

func testSession(w *faultSurface, decode decodeFunc) *Session {
	w.ready = make(chan struct{}, 4)
	w.size = image.Pt(16, 16)
	paths := make([]collection.ImagePath, 5)
	a := &Session{window: w, paths: paths, displayed: -1, book: true}
	a.loader = startLoader(paths, 0, decode, w.Wake, func() {})
	a.load(loadView)
	return a
}

func receiveView(t *testing.T, a *Session, w *faultSurface) {
	t.Helper()
	synctest.Wait()
	select {
	case <-w.ready:
		a.Receive()
	default:
		t.Fatal("missing completion")
	}
}

func TestFlipKeepsResidentPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		a := testSession(w, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
			return syntheticPage(), nil
		})
		defer a.Close()
		receiveView(t, a, w)
		a.ToggleDirection()
		a.Rotate()
		a.ZoomBy(2)
		a.Drag(0, -3)
		slots, original := w.slots, w.drawn
		for _, tc := range []struct {
			axis, want Flip
			label      string
		}{
			{FlipHorizontal, FlipHorizontal, "[Flip H]"},
			{FlipVertical, FlipHorizontal | FlipVertical, "[Flip H+V]"},
			{FlipHorizontal, FlipVertical, "[Flip V]"},
			{FlipVertical, 0, ""},
		} {
			a.Flip(tc.axis)
			want := original
			want.Flip = tc.want
			if w.drawn != want || w.slots != slots || w.rotation != 90 || !a.rtl ||
				a.index != 0 || w.uploads != 2 || a.pending != idle || !strings.Contains(w.title, tc.label) {
				t.Fatalf("after flipping %v: %v, %d uploads, %q", tc.axis, w.drawn, w.uploads, w.title)
			}
		}
		if strings.Contains(w.title, "[Flip") {
			t.Fatalf("stale flip state: %q", w.title)
		}
		a.Flip(FlipVertical)
		a.Move(1)
		receiveView(t, a, w)
		if w.drawn.Flip != FlipVertical || a.index != 2 {
			t.Fatal("flip changed the page sequence or was lost on a turn")
		}
	})
}

func TestJumpToPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		a := testSession(w, func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
			f := syntheticPage()
			f.Pixels.(*image.RGBA).Pix[0] = byte(ref.index + 1)
			return f, nil
		})
		defer a.Close()
		receiveView(t, a, w)
		a.ToggleDirection()
		a.RotateLeft()
		a.ZoomBy(1.5)
		a.singles = map[int]bool{1: true}
		for _, n := range []int{-1, 0, 6, math.MaxInt} {
			a.JumpToPage(n)
		}
		if n, total := a.PageNumbers(); n != 1 || total != 5 || a.pending != idle ||
			a.rotation != 270 || a.zoom == 0 || !a.singles[1] {
			t.Fatalf("invalid request changed the view at %d/%d", n, total)
		}
		a.JumpToPage(3)
		receiveView(t, a, w)
		if n, total := a.PageNumbers(); n != 3 || total != 5 || w.slots[0].Pix[0] != 4 ||
			w.slots[1].Pix[0] != 3 || a.singles != nil || a.zoom != 0 || a.rotation != 270 {
			t.Fatalf("wrong RTL spread at %d/%d", n, total)
		}
		a.Rotate()
		a.JumpToPage(5)
		receiveView(t, a, w)
		if w.slots[0].Pix[0] != 5 || w.slots[1] != nil || a.rotation != 0 {
			t.Fatal("last page must stand alone")
		}
		a.Move(-1)
		receiveView(t, a, w)
		if n, _ := a.PageNumbers(); n != 3 {
			t.Fatalf("backward spread starts on page %d, want 3", n)
		}
	})
}

func TestMarkSpreadKeepsFirstPage(t *testing.T) {
	for _, direction := range []string{"ltr", "rtl"} {
		t.Run(direction, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				var decoded, skipped []int
				a := testSession(w, func(ref pageRef, hint imgdecode.Hint, accept imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					i := ref.index
					width, height := 40, 30
					if i == 1 {
						width = 48
					}
					if accept != nil && !accept(width, height) {
						skipped = append(skipped, i)
						return Frame{}, nil
					}
					decoded = append(decoded, i)
					size := image.Pt(width, height)
					if i != 0 && hint.MaxWidth != 0 {
						size = size.Div(2)
					}
					pix := image.NewRGBA(image.Rectangle{Max: size})
					pix.Pix[0] = byte(i)
					return Frame{Pixels: pix, Info: imgdecode.Info{SourceWidth: width, SourceHeight: height}}, nil
				})
				defer a.Close()
				a.MarkSpread()
				if a.learned != nil {
					t.Fatal("learned an unfinished view")
				}
				receiveView(t, a, w)
				first := w.slots[0]
				if direction == "rtl" {
					a.ToggleDirection()
				}
				a.MarkSpread()
				synctest.Wait()
				if len(a.learned) != 2 || !a.book || a.right.X > 0 || w.slots != [2]*image.RGBA{first, nil} ||
					w.uploads != 2 || a.resolution() != 1 || len(w.ready) != 0 || !slices.Equal(decoded, []int{0, 1}) {
					t.Fatalf("did not keep the original bitmap: %+v, decoded %v", w, decoded)
				}
				a.MarkSpread()
				if !strings.Contains(w.title, "already learned") || len(a.learned) != 2 {
					t.Fatal("learned duplicate proportions")
				}
				// Restore just the first page after device loss.
				w.failDraw = 1
				a.Redraw()
				receiveView(t, a, w)
				if !slices.Equal(decoded, []int{0, 1, 0}) || len(skipped) != 0 || w.slots[1] != nil {
					t.Fatalf("restore investigated a hidden partner: %v, %v", decoded, skipped)
				}
				a.Move(1)
				receiveView(t, a, w)
				if a.index != 1 || w.slots[0].Pix[0] != 1 || w.slots[1] != nil || !slices.Equal(skipped, []int{2}) {
					t.Fatalf("next view disregarded learning: index %d, skipped %v", a.index, skipped)
				}
				a.ActualSize()
				receiveView(t, a, w)
				if !slices.Equal(skipped, []int{2}) || a.resolution() != 1 {
					t.Fatal("zoom reprobed a rejected neighbor or did not refine the page")
				}
				a.Reload()
				receiveView(t, a, w)
				if !slices.Equal(skipped, []int{2, 2}) || w.slots[1] != nil {
					t.Fatal("reload lost the learned rule or did not reevaluate the neighbor")
				}
				a.Move(-1)
				receiveView(t, a, w)
				if a.index != 0 || w.slots[1] != nil {
					t.Fatal("backward turn did not restore the original single page")
				}
			})
		})
	}
}

func TestMoveOneShiftsTheSpread(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		a := testSession(w, func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
			i := ref.index
			f := syntheticPage()
			f.Pixels.(*image.RGBA).Pix[0] = byte(i)
			return f, nil
		})
		defer a.Close()
		check := func(index int, pair bool) {
			t.Helper()
			receiveView(t, a, w)
			if !a.book || a.index != index || int(w.slots[0].Pix[0]) != index ||
				(w.slots[1] != nil) != pair || pair && int(w.slots[1].Pix[0]) != index+1 {
				t.Fatalf("wanted page %d, pair %v, got index %d", index, pair, a.index)
			}
		}
		check(0, true)
		a.MoveOne(-1)
		if a.pending != idle {
			t.Fatal("moved before the beginning")
		}
		a.Move(1)
		a.MarkSpread()
		check(2, true)
		a.MoveOne(-1)
		check(1, true)
		a.Move(1)
		check(3, true)
		a.MoveOne(1)
		check(4, false)
		a.MoveOne(1)
		if a.pending != idle || a.learned != nil {
			t.Fatal("moved past the end or learned a stale view")
		}
		a.MoveOne(-1)
		check(3, true)
		a.ToggleBook()
		if a.pending != idle || a.book || w.slots[1] != nil || w.slots[0].Pix[0] != 3 {
			t.Fatal("leaving book mode reread the page with caching disabled")
		}
	})
}

func TestSurfaceLossDuringPresentation(t *testing.T) {
	for _, tc := range []struct {
		name         string
		upload, draw int
		success      bool
	}{
		{"second upload", 1, 0, true},
		{"draw", 0, 1, true},
		{"repeated upload", 2, 0, false},
		{"repeated draw", 0, 2, false},
		{"draw after upload failure", 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{failRight: tc.upload, failDraw: tc.draw}
				var decodes int
				a := testSession(w, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
					decodes++
					return syntheticPage(), nil
				})
				defer a.Close()
				receiveView(t, a, w)
				synctest.Wait()
				if decodes != 2 || a.pending != idle || len(w.ready) != 0 {
					t.Fatalf("retry repeated decode or request: %d, %v, %d", decodes, a.pending, len(w.ready))
				}
				if tc.success {
					if a.displayed != 0 || w.slots[0] == nil || w.slots[1] == nil || w.uploads < 3 {
						t.Fatalf("incomplete restore: %+v", w)
					}
				} else if a.displayed != -1 || w.slots != [2]*image.RGBA{} || !strings.Contains(w.title, ErrSurfaceLost.Error()) {
					t.Fatalf("stale resources or missing error: %+v", w)
				}
			})
		})
	}
}

func TestSurfaceLossAfterPresentation(t *testing.T) {
	for _, mode := range []string{"idle", "navigation", "persistent"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				a := testSession(w, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
					return syntheticPage(), nil
				})
				defer a.Close()
				receiveView(t, a, w)
				want := 0
				w.failDraw = 1
				if mode == "navigation" {
					a.Move(1)
					want = 2
				}
				if mode == "persistent" {
					w.failDraw = 3
					want = -1
				}
				a.Redraw()
				// A paint notification may arrive before the next result.
				a.Redraw()
				receiveView(t, a, w)
				synctest.Wait()
				if a.displayed != want || a.pending != idle || len(w.ready) != 0 {
					t.Fatalf("displayed %d, pending %v, ready %d", a.displayed, a.pending, len(w.ready))
				}
			})
		})
	}
}

func TestReturnToFitDuringRefinement(t *testing.T) {
	for _, mode := range []string{"reading", "completed", "failed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				resume := make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				var fullReads int
				var staleWanted bool
				a := testSession(w, func(_ pageRef, h imgdecode.Hint, _ imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
					edge := 16
					if h.MaxWidth == 0 {
						fullReads++
						if fullReads == 1 {
							switch mode {
							case "reading":
								<-resume
								staleWanted = wanted()
							case "failed":
								return Frame{}, errors.New("obsolete failure")
							}
						}
						edge = 32
					}
					return Frame{Pixels: image.NewRGBA(image.Rect(0, 0, edge, edge)),
						Info: imgdecode.Info{SourceWidth: 32, SourceHeight: 32}}, nil
				})
				defer a.Close()
				defer release()
				receiveView(t, a, w)
				preview := w.slots
				a.ActualSize()
				synctest.Wait()
				a.Fit()
				release()
				synctest.Wait()
				// A wake may already have been posted by the old request.
				for len(w.ready) != 0 {
					<-w.ready
					a.Receive()
				}
				if !a.showingCurrent() || a.hint != a.residentHint || w.slots != preview || w.uploads != 2 ||
					w.title != a.label() || staleWanted || (mode == "reading" && fullReads != 1) {
					t.Fatalf("reads %d, obsolete page wanted=%t, uploads=%d, pending=%d, title=%q",
						fullReads, staleWanted, w.uploads, a.pending, w.title)
				}
				a.ActualSize()
				receiveView(t, a, w)
				if a.resolution() != 1 || w.uploads != 4 {
					t.Fatal("subsequent zoom did not request both pages again")
				}
			})
		})
	}
}

func TestRefinementKeepsVisibleSpread(t *testing.T) {
	for _, mode := range []string{"fail first", "fail second", "move", "success"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				a := testSession(w, func(ref pageRef, h imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					i := ref.index
					f := syntheticPage()
					f.Info.SourceWidth, f.Info.SourceHeight = 32, 32
					if h.MaxWidth != 0 {
						f.Pixels = image.NewRGBA(image.Rect(0, 0, 16, 16))
						return f, nil
					}
					if (mode == "fail first" && i == 0) || (mode == "fail second" && i == 1) {
						return Frame{}, errors.New("limit exceeded")
					}
					f.Pixels = image.NewRGBA(image.Rect(0, 0, 32, 32))
					return f, nil
				})
				defer a.Close()
				receiveView(t, a, w)
				preview := w.slots
				a.ActualSize()
				if a.pending != refineView {
					t.Fatalf("pending %v", a.pending)
				}
				synctest.Wait()
				if mode == "move" {
					a.Move(1)
					if a.index != 2 {
						t.Fatalf("advanced to %d during refinement", a.index)
					}
					return
				}
				receiveView(t, a, w)
				a.Redraw()
				if a.pending != idle || a.displayed != 0 {
					t.Fatal("unexpected reload after refinement")
				}
				if mode == "success" {
					if w.slots[0] == preview[0] || w.slots[1] == preview[1] || a.resolution() != 1 {
						t.Fatal("did not replace both previews")
					}
				} else if w.slots != preview || !strings.Contains(w.title, "limit exceeded") {
					t.Fatalf("lost preview: %+v", w)
				} else {
					w.failDraw = 1
					a.Redraw()
					receiveView(t, a, w)
					if a.pending != idle || a.displayed != 0 || a.resolution() != 0.5 || w.slots[1] == nil {
						t.Fatal("restore used the failed refinement hint")
					}
				}
			})
		})
	}
}

func TestSessionPreviousSpreadEndsBeforeCurrentView(t *testing.T) {
	for _, mode := range []string{"end", "rtl", "incompatible", "broken", "single boundary"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				a := testSession(w, func(ref pageRef, hint imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					index := ref.index
					if mode == "broken" && index == 2 {
						return Frame{}, errors.New("damaged optional page")
					}
					width := 32
					if mode == "incompatible" && index == 2 || mode == "single boundary" && index >= 3 {
						width = 64
					}
					scale := 1
					if hint.MaxWidth != 0 {
						scale = 4
					}
					p := image.NewRGBA(image.Rect(0, 0, width/scale, 32/scale))
					p.Pix[0] = byte(index)
					return Frame{Pixels: p, Info: imgdecode.Info{SourceWidth: width, SourceHeight: 32}}, nil
				})
				defer a.Close()
				check := func(first, second int) {
					t.Helper()
					receiveView(t, a, w)
					if a.index != first || a.displayed != first || a.pending != idle {
						t.Fatalf("wanted first %d, index %d, displayed %d, pending %v", first, a.index, a.displayed, a.pending)
					}
					if a.rtl && second >= 0 {
						first, second = second, first
					}
					for i, want := range [2]int{first, second} {
						got := -1
						if w.slots[i] != nil {
							got = int(w.slots[i].Pix[0])
						}
						if got != want {
							t.Fatalf("slot %d = %d, want %d", i, got, want)
						}
					}
				}
				check(0, 1)
				if mode == "single boundary" {
					a.Move(1)
					check(2, -1)
					a.Move(1)
					check(3, 4)
					a.Move(-1)
					check(2, -1)
					a.Move(-1)
					check(0, 1)
					return
				}
				a.Last()
				check(4, -1)
				a.Move(-1)
				if mode == "rtl" {
					a.ToggleDirection()
				}
				first, second := 2, 3
				if mode == "incompatible" || mode == "broken" {
					first, second = 3, -1
				}
				check(first, second)
				a.ActualSize()
				check(first, second)
				a.Reload()
				check(first, second)
				a.Move(1)
				check(4, -1)
				if mode == "end" {
					a.Move(-1)
					check(2, 3)
					a.Move(-1)
					check(0, 1)
					if a.singles != nil {
						t.Fatal("paired reading accumulated history")
					}
				}
			})
		})
	}
}
