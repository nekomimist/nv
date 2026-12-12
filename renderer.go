package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"nv/internal/viewer"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"golang.org/x/image/font/gofont/goregular"
)

// Common colors used in rendering
var (
	colorWhite     = color.RGBA{255, 255, 255, 255}
	colorLightGray = color.RGBA{192, 192, 192, 255}

	// Background colors for semi-transparent overlays
	bgColorLight = color.RGBA{0, 0, 0, 128} // Light semi-transparent
	bgColorDark  = color.RGBA{0, 0, 0, 200} // Dark semi-transparent
)

// Renderer handles all drawing operations
type Renderer struct {
	renderState  RenderState
	overlayFont  *text.GoTextFaceSource
	lastSnapshot RenderStateSnapshot // Previous frame's state for comparison
	hasSnapshot  bool                // Whether lastSnapshot holds a valid snapshot
}

func NewRenderer(renderState RenderState) *Renderer {
	return &Renderer{renderState: renderState}
}

// Parse the embedded font only when a HUD element actually needs text.
func (r *Renderer) fontSource() *text.GoTextFaceSource {
	if r.overlayFont == nil {
		s, err := text.NewGoTextFaceSource(bytes.NewReader(goregular.TTF))
		if err != nil {
			fatalKV("renderer", "font_init_failed", "error", err)
		}
		r.overlayFont = s
	}
	return r.overlayFont
}

func (r *Renderer) Draw(screen *ebiten.Image) {
	r.DrawBase(screen)
	r.DrawOverlays(screen)
}

// DrawBase clears the frame and renders only page content. EbitenUI error
// windows are drawn after this and before DrawOverlays.
func (r *Renderer) DrawBase(screen *ebiten.Image) {
	// Clear the screen since SetScreenClearedEveryFrame(false) is enabled
	screen.Clear()

	// Get display content - all rendering decisions are already made
	content := r.renderState.GetDisplayContent()
	if content == nil || content.LeftImage == nil {
		// No content to display
		return
	}

	// Draw images (unified handling for single and book mode)
	r.drawImagesDirect(screen, content.LeftImage, content.RightImage)
}

// DrawOverlays renders the existing lightweight HUD overlays. Modal and
// page-error UI is owned by UIController.
func (r *Renderer) DrawOverlays(screen *ebiten.Image) {
	// Draw info display (page status, etc.) at bottom of screen if enabled
	if r.renderState.IsShowingInfo() {
		r.drawInfoDisplay(screen)
	}

	// Draw page input overlay if active
	if r.renderState.IsInPageInputMode() {
		r.drawPageInputOverlay(screen)
	}

	// Draw overlay message if active
	if r.renderState.GetOverlayMessage() != "" && time.Since(r.renderState.GetOverlayMessageTime()) < overlayMessageDuration {
		r.drawOverlayMessage(screen)
	}
}

func (r *Renderer) drawPageInputOverlay(screen *ebiten.Image) {
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()

	// Create font for page input
	inputFont := &text.GoTextFace{
		Source: r.fontSource(),
		Size:   r.renderState.GetFontSize(),
	}

	// Create smaller font for range display
	rangeFont := &text.GoTextFace{
		Source: r.fontSource(),
		Size:   r.renderState.GetFontSize() * 0.8,
	}

	// Get total pages for range display
	totalPages := r.renderState.GetTotalPagesCount()

	// Create display texts
	inputText := fmt.Sprintf("Go to page: %s_", r.renderState.GetPageInputBuffer())
	rangeText := fmt.Sprintf("(1-%d)", totalPages)

	// Measure text dimensions
	inputWidth, inputHeight := text.Measure(inputText, inputFont, 0)
	rangeWidth, rangeHeight := text.Measure(rangeText, rangeFont, 0)

	// Calculate box dimensions (accommodate both lines)
	maxWidth := math.Max(inputWidth, rangeWidth)
	totalHeight := inputHeight + rangeHeight + 10 // 10px gap between lines

	padding := 20
	boxWidth := maxWidth + float64(padding*2)
	boxHeight := totalHeight + float64(padding*2)
	boxX := (float64(w) - boxWidth) / 2
	boxY := (float64(h) - boxHeight) / 2

	// Semi-transparent black background
	DrawFilledRect(screen, boxX, boxY, boxWidth, boxHeight, bgColorDark)

	// Draw input text (centered)
	inputTextX := boxX + (boxWidth-inputWidth)/2
	DrawText(screen, inputText, inputFont, inputTextX, boxY+float64(padding), colorWhite)

	// Draw range text (centered, below input text)
	rangeTextX := boxX + (boxWidth-rangeWidth)/2
	DrawText(screen, rangeText, rangeFont, rangeTextX, boxY+float64(padding)+inputHeight+10, colorLightGray)
}

