package main

import (
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

type settingsRenderProbe struct {
	RenderState
	pageDraws    int
	overlayDraws int
}

func (p *settingsRenderProbe) GetDisplayContent() *DisplayContent {
	p.pageDraws++
	return p.RenderState.GetDisplayContent()
}

func (p *settingsRenderProbe) IsShowingInfo() bool {
	p.overlayDraws++
	return p.RenderState.IsShowingInfo()
}

func TestGUI_SettingsSkipViewerRenderingAndRestoreOnClose(t *testing.T) {
	g, controller, screen := settingsLayoutTestController(t, 800, 600, 24)
	probe := &settingsRenderProbe{RenderState: g}
	g.renderer = NewRenderer(probe)
	g.Draw(screen)
	if probe.pageDraws != 0 || probe.overlayDraws != 0 {
		t.Fatal("settings drew the underlying viewer")
	}
	if got := controller.settingsOverlay.GetWidget().Rect; got != screen.Bounds() {
		t.Fatalf("settings background does not cover screen: got %v, want %v", got, screen.Bounds())
	}

	// UI activity must also skip the viewer on subsequent settings frames.
	controller.redrawRequested = true
	g.Draw(screen)
	if probe.pageDraws != 0 || probe.overlayDraws != 0 {
		t.Fatal("settings redraw drew the underlying viewer")
	}

	// Exercise the UI transition without wasInputHandled forcing a redraw.
	g.ToggleSettings()
	controller.Update()
	if !controller.NeedsRedraw() {
		t.Fatal("closing settings did not request a redraw")
	}
	g.Draw(screen)
	if probe.pageDraws != 1 || probe.overlayDraws != 1 {
		t.Fatalf("closing settings did not restore viewer rendering: pages=%d overlays=%d", probe.pageDraws, probe.overlayDraws)
	}
}

func TestGUI_DrawRedrawTriggersAndIdle(t *testing.T) {
	g := &Game{config: defaultConfig()}
	probe := &settingsRenderProbe{RenderState: g}
	g.renderer = NewRenderer(probe)
	screen := ebiten.NewImage(800, 600)
	t.Cleanup(screen.Deallocate)

	checkDraw := func(label string, want int) {
		t.Helper()
		g.Draw(screen)
		if probe.pageDraws != want || probe.overlayDraws != want {
			t.Fatalf("%s: pages=%d overlays=%d, want %d", label, probe.pageDraws, probe.overlayDraws, want)
		}
	}
	checkDraw("initial frame", 1)
	checkDraw("unchanged frame", 1)
	g.wasInputHandled = true
	checkDraw("input", 2)
	checkDraw("input consumed", 2)
	g.forceRedrawFrames = 2
	checkDraw("first forced frame", 3)
	checkDraw("second forced frame", 4)
	checkDraw("forced frames consumed", 4)
	screen = ebiten.NewImage(900, 600)
	t.Cleanup(screen.Deallocate)
	checkDraw("resize", 5)
	checkDraw("resize consumed", 5)
}
