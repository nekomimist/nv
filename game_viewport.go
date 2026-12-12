package main

import (
	"fmt"
	"image"
	"math"

	"github.com/hajimehoshi/ebiten/v2"

	"nv/internal/imgdecode"
	"nv/internal/viewer"
)

// ZoomMode represents the current zoom mode.
type ZoomMode int

const (
	ZoomModeFitWindow ZoomMode = iota // Automatic fit to window (width/height smaller)
	ZoomModeFitWidth                  // Fit to window width
	ZoomModeFitHeight                 // Fit to window height
	ZoomModeManual                    // Manual zoom level
)

func (m ZoomMode) String() string {
	switch m {
	case ZoomModeFitWindow:
		return "fit_window"
	case ZoomModeFitWidth:
		return "fit_width"
	case ZoomModeFitHeight:
		return "fit_height"
	case ZoomModeManual:
		return "manual"
	default:
		return "unknown"
	}
}

// ZoomState manages zoom and pan state.
type ZoomState struct {
	Mode       ZoomMode // Current zoom mode
	Level      float64  // Zoom level (1.0 = 100%, 2.0 = 200%, etc.)
	PanOffsetX float64  // Pan offset X coordinate
	PanOffsetY float64  // Pan offset Y coordinate
}

// NewZoomState creates a new zoom state with default values.
func NewZoomState() *ZoomState {
	return &ZoomState{
		Mode:       ZoomModeFitWindow,
		Level:      1.0,
		PanOffsetX: 0,
		PanOffsetY: 0,
	}
}

func (g *Game) zoomIn() {
	if g.zoomState.Mode != ZoomModeManual {
		debugKV("viewport", "zoom_switch_to_manual", "trigger", "zoom_in", "prev_mode", g.zoomState.Mode)
		g.switchToManual100()
		return
	}

	newLevel := g.zoomState.Level * 1.25
	if newLevel > 4.0 {
		g.zoomState.Level = 4.0
		g.checkDecodeBudget()
		g.showOverlayMessage("Maximum zoom 400%")
		return
	}

	g.zoomState.Level = newLevel
	g.refreshViewport()
	g.showOverlayMessage(fmt.Sprintf("%.0f%%", g.zoomState.Level*100))
	debugKV("viewport", "zoom_in", "level", g.zoomState.Level)
}

func (g *Game) zoomOut() {
	if g.zoomState.Mode != ZoomModeManual {
		debugKV("viewport", "zoom_switch_to_manual", "trigger", "zoom_out", "prev_mode", g.zoomState.Mode)
		g.switchToManual100()
		return
	}

	newLevel := g.zoomState.Level / 1.25
	if newLevel < 0.25 {
		g.zoomState.Level = 0.25
		g.refreshViewport()
		g.showOverlayMessage("Minimum zoom 25%")
		return
	}

	g.zoomState.Level = newLevel
	g.refreshViewport()
	g.showOverlayMessage(fmt.Sprintf("%.0f%%", g.zoomState.Level*100))
	debugKV("viewport", "zoom_out", "level", g.zoomState.Level)
}

func (g *Game) zoomReset() {
	g.switchToManual100()
}

func (g *Game) zoomFit() {
	prevMode := g.zoomState.Mode
	var message string
	switch prevMode {
	case ZoomModeFitWindow:
		g.zoomState.Mode = ZoomModeFitWidth
		message = "Fit to Width"
	case ZoomModeFitWidth:
		g.zoomState.Mode = ZoomModeFitHeight
		message = "Fit to Height"
	case ZoomModeFitHeight:
		g.switchToManual100()
		return
	default:
		g.zoomState.Mode = ZoomModeFitWindow
		message = "Fit to Window"
	}
	g.zoomState.PanOffsetX, g.zoomState.PanOffsetY = 0, 0
	g.needsInitialPanAlign = g.zoomState.Mode != ZoomModeFitWindow
	g.refreshViewport()
	g.showOverlayMessage(message)
	debugKV("viewport", "zoom_fit_cycle", "prev_mode", prevMode, "next_mode", g.zoomState.Mode, "level", g.zoomState.Level)
}

func (g *Game) switchToManual100() {
	prevMode := g.zoomState.Mode
	g.zoomState.Mode = ZoomModeManual
	g.needsInitialPanAlign = false
	g.zoomState.Level = 1.0
	g.zoomState.PanOffsetX = 0
	g.zoomState.PanOffsetY = 0
	g.checkDecodeBudget()
	g.showOverlayMessage("100%")
	debugKV("viewport", "zoom_reset_manual", "prev_mode", prevMode, "level", g.zoomState.Level)
}

