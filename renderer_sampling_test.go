//go:build sampling

package main

import (
	"flag"
	"fmt"
	"image"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"nv/internal/imgdecode"
)

// Reading GPU pixels requires RunGame on the main thread. Isolate it
// from the usual tests because Ebitengine cannot restart after shutdown.
var readback = flag.Bool("readback", false, "exercise the page renderer in a real GPU context and exit")
var timeSampling = flag.Bool("time-sampling", false, "include readback timings")

func TestMain(m *testing.M) {
	flag.Parse()
	if !*readback {
		os.Exit(m.Run())
	}
	ebiten.SetWindowTitle("NV sampling test")
	ebiten.SetWindowSize(64, 64)
	ebiten.SetRunnableOnUnfocused(true)
	p := &samplingProbe{}
	if err := ebiten.RunGameWithOptions(p, &ebiten.RunGameOptions{InitUnfocused: true, SkipTaskbar: true}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !p.finished || p.failed {
		os.Exit(1)
	}
}

type samplingProbe struct{ finished, failed bool }

func (p *samplingProbe) Layout(int, int) (int, int) { return 64, 64 }
func (p *samplingProbe) Update() error {
	if p.finished {
		return ebiten.Termination
	}
	return nil
}

func (p *samplingProbe) Draw(*ebiten.Image) {
	if p.finished {
		return
	}
	for _, vertical := range []bool{false, true} {
		p.check(vertical)
	}
	p.checkAlpha()
	if *timeSampling {
		p.samplingCost()
	}
	p.finished = true
}

// Force completion by reading one pixel. This includes command submission
// and synchronization, and excludes the first draw and presentation.
func (p *samplingProbe) samplingCost() {
	const batch = 16
	src := image.NewRGBA(image.Rect(0, 0, 4096, 2304))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+3] = byte(i>>2), 255
	}
	img := ebiten.NewImageFromImageWithOptions(src, &ebiten.NewImageFromImageOptions{Unmanaged: true})
	page := createDisplayImageFromEbitenImage(img)
	defer page.Deallocate()
	dst := ebiten.NewImage(4096, 2304)
	defer dst.Deallocate()
	pixel := dst.SubImage(image.Rect(200, 200, 201, 201)).(*ebiten.Image)
	// Limit the image used for readback to a dedicated 1x1 target.
	tiny := ebiten.NewImageWithOptions(image.Rect(0, 0, 1, 1), &ebiten.NewImageOptions{Unmanaged: true})
	defer tiny.Deallocate()
	for _, scale := range []float64{0.99, 0.89, 0.72, 0.64, 0.50, 0.38} {
		var m ebiten.GeoM
		m.Scale(scale, scale)
		for _, linear := range []bool{true, false} {
			var elapsed [25]time.Duration
			var b [4]byte
			for i := -1; i < len(elapsed); i++ {
				start := time.Now()
				for range batch {
					if linear {
						dst.DrawImage(img, &ebiten.DrawImageOptions{GeoM: m, Filter: ebiten.FilterLinear})
					} else {
						drawDisplayImageTiles(dst, page, m)
					}
					tiny.DrawImage(pixel, nil)
					tiny.ReadPixels(b[:])
				}
				if b[3] != 255 {
					fmt.Println("invalid timing sample", b)
					p.failed = true
					return
				}
				if i >= 0 {
					elapsed[i] = time.Since(start) / batch
				}
			}
			slices.Sort(elapsed[:])
			fmt.Printf("scale %.2f linear=%t median %.3f p95 %.3f ms\n",
				scale, linear, float64(elapsed[12])/1e6, float64(elapsed[23])/1e6)
		}
	}
}

