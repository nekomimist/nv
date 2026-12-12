// Run one synthetic texture per process to avoid cross-trial atlas reuse.
// Compare deltas within a backend. Swap chains and initial allocations differ.
package main

/*
#cgo CXXFLAGS: -std=c++17
#cgo LDFLAGS: -ldxgi -ld2d1 -luser32 -lshell32
#cgo amd64 LDFLAGS: -static-libgcc -static-libstdc++
#include "../../cmd/nvwin/window.h"
int nv_gpu_usage(uint64_t *local, uint64_t *nonlocal);
*/
import "C"

import (
	"flag"
	"fmt"
	"image"
	"os"
	"runtime"
	"unsafe"

	"nv/internal/textureplan"

	"github.com/hajimehoshi/ebiten/v2"
)

type usage struct{ local, nonlocal int64 }

func sample() usage {
	var local, nonlocal C.uint64_t
	if C.nv_gpu_usage(&local, &nonlocal) == 0 {
		fmt.Fprintln(os.Stderr, "DXGI memory counters unavailable")
		os.Exit(1)
	}
	return usage{int64(local), int64(nonlocal)}
}

type probe struct {
	method   string
	pixels   *image.RGBA
	frame    int
	before   usage
	textures []*ebiten.Image
}

func (p *probe) report() {
	now := sample()
	fmt.Printf("%s %dx%d local=%d nonlocal=%d delta_local=%d delta_nonlocal=%d bytes\n",
		p.method, p.pixels.Rect.Dx(), p.pixels.Rect.Dy(), now.local, now.nonlocal, now.local-p.before.local, now.nonlocal-p.before.nonlocal)
}
func (p *probe) Layout(int, int) (int, int) { return 96, 96 }
func (p *probe) Update() error {
	if p.frame >= 24 {
		p.report()
		return ebiten.Termination
	}
	return nil
}
func (p *probe) Draw(screen *ebiten.Image) {
	if p.frame == 0 {
		p.textures = []*ebiten.Image{ebiten.NewImageWithOptions(image.Rect(0, 0, 16, 16), &ebiten.NewImageOptions{Unmanaged: true})}
	}
	if p.frame == 12 {
		p.before = sample()
		p.textures[0].Deallocate()
		p.textures = p.allocate()
	}
	for _, tex := range p.textures {
		screen.DrawImage(tex, nil)
	}
	p.frame++
}

// Match the viewer's base texture dimensions. Each tile is opaque black,
// so only the extent of its gutter matters for this memory experiment.
func (p *probe) allocate() []*ebiten.Image {
	width, height := p.pixels.Rect.Dx(), p.pixels.Rect.Dy()
	mode := textureplan.Choose(width, height, 0, true)
	switch p.method {
	case "regular":
		mode = textureplan.Atlas
	case "unmanaged":
		mode = textureplan.Dedicated
	}
	options := &ebiten.NewImageFromImageOptions{Unmanaged: mode != textureplan.Atlas}
	if mode != textureplan.Tiled {
		return []*ebiten.Image{ebiten.NewImageFromImageWithOptions(p.pixels, options)}
	}
	var tiles []*ebiten.Image
	for y := 0; y < height; y += textureplan.Core {
		for x := 0; x < width; x += textureplan.Core {
			w := min(width-x, textureplan.Core) + 2*textureplan.Gutter
			h := min(height-y, textureplan.Core) + 2*textureplan.Gutter
			pix := image.NewRGBA(image.Rect(0, 0, w, h))
			for i := 3; i < len(pix.Pix); i += 4 {
				pix.Pix[i] = 255
			}
			tiles = append(tiles, ebiten.NewImageFromImageWithOptions(pix, options))
		}
	}
	return tiles
}

func (p *probe) direct2D() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w := C.nv_open(1)
	if w == nil {
		return fmt.Errorf("open failed")
	}
	defer C.nv_close(w)
	for _, src := range []*image.RGBA{image.NewRGBA(image.Rect(0, 0, 16, 16)), p.pixels} {
		x, y := C.int(src.Rect.Dx()), C.int(src.Rect.Dy())
		p.before = sample()
		if hr := C.nv_upload(w, 0, (*C.uint8_t)(unsafe.Pointer(&src.Pix[0])), x, y, C.int(src.Stride)); hr != 0 {
			return fmt.Errorf("upload failed 0x%08x", uint32(hr))
		}
		for range 12 {
			if hr := C.nv_draw(w, 0, 0, 1, 0, x, y, x, y, 0, 0); hr != 0 {
				return fmt.Errorf("draw failed 0x%08x", uint32(hr))
			}
		}
	}
	p.report()
	return nil
}
func run() error {
	width := flag.Int("width", 4096, "source width")
	height := flag.Int("height", 4096, "source height")
	mode := flag.String("mode", "regular", "regular, unmanaged, auto or d2d")
	flag.Parse()
	if *width < 1 || *height < 1 || *width > 8192 || *height > 8192 || *width**height > 24<<20 {
		return fmt.Errorf("choose dimensions up to 8192 and at most 24 Mi pixels")
	}
	p := &probe{method: *mode, pixels: image.NewRGBA(image.Rect(0, 0, *width, *height))}
	for i := 3; i < len(p.pixels.Pix); i += 4 {
		p.pixels.Pix[i] = 255
	}
	switch *mode {
	case "d2d":
		return p.direct2D()
	case "regular", "unmanaged", "auto":
		ebiten.SetWindowTitle("NV texture test")
		ebiten.SetWindowSize(96, 96)
		ebiten.SetRunnableOnUnfocused(true)
		return ebiten.RunGameWithOptions(p, &ebiten.RunGameOptions{GraphicsLibrary: ebiten.GraphicsLibraryDirectX, InitUnfocused: true, SkipTaskbar: true})
	default:
		return fmt.Errorf("unknown mode %q", *mode)
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