func (g *Game) panUp() {
	if g.zoomState.Mode == ZoomModeFitWindow {
		return
	}

	_, stepY := g.getPanStep()
	g.zoomState.PanOffsetY += stepY
	g.clampPanToLimits()
	debugKV("viewport", "pan_up", "pan_y", g.zoomState.PanOffsetY)
}

func (g *Game) panDown() {
	if g.zoomState.Mode == ZoomModeFitWindow {
		return
	}

	_, stepY := g.getPanStep()
	g.zoomState.PanOffsetY -= stepY
	g.clampPanToLimits()
	debugKV("viewport", "pan_down", "pan_y", g.zoomState.PanOffsetY)
}

func (g *Game) panLeft() {
	if g.zoomState.Mode == ZoomModeFitWindow {
		return
	}

	stepX, _ := g.getPanStep()
	g.zoomState.PanOffsetX += stepX
	g.clampPanToLimits()
	debugKV("viewport", "pan_left", "pan_x", g.zoomState.PanOffsetX)
}

func (g *Game) panRight() {
	if g.zoomState.Mode == ZoomModeFitWindow {
		return
	}

	stepX, _ := g.getPanStep()
	g.zoomState.PanOffsetX -= stepX
	g.clampPanToLimits()
	debugKV("viewport", "pan_right", "pan_x", g.zoomState.PanOffsetX)
}

func (g *Game) panByDelta(deltaX, deltaY float64) {
	if g.zoomState.Mode == ZoomModeFitWindow {
		return
	}

	g.zoomState.PanOffsetX += deltaX
	g.zoomState.PanOffsetY += deltaY
	g.clampPanToLimits()
}

func devicePixels(w, h int, scale float64) image.Point {
	return image.Pt(int(float64(w)*scale), int(float64(h)*scale))
}

// Use the actual backbuffer, including fractional-DPI rounding. Before the
// first Layout, estimate its size from the configured window and monitor.
func (g *Game) deviceViewport() image.Point {
	if g.currentViewport.X > 0 && g.currentViewport.Y > 0 {
		return g.currentViewport
	}
	w, h := g.currentLogicalW, g.currentLogicalH
	if w <= 0 || h <= 0 {
		w, h = g.config.WindowWidth, g.config.WindowHeight
	}
	scale := 1.0
	if monitor := ebiten.Monitor(); monitor != nil {
		scale = monitor.DeviceScaleFactor()
	}
	return devicePixels(w, h, scale)
}

func (g *Game) getPanStep() (float64, float64) {
	size := g.deviceViewport()
	factor := g.zoomState.Level * 0.1
	return float64(size.X) * factor, float64(size.Y) * factor
}

// Recompute the zoom before comparing the loaded pixels to the new viewport.
// Do not consume the initial alignment on the loading placeholder.
func (g *Game) refreshViewport() {
	if g.zoomState == nil {
		return
	}
	g.updateZoomLevelForFitMode()
	if g.displayContent.ready() {
		if g.needsInitialPanAlign && g.currentViewport.X > 0 && g.currentViewport.Y > 0 {
			g.alignPanForCurrentFitModeIfConfigured()
			g.needsInitialPanAlign = false
		}
		g.clampPanToLimits()
	}
	g.checkDecodeBudget()
}

func (c *DisplayContent) ready() bool {
	if c == nil || c.LeftImage == nil || c.Metadata.ActualImages == 2 && c.RightImage == nil {
		return false
	}
	_, leftPending := c.LeftImage.(*loadingDisplayImage)
	_, rightPending := c.RightImage.(*loadingDisplayImage)
	return !leftPending && !rightPending
}

func (g *Game) updateZoomLevelForFitMode() {
	if g.zoomState.Mode == ZoomModeManual {
		return
	}
	iw, ih := g.getTransformedImageSize()
	size := g.deviceViewport()
	if iw <= 0 || ih <= 0 || size.X <= 0 || size.Y <= 0 {
		g.zoomState.Level = 1
		return
	}

	switch g.zoomState.Mode {
	case ZoomModeFitWindow:
		g.zoomState.Level = viewer.Place(size, image.Pt(iw, ih), 0, 0, 0, g.fullscreen).Scale
	case ZoomModeFitWidth:
		g.zoomState.Level = float64(size.X) / float64(iw)
	case ZoomModeFitHeight:
		g.zoomState.Level = float64(size.Y) / float64(ih)
	}
	debugKV("viewport", "fit_scale_updated",
		"mode", g.zoomState.Mode,
		"image_width", iw,
		"image_height", ih,
		"device_width", size.X,
		"device_height", size.Y,
		"level", g.zoomState.Level,
	)
}

