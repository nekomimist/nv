package main

import (
	"github.com/hajimehoshi/ebiten/v2"
	"image"

	"nv/internal/imgdecode"
)

type stubImageManager struct {
	paths             []ImagePath
	images            []DisplayImage
	preloadDirections []NavigationDirection
	// getImageHints records every hint passed to GetImage, in call order,
	// so tests can verify a caller (e.g. calculateDisplayContent) computed
	// and threaded through the right decode budget.
	getImageHints []imgdecode.Hint
	// decodeBudget records the last hint published via SetDecodeBudget.
	decodeBudget imgdecode.Hint
}

func testDisplayImage(w, h int) DisplayImage {
	return createDisplayImageFromEbitenImage(ebiten.NewImage(w, h))
}

func testDisplayImages(images ...*ebiten.Image) []DisplayImage {
	result := make([]DisplayImage, 0, len(images))
	for _, img := range images {
		result = append(result, createDisplayImageFromEbitenImage(img))
	}
	return result
}

func (m *stubImageManager) GetImage(idx int, hint imgdecode.Hint) DisplayImage {
	m.getImageHints = append(m.getImageHints, hint)
	if idx < 0 || idx >= len(m.images) {
		return nil
	}
	return m.images[idx]
}

func (m *stubImageManager) GetBookModeImages(idx int, rightToLeft bool, leftHint, rightHint imgdecode.Hint) (DisplayImage, DisplayImage) {
	if rightToLeft {
		return m.GetImage(idx+1, leftHint), m.GetImage(idx, rightHint)
	}
	return m.GetImage(idx, leftHint), m.GetImage(idx+1, rightHint)
}

func (m *stubImageManager) EnsureResolution(idx int, hint imgdecode.Hint) {}

func (m *stubImageManager) SetDecodeBudget(hint imgdecode.Hint) { m.decodeBudget = hint }

func (m *stubImageManager) GetPath(idx int) (ImagePath, bool) {
	if idx < 0 || idx >= len(m.paths) {
		return ImagePath{}, false
	}
	return m.paths[idx], true
}

func (m *stubImageManager) SetPaths(paths []ImagePath) {
	m.paths = make([]ImagePath, len(paths))
	copy(m.paths, paths)
}

func (m *stubImageManager) SetVisiblePages(left, right int) {}
func (m *stubImageManager) ReopenPaths(paths []ImagePath)   { m.SetPaths(paths) }
func (m *stubImageManager) SourceSize(idx int) image.Point {
	if idx < 0 || idx >= len(m.images) || m.images[idx] == nil {
		return image.Point{}
	}
	return m.images[idx].SourceBounds().Size()
}

func (m *stubImageManager) GetPathsCount() int {
	return len(m.paths)
}

func (m *stubImageManager) StartPreload(currentIdx int, direction NavigationDirection) {
	m.preloadDirections = append(m.preloadDirections, direction)
}

func (m *stubImageManager) StopPreload() {}

func (m *stubImageManager) GetPreloadStats() PreloadStats {
	return PreloadStats{}
}

func (m *stubImageManager) ConsumeAsyncRefresh() bool {
	return false
}
