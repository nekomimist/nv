package main

import (
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

func (g *Game) Update() error {
	if ebiten.IsWindowBeingClosed() {
		g.shutdown()
		return ebiten.Termination
	}
	if g.applyPendingOpenRequests() {
		g.wasInputHandled = true
		g.renderer.hasSnapshot = false
	}

	if !g.wasInputHandled {
		g.wasInputHandled = g.inputHandler.HandleInput()
	}

	if g.overlayMessage != "" && time.Since(g.overlayMessageTime) >= overlayMessageDuration {
		g.overlayMessage = ""
		g.overlayMessageTime = time.Time{}
	}

	if g.imageManager.ConsumeAsyncRefresh() {
		g.calculateDisplayContent()
		g.renderer.hasSnapshot = false
		debugKV("cache", "async_refresh", "idx", g.idx)
	}

	if g.exitRequested {
		g.shutdown()
		return ebiten.Termination
	}

	g.updateUI()
	return nil
}

// Most sessions only need the image renderer and its lightweight overlays.
// Check after the async refresh so a failed decode gets its card immediately.
func (g *Game) updateUI() {
	if g.uiController == nil {
		if !g.needsWidgets() {
			return
		}
		g.uiController = NewUIController(g)
	}
	g.uiController.Update()
}

func (g *Game) Draw(screen *ebiten.Image) {
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	currentSnapshot := NewRenderStateSnapshot(g, w, h)
	redrawReason := ""

	uiNeedsRedraw := g.uiController != nil && g.uiController.NeedsRedraw()
	switch {
	case g.wasInputHandled:
		redrawReason = "input_handled"
	case !g.renderer.hasSnapshot:
		redrawReason = "missing_snapshot"
	case !currentSnapshot.Equals(g.renderer.lastSnapshot):
		redrawReason = "snapshot_changed"
	case g.forceRedrawFrames > 0:
		redrawReason = "forced_redraw"
	case uiNeedsRedraw:
		redrawReason = "ui_dirty"
	default:
		return
	}
	if g.uiController != nil {
		if g.showSettings {
			g.uiController.Draw(screen, nil)
		} else {
			g.renderer.DrawBase(screen)
			g.uiController.Draw(screen, g.renderer.DrawOverlays)
		}
	} else {
		g.renderer.Draw(screen)
	}
	if !g.showSettings {
		g.recordPresentation()
	}
	g.renderer.lastSnapshot = currentSnapshot
	g.renderer.hasSnapshot = true
	if debugMode {
		debugKV("renderer", "redraw", "reason", redrawReason, "width", w, "height", h, "force_redraw_frames", g.forceRedrawFrames)
	}

	if g.forceRedrawFrames > 0 {
		g.forceRedrawFrames--
	}
	g.wasInputHandled = false
}

func (g *Game) Layout(outsideWidth, outsideHeight int) (int, int) {
	return g.layoutWithScale(outsideWidth, outsideHeight, ebiten.Monitor().DeviceScaleFactor())
}

func (g *Game) layoutWithScale(outsideWidth, outsideHeight int, scale float64) (int, int) {
	size := devicePixels(outsideWidth, outsideHeight, scale)
	if g.currentLogicalW != outsideWidth || g.currentLogicalH != outsideHeight || g.currentViewport != size {
		g.currentLogicalW = outsideWidth
		g.currentLogicalH = outsideHeight
		g.currentViewport = size
		g.forceRedrawFrames = max(1, g.forceRedrawFrames)
		g.refreshViewport()
		debugKV("viewport", "layout_changed",
			"logical_width", outsideWidth,
			"logical_height", outsideHeight,
			"device_scale", scale,
		)
	}

	if !g.fullscreen {
		g.savedWinW = outsideWidth
		g.savedWinH = outsideHeight
	}
	return size.X, size.Y
}