func (g *Game) resetZoomToInitial() {
	*g.zoomState = ZoomState{Level: 1}
	switch g.config.InitialZoomMode {
	case "fit_width":
		g.zoomState.Mode = ZoomModeFitWidth
	case "fit_height":
		g.zoomState.Mode = ZoomModeFitHeight
	case "actual_size":
		g.zoomState.Mode = ZoomModeManual
	default:
		g.zoomState.Mode = ZoomModeFitWindow
	}
	g.needsInitialPanAlign = g.zoomState.Mode == ZoomModeFitHeight || g.zoomState.Mode == ZoomModeFitWidth
	debugKV("viewport", "zoom_reset_initial",
		"initial_zoom_mode", g.config.InitialZoomMode,
		"mode", g.zoomState.Mode,
		"needs_initial_pan_align", g.needsInitialPanAlign,
	)
}

// alignPanForCurrentFitModeIfConfigured nudges pan offsets to configured edges.
func (g *Game) alignPanForCurrentFitModeIfConfigured() {
	switch g.zoomState.Mode {
	case ZoomModeFitWidth:
		if g.config.FitWidthAlignTop {
			g.zoomState.PanOffsetY = 1e12
			debugKV("viewport", "fit_align_applied", "mode", g.zoomState.Mode, "axis", "y", "direction", "top")
		}
	case ZoomModeFitHeight:
		if g.config.FitHeightAlignLeft {
			g.zoomState.PanOffsetX = 1e12
			debugKV("viewport", "fit_align_applied", "mode", g.zoomState.Mode, "axis", "x", "direction", "left")
		}
	}
}

// Measure the original canvas so replacing a reduced decode never changes zoom.
func (g *Game) getTransformedImageSize() (int, int) {
	c := g.displayContent
	if c == nil || c.LeftImage == nil {
		return 0, 0
	}
	var right image.Point
	if c.RightImage != nil {
		right = c.RightImage.SourceBounds().Size()
	}
	size := viewer.CanvasSize(c.LeftImage.SourceBounds().Size(), right)
	size = viewer.RotatedSize(size, g.rotationAngle)
	return size.X, size.Y
}

// clampPanToLimits ensures pan offsets stay within valid boundaries.
func (g *Game) clampPanToLimits() {
	if g.zoomState.Mode == ZoomModeFitWindow {
		return
	}

	iw, ih := g.getTransformedImageSize()
	if iw == 0 || ih == 0 {
		return
	}

	size := g.deviceViewport()
	w, h := float64(size.X), float64(size.Y)
	scale := g.zoomState.Level
	sw := float64(iw) * scale
	sh := float64(ih) * scale
	prevPanX := g.zoomState.PanOffsetX
	prevPanY := g.zoomState.PanOffsetY

	maxX, maxY := max(0, (sw-w)/2), max(0, (sh-h)/2)
	g.zoomState.PanOffsetX = max(-maxX, min(maxX, prevPanX))
	g.zoomState.PanOffsetY = max(-maxY, min(maxY, prevPanY))

	if debugMode && (prevPanX != g.zoomState.PanOffsetX || prevPanY != g.zoomState.PanOffsetY) {
		debugKV("viewport", "pan_clamped",
			"mode", g.zoomState.Mode,
			"prev_pan_x", prevPanX,
			"prev_pan_y", prevPanY,
			"next_pan_x", g.zoomState.PanOffsetX,
			"next_pan_y", g.zoomState.PanOffsetY,
			"scaled_width", sw,
			"scaled_height", sh,
			"viewport_width", w,
			"viewport_height", h,
		)
	}
}

// GetZoomMode for InputState interface (drag permission checking).
func (g *Game) GetZoomMode() ZoomMode {
	return g.zoomState.Mode
}

// Zoom and pan state methods for RenderState interface.
func (g *Game) GetZoomLevel() float64 {
	return g.zoomState.Level
}

func (g *Game) GetPanOffsetX() float64 {
	return g.zoomState.PanOffsetX
}

func (g *Game) GetPanOffsetY() float64 {
	return g.zoomState.PanOffsetY
}

// Zoom and pan actions for InputActions interface.
func (g *Game) ZoomIn() {
	g.zoomIn()
}

func (g *Game) ZoomOut() {
	g.zoomOut()
}

func (g *Game) ZoomReset() {
	g.zoomReset()
}

func (g *Game) ZoomFit() {
	g.zoomFit()
}

func (g *Game) PanUp() {
	g.panUp()
}

func (g *Game) PanDown() {
	g.panDown()
}

func (g *Game) PanLeft() {
	g.panLeft()
}