func (r *Renderer) drawInfoDisplay(screen *ebiten.Image) {
	// Create font for info display (same size as help text)
	infoFont := &text.GoTextFace{
		Source: r.fontSource(),
		Size:   r.renderState.GetFontSize(),
	}

	// Get page status text
	infoText := r.buildPageNumberString()

	// Measure text dimensions
	textWidth, textHeight := text.Measure(infoText, infoFont, 0)

	// Position at bottom right corner
	padding := 10.0
	textX := float64(screen.Bounds().Dx()) - textWidth - padding
	textY := float64(screen.Bounds().Dy()) - textHeight - padding

	// Semi-transparent background
	bgPadding := 5.0
	bgX := textX - bgPadding
	bgY := textY - bgPadding
	bgW := textWidth + bgPadding*2
	bgH := textHeight + bgPadding*2

	DrawFilledRect(screen, bgX, bgY, bgW, bgH, bgColorLight)

	// Draw text
	DrawText(screen, infoText, infoFont, textX, textY, colorWhite)
}

func (r *Renderer) drawOverlayMessage(screen *ebiten.Image) {
	// Create font for overlay message
	messageFont := &text.GoTextFace{
		Source: r.fontSource(),
		Size:   r.renderState.GetFontSize(),
	}

	// Measure text dimensions
	textWidth, textHeight := text.Measure(r.renderState.GetOverlayMessage(), messageFont, 0)

	// Calculate position (center of screen)
	padding := 20.0
	boxWidth := textWidth + padding*2
	boxHeight := textHeight + padding*2
	boxX := (float64(screen.Bounds().Dx()) - boxWidth) / 2
	boxY := (float64(screen.Bounds().Dy()) - boxHeight) / 2

	// Semi-transparent black background
	DrawFilledRect(screen, boxX, boxY, boxWidth, boxHeight, bgColorDark)

	// Draw text
	DrawText(screen, r.renderState.GetOverlayMessage(), messageFont, boxX+padding, boxY+padding, colorWhite)
}

func (r *Renderer) buildPageNumberString() string {
	content := r.renderState.GetDisplayContent()
	if content == nil {
		return "0 / 0"
	}

	total := content.Metadata.TotalPages
	leftPage := content.Metadata.LeftPage
	rightPage := content.Metadata.RightPage
	actualImages := content.Metadata.ActualImages

	if actualImages == 2 {
		separator := "→"
		if leftPage > rightPage {
			separator = "←"
		}
		return fmt.Sprintf("%d%s%d / %d", leftPage, separator, rightPage, total)
	}

	return fmt.Sprintf("%d / %d", leftPage, total)
}

type displayLayout struct {
	canvasW      int
	canvasH      int
	transformedW int
	transformedH int
	leftX        int
	leftY        int
	rightX       int
	rightY       int
}

var tileTriangleIndices = []uint16{0, 1, 2, 1, 2, 3}

// drawImagesDirect draws images (single or book mode) without any mode checking.
func (r *Renderer) drawImagesDirect(screen *ebiten.Image, leftImg, rightImg DisplayImage) {
	if leftImg == nil {
		return
	}

	layout := r.calculateDisplayLayout(leftImg, rightImg)
	scale, offsetX, offsetY := r.calculateDisplayTransform(screen, layout.transformedW, layout.transformedH)
	drawDisplayImageTiles(screen, leftImg, r.calculateImageTransform(layout, scale, offsetX, offsetY, layout.leftX, layout.leftY))
	if rightImg != nil {
		drawDisplayImageTiles(screen, rightImg, r.calculateImageTransform(layout, scale, offsetX, offsetY, layout.rightX, layout.rightY))
	}
}