func (p *samplingProbe) check(vertical bool) {
	const width = 1024
	point := func(x, y int) image.Point {
		if vertical {
			return image.Pt(y, x)
		}
		return image.Pt(x, y)
	}
	// Pack three independent tests into the color channels. The first
	// alternates black and white. The other two have periods 4 and 2.5.
	data := image.NewRGBA(image.Rectangle{Max: point(width, 32)})
	for y := range 32 {
		for x := range width {
			pos := point(x, y)
			i := data.PixOffset(pos.X, pos.Y)
			data.Pix[i] = byte((x & 1) * 255)
			data.Pix[i+1] = byte(math.Round(128 + 100*math.Cos(float64(x)*math.Pi/2)))
			data.Pix[i+2] = byte(math.Round(128 + 100*math.Cos(float64(x)*math.Pi*0.8)))
			data.Pix[i+3] = 255
		}
	}
	plain := createDisplayImageFromEbitenImage(ebiten.NewImageFromImage(data))
	defer plain.Deallocate()
	tiled, err := createTiledDisplayImage(data, 128)
	if err != nil {
		fmt.Println(err)
		p.failed = true
		return
	}
	defer tiled.Deallocate()
	applySourceDims(tiled, imgdecode.Info{SourceWidth: data.Rect.Dx(), SourceHeight: data.Rect.Dy()})
	for _, size := range []int{1024, 1019, 907, 811, 777, 683, 674, 625, 551, 512, 381, 217, 97} {
		ratio := float64(size) / width
		view := point(size+2, 32)
		dst := ebiten.NewImage(view.X, view.Y)
		var transform ebiten.GeoM
		transform.Scale(ratio, ratio)
		offset := 1.0
		if size == width {
			offset = 0.5 // An odd-sized window at 1:1.
		}
		transform.Translate(offset, offset)
		line := func(src DisplayImage) []byte {
			dst.Clear()
			drawDisplayImageTiles(dst, src, transform)
			b := image.Rectangle{Min: point(1, 2), Max: point(1+size, 3)}
			buf := make([]byte, size*4)
			dst.SubImage(b).(*ebiten.Image).ReadPixels(buf)
			return buf
		}
		a, b := line(plain), line(tiled)
		dst.Deallocate()
		var rms [3]float64
		seam := 0
		for i := 4; i < size-4; i++ {
			src := (float64(i)+0.5)/ratio - 0.5
			// Above the output Nyquist frequency the desired signal is
			// the mean. In band, compare with the original wave.
			want := [3]float64{127.5, 128, 128}
			if size == width {
				want[0] = float64((i & 1) * 255)
			}
			if ratio >= 0.5 {
				want[1] += 100 * math.Cos(src*math.Pi/2)
			}
			if ratio >= 0.8 {
				want[2] += 100 * math.Cos(src*math.Pi*0.8)
			}
			for k := range 3 {
				diff := float64(a[4*i+k]) - want[k]
				rms[k] += diff * diff
				delta := int(a[4*i+k]) - int(b[4*i+k])
				seam = max(seam, delta, -delta)
			}
		}
		for k := range 3 {
			rms[k] = math.Sqrt(rms[k] / float64(size-8))
		}
		fmt.Printf("vertical=%t size=%d stripes %.2f detail %.2f screen %.2f tile diff %d\n", vertical, size, rms[0], rms[1], rms[2], seam)
		if rms[0] > 2 || size >= 777 && rms[1] > 8 || size >= 512 && size <= 777 && rms[2] > 14 || seam > 2 {
			p.failed = true
		}
	}
}

// A hard transparent edge exercises negative filter lobes. The left
// edge of the texture also tests clamping within a shared atlas.
func (p *samplingProbe) checkAlpha() {
	data := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 32 {
			i := data.PixOffset(x, y)
			data.Pix[i], data.Pix[i+1], data.Pix[i+3] = 120, 60, 120
		}
	}
	src := createDisplayImageFromEbitenImage(ebiten.NewImageFromImage(data))
	defer src.Deallocate()
	dst := ebiten.NewImage(49, 24)
	defer dst.Deallocate()
	var m ebiten.GeoM
	m.Scale(49.0/64, 49.0/64)
	drawDisplayImageTiles(dst, src, m)
	buf := make([]byte, 49*24*4)
	dst.ReadPixels(buf)
	for i := 0; i < len(buf); i += 4 {
		x := (i / 4) % 49
		r, g, b, a := buf[i], buf[i+1], buf[i+2], buf[i+3]
		if r > a || g > a || b != 0 || x < 20 && (r != 120 || g != 60 || a != 120) || x > 29 && a != 0 {
			fmt.Printf("invalid premultiplied sample at (%d,%d): %v\n", x, i/(49*4), buf[i:i+4])
			p.failed = true
			return
		}
	}
}