func (g *Game) PanRight() {
	g.panRight()
}

func (g *Game) PanByDelta(deltaX, deltaY float64) {
	g.panByDelta(deltaX, deltaY)
}

// Express the device viewport in the image's unrotated coordinates. Split
// a provisional spread along the original X axis, even at quarter turns.
func (g *Game) decodeBudgetForSlot(bookSlot bool) imgdecode.Hint {
	return decodeBudgetHint(g.zoomState.Mode, g.deviceViewport(), g.rotationAngle, bookSlot)
}

func decodeBudgetHint(mode ZoomMode, size image.Point, rotation int, bookSlot bool) imgdecode.Hint {
	size = viewer.RotatedSize(size, rotation)
	if rotation%180 != 0 {
		switch mode {
		case ZoomModeFitWidth:
			mode = ZoomModeFitHeight
		case ZoomModeFitHeight:
			mode = ZoomModeFitWidth
		}
	}
	if bookSlot && size.X > 0 {
		size.X = max(1, (size.X-viewer.PageGap+1)/2)
	}
	switch mode {
	case ZoomModeFitWindow:
		return imgdecode.Hint{MaxWidth: max(0, size.X), MaxHeight: max(0, size.Y)}
	case ZoomModeFitWidth:
		return imgdecode.Hint{MaxWidth: max(0, size.X)}
	case ZoomModeFitHeight:
		return imgdecode.Hint{MaxHeight: max(0, size.Y)}
	default:
		return imgdecode.Hint{}
	}
}

// When the source sizes are known, each page occupies its share of
// the scaled canvas, including the scaled gap. An equal split would ask
// for too many pixels on the smaller page and too few on the larger one.
func (g *Game) pageBudgets(left, right int) (imgdecode.Hint, imgdecode.Hint) {
	hint := g.decodeBudgetForSlot(false)
	if right < 0 || g.zoomState.Mode == ZoomModeManual {
		return hint, hint
	}
	a, b := g.imageManager.SourceSize(left), g.imageManager.SourceSize(right)
	if min(a.X, a.Y, b.X, b.Y) <= 0 {
		half := g.decodeBudgetForSlot(true)
		return half, half
	}
	canvas := viewer.CanvasSize(a, b)
	budget := func(page image.Point) imgdecode.Hint {
		return imgdecode.Hint{
			MaxWidth:  decodeBudgetDimension(float64(hint.MaxWidth) * float64(page.X) / float64(canvas.X)),
			MaxHeight: decodeBudgetDimension(float64(hint.MaxHeight) * float64(page.Y) / float64(canvas.Y)),
		}
	}
	return budget(a), budget(b)
}

// decodeBudgetDimension converts a device-pixel budget dimension to an
// imgdecode.Hint field, rounding up so the decode is never smaller than the
// display actually needs. A non-positive input (including the startup edge
// case where currentLogicalW/H is still 0, before the first Layout call)
// maps to 0 -- imgdecode.Hint's own "unconstrained" zero value -- rather
// than a bogus negative or zero cap.
func decodeBudgetDimension(devicePixels float64) int {
	if devicePixels <= 0 {
		return 0
	}
	// Division followed by multiplication can place an exact fit one
	// representable step above an integer and trigger a full decode.
	return int(math.Ceil(math.Nextafter(devicePixels, 0)))
}

// Publish the single-page budget for speculative reads. Visible pages
// share one zoom factor, even when the two page sizes differ.
func (g *Game) checkDecodeBudget() {
	if g.imageManager == nil {
		return
	}

	g.imageManager.SetDecodeBudget(g.decodeBudgetForSlot(false))
	content := g.displayContent
	if !content.ready() {
		return
	}

	g.ensureVisibleResolution(content.Metadata.LeftPage-1, content.LeftImage)
	if content.Metadata.ActualImages == 2 {
		g.ensureVisibleResolution(content.Metadata.RightPage-1, content.RightImage)
	}
}

// ensureVisibleResolution requests a full-resolution refinement for idx if
// img -- the image currently displayed there -- is being drawn larger than
// its own decoded size. See checkDecodeBudget for the full rationale.
func (g *Game) ensureVisibleResolution(idx int, img DisplayImage) {
	if img == nil || idx < 0 || img.Bounds().Size() == img.SourceBounds().Size() {
		return
	}

	src := img.SourceBounds()
	hint := imgdecode.Hint{
		MaxWidth:  decodeBudgetDimension(g.zoomState.Level * float64(src.Dx())),
		MaxHeight: decodeBudgetDimension(g.zoomState.Level * float64(src.Dy())),
	}
	g.imageManager.EnsureResolution(idx, hint)
}