// calculateDisplayLayout arranges leftImg/rightImg into a canvas measured in
// source pixels (DisplayImage.SourceBounds), not decoded-texture pixels
// (DisplayImage.Bounds) -- see getTransformedImageSize in game_viewport.go
// for why zoom/fit-scale math needs the source-space size. The actual
// (possibly smaller) texture is placed into this canvas at draw time via
// textureToScreen.
func (r *Renderer) calculateDisplayLayout(leftImg, rightImg DisplayImage) displayLayout {
	left := leftImg.SourceBounds().Size()
	var right image.Point
	if rightImg != nil {
		right = rightImg.SourceBounds().Size()
	}
	canvas := viewer.CanvasSize(left, right)
	size := viewer.RotatedSize(canvas, r.renderState.GetRotationAngle())
	layout := displayLayout{
		canvasW: canvas.X, canvasH: canvas.Y,
		transformedW: size.X, transformedH: size.Y,
	}
	if rightImg != nil {
		layout.leftY = canvas.Y/2 - left.Y/2
		layout.rightX = canvas.X - right.X
		layout.rightY = canvas.Y/2 - right.Y/2
	}
	return layout
}

func (r *Renderer) calculateDisplayTransform(screen *ebiten.Image, imageW, imageH int) (float64, float64, float64) {
	return r.calculateDisplayTransformForSize(screen.Bounds().Dx(), screen.Bounds().Dy(), imageW, imageH)
}

func (r *Renderer) calculateDisplayTransformForSize(width, height, imageW, imageH int) (float64, float64, float64) {
	zoom := r.renderState.GetZoomLevel()
	if r.renderState.GetZoomMode() == ZoomModeFitWindow {
		zoom = 0
	}
	pos := viewer.Place(image.Pt(width, height), image.Pt(imageW, imageH), zoom, r.renderState.GetPanOffsetX(), r.renderState.GetPanOffsetY(), r.renderState.IsFullscreen())
	return pos.Scale, pos.X, pos.Y
}

// displayImageScreenRect reports the axis-aligned screen rectangle occupied
// by one page in the current spread. Error cards use this to avoid covering
// the successfully rendered page when only one side of a spread failed.
func (r *Renderer) displayImageScreenRect(width, height int, leftImg, rightImg DisplayImage, slot int) image.Rectangle {
	if leftImg == nil || (slot != 0 && slot != 1) {
		return image.Rectangle{}
	}

	layout := r.calculateDisplayLayout(leftImg, rightImg)
	img := leftImg
	imageX, imageY := layout.leftX, layout.leftY
	if slot == 1 {
		if rightImg == nil {
			return image.Rectangle{}
		}
		img = rightImg
		imageX, imageY = layout.rightX, layout.rightY
	}

	scale, offsetX, offsetY := r.calculateDisplayTransformForSize(
		width, height, layout.transformedW, layout.transformedH,
	)
	transform := r.calculateImageTransform(
		layout, scale, offsetX, offsetY, imageX, imageY,
	)
	bounds := img.SourceBounds()
	w, h := float64(bounds.Dx()), float64(bounds.Dy())
	points := [4][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		x, y := transform.Apply(point[0], point[1])
		minX, minY = math.Min(minX, x), math.Min(minY, y)
		maxX, maxY = math.Max(maxX, x), math.Max(maxY, y)
	}
	return image.Rect(
		int(math.Floor(minX)), int(math.Floor(minY)),
		int(math.Ceil(maxX)), int(math.Ceil(maxY)),
	)
}

// calculateImageTransform maps one page's original pixels to screen space.
func (r *Renderer) calculateImageTransform(layout displayLayout, scale, offsetX, offsetY float64, imageX, imageY int) ebiten.GeoM {
	centerX := float64(layout.canvasW) / 2
	centerY := float64(layout.canvasH) / 2
	var transform ebiten.GeoM
	transform.Translate(float64(imageX), float64(imageY))
	transform.Translate(-centerX, -centerY)

	if r.renderState.IsFlippedH() {
		transform.Scale(-1, 1)
	}
	if r.renderState.IsFlippedV() {
		transform.Scale(1, -1)
	}
	if angle := r.renderState.GetRotationAngle(); angle != 0 {
		transform.Rotate(float64(angle) * math.Pi / 180)
	}

	transform.Translate(float64(layout.transformedW)/2, float64(layout.transformedH)/2)
	transform.Scale(scale, scale)
	transform.Translate(offsetX, offsetY)
	return transform
}

// textureToScreen accounts for independent rounding of the decoded width and
// height. For example, a 101x8000 JPEG can decode to 13x1000 at 1/8 scale.
func textureToScreen(img DisplayImage, page ebiten.GeoM) ebiten.GeoM {
	decoded, source := img.Bounds().Size(), img.SourceBounds().Size()
	if decoded == source || decoded.X <= 0 || decoded.Y <= 0 {
		return page
	}
	var transform ebiten.GeoM
	transform.Scale(float64(source.X)/float64(decoded.X), float64(source.Y)/float64(decoded.Y))
	transform.Concat(page)
	return transform
}

//go:embed downscale.kage
var downscaleSource []byte

var downscaleShader = sync.OnceValue(func() *ebiten.Shader {
	shader, err := ebiten.NewShader(downscaleSource)
	if err != nil {
		warnKV("renderer", "downscale_shader_failed", "error", err)
		return nil
	}
	return shader
})

// The transform includes any reduction performed by the decoder. At 1:1
// align each page separately, even when an odd window or spread centers it
// on a half pixel. Ebitengine's mipmaps take over below half size.
func samplingTransform(transform ebiten.GeoM) (ebiten.GeoM, float32) {
	sx := math.Hypot(transform.Element(0, 0), transform.Element(1, 0))
	sy := math.Hypot(transform.Element(0, 1), transform.Element(1, 1))
	if math.Abs(sx-1) < 1e-9 && math.Abs(sy-1) < 1e-9 {
		for axis := range 2 {
			transform.SetElement(axis, 2, math.Floor(transform.Element(axis, 2)+0.5))
		}
		return transform, 0
	}
	ratio := min(sx, sy)
	if ratio < 0.5 || ratio >= 1 {
		return transform, 0
	}
	// Gradually restore four-pixel detail above the half-size cutoff.
	return transform, float32(min(1, 0.5+(ratio-0.5)/0.6))
}

func drawDisplayImageTiles(screen *ebiten.Image, img DisplayImage, page ebiten.GeoM) {
	tiles := img.Tiles()
	if len(tiles) == 0 {
		return
	}
	transform, gain := samplingTransform(textureToScreen(img, page))
	var shader *ebiten.Shader
	if gain > 0 {
		shader = downscaleShader()
	}
	if shader == nil && len(tiles) == 1 && tiles[0].SrcX == 0 && tiles[0].SrcY == 0 {
		if tile := tiles[0]; tile.Image != nil {
			screen.DrawImage(tile.Image, &ebiten.DrawImageOptions{GeoM: transform, Filter: ebiten.FilterLinear})
		}
		return
	}

	op := &ebiten.DrawTrianglesOptions{Filter: ebiten.FilterLinear}
	viewport := screen.Bounds()
	for _, tile := range tiles {
		if tile.Image == nil {
			continue
		}
		vertices := displayTileVertices(tile, transform)
		if !tileIntersects(&vertices, viewport) {
			continue
		}
		if shader == nil {
			screen.DrawTriangles(vertices[:], tileTriangleIndices, tile.Image, op)
			continue
		}
		for i := range vertices {
			vertices[i].Custom0 = gain
		}
		var opts ebiten.DrawTrianglesShaderOptions
		opts.Images[0] = tile.Image
		screen.DrawTrianglesShader(vertices[:], tileTriangleIndices, shader, &opts)
	}
}

// Transform absolute integer corners with one matrix per page. Shared edges
// then get bit-identical float32 positions even at fractional zoom levels.
func displayTileVertices(tile DisplayTile, transform ebiten.GeoM) [4]ebiten.Vertex {
	vertex := func(x, y int) ebiten.Vertex {
		dx, dy := transform.Apply(float64(tile.X+x), float64(tile.Y+y))
		return ebiten.Vertex{
			DstX: float32(dx), DstY: float32(dy),
			SrcX: float32(tile.SrcX + x), SrcY: float32(tile.SrcY + y),
			ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1,
		}
	}
	return [4]ebiten.Vertex{vertex(0, 0), vertex(tile.W, 0), vertex(0, tile.H), vertex(tile.W, tile.H)}
}

func tileIntersects(v *[4]ebiten.Vertex, viewport image.Rectangle) bool {
	return max(v[0].DstX, v[1].DstX, v[2].DstX, v[3].DstX) > float32(viewport.Min.X) &&
		min(v[0].DstX, v[1].DstX, v[2].DstX, v[3].DstX) < float32(viewport.Max.X) &&
		max(v[0].DstY, v[1].DstY, v[2].DstY, v[3].DstY) > float32(viewport.Min.Y) &&
		min(v[0].DstY, v[1].DstY, v[2].DstY, v[3].DstY) < float32(viewport.Max.Y)
}
