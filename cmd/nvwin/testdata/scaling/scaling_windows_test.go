//go:build windows && cgo && native_decode

package scaling

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"nv/internal/imgdecode"
)

var (
	warp = flag.Bool("warp", false, "use software Direct2D")
	fast = flag.Bool("fast-jpeg", false, "report comparison data with fast WIC JPEG reduction")
	div  = flag.Int("div", 0, "measure WIC memory on a single 4096-square image at a given divisor")
)

const n = 512

func testJPEG(t *testing.T, kx, ky int) []byte {
	img := image.NewGray(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			sample := 128 + 100*math.Cos(float64(kx*x+ky*y)*2*math.Pi/n)
			img.Pix[n*y+x] = byte(math.Round(sample))
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 98}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Above the output Nyquist limit the expected result is constant grey.
// At lower frequencies compare with the original sinusoid at pixel centers.
// Exclude four edge samples so clamping does not dominate the result.
func errorLevel(out []byte, size, kx, ky int) float64 {
	var err float64
	step := float64(n) / float64(size)
	for y := 4; y < size-4; y++ {
		for x := 4; x < size-4; x++ {
			want := 128.0
			if 2*kx < size {
				a := (float64(x)+.5)*step - .5
				b := (float64(y)+.5)*step - .5
				want += 100 * math.Cos((float64(kx)*a+float64(ky)*b)*2*math.Pi/n)
			}
			delta := float64(out[size*y+x]) - want
			err += delta * delta
		}
	}
	return math.Sqrt(err) / float64(size-8)
}

func (s scene) measure(t *testing.T, data []byte, size, kx, ky int) float64 {
	t.Helper()
	img, info, err := imgdecode.DecodeBytesScaled(data, "probe.jpg", imgdecode.Hint{MaxWidth: size, FastJPEG: *fast})
	if err != nil {
		t.Fatal(err)
	}
	rgba, ok := img.(*image.RGBA)
	if !ok || info.Reduced != (size <= n/2) || info.SourceWidth != n {
		t.Fatalf("unexpected JPEG output %T %+v", img, info)
	}
	return errorLevel(s.draw(t, rgba, n, size), size, kx, ky)
}

func TestResample(t *testing.T) {
	s := open(t, *warp)
	defer imgdecode.BeginBatch()()
	for _, size := range []int{300, 257, 256, 249, 206, 160, 134, 128, 108, 82, 69, 64, 54, 43, 34} {
		for _, frequency := range []float64{.5, 1.3, 1.7, 1.93} {
			kx := int(math.Round(float64(size) * frequency / 2))
			if kx > n/2 {
				continue
			}
			for _, ky := range []int{0, kx} {
				rmse := s.measure(t, testJPEG(t, kx, ky), size, kx, ky)
				t.Logf("size %d frequency %.2f cycles (%d,%d) RMSE %.2f", size, frequency, kx, ky, rmse)
				limit := 17.0
				if frequency >= 1.7 {
					limit = 9
				}
				if !*fast && rmse > limit {
					t.Errorf("size %d cycles (%d,%d) RMSE %.2f exceeds %.1f", size, kx, ky, rmse, limit)
				}
			}
		}
	}
}

// Run each divisor in its own process so the peak begins at the same baseline.
func TestPeak(t *testing.T) {
	if *div == 0 {
		t.Skip("use -div 1, 2, 4 or 8")
	}
	if *div != 1 && *div != 2 && *div != 4 && *div != 8 {
		t.Fatal("invalid divisor")
	}
	const width = 4096
	// Reuse one row to keep the setup from dominating peak memory.
	img := &image.Gray{Pix: make([]byte, width), Rect: image.Rect(0, 0, width, width)}
	for i := range img.Pix {
		img.Pix[i] = byte((i / 3) * 17)
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	debug.FreeOSMemory()
	defer imgdecode.BeginBatch()()
	start := peakMiB()
	if start == 0 {
		t.Fatal("GetProcessMemoryInfo failed")
	}
	now := time.Now()
	got, info, err := imgdecode.DecodeBytesScaled(data.Bytes(), "peak.jpg", imgdecode.Hint{MaxWidth: width / *div, FastJPEG: *fast})
	if err != nil || info.Width != width / *div {
		t.Fatalf("%+v %v", info, err)
	}
	fmt.Printf("%d -> %d elapsed %v process peak %.2f -> %.2f MiB\n", width, info.Width, time.Since(now), start, peakMiB())
	runtime.KeepAlive(got)
}

// Sweep through 49 source frequencies. In particular, an early fast
// reduction can fold fine patterns into the passband of a second scaler.
func TestHarmonics(t *testing.T) {
	s := open(t, *warp)
	defer imgdecode.BeginBatch()()
	for kx := 11; kx < n/2; kx += 5 {
		data := testJPEG(t, kx, 0)
		for _, size := range []int{256, 206, 160, 128, 108, 82, 64, 54, 43} {
			rmse := s.measure(t, data, size, kx, 0)
			t.Logf("size %d cycles %d RMSE %.2f", size, kx, rmse)
			if !*fast && kx > size && rmse > 7 {
				t.Errorf("size %d cycles %d high frequency RMSE %.2f exceeds 7", size, kx, rmse)
			}
		}
	}
}

// Simulate a two-color diagonal dot screen either sampled at pixel centers
// or integrated over an 8x8 grid. The first input has aliased harmonics of
// its own, which a display scaler cannot reliably remove.
func dots(t *testing.T, cycles, samples int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	wave := make([]float64, n*samples)
	for x := range wave {
		wave[x] = math.Cos(float64(cycles) * (float64(x) + .5) * 2 * math.Pi / float64(len(wave)))
	}
	for y := range n {
		for x := range n {
			ink := 0
			for _, a := range wave[y*samples : (y+1)*samples] {
				for _, b := range wave[x*samples : (x+1)*samples] {
					if a*b > .15 {
						ink++
					}
				}
			}
			channel := func(paper, dark int) byte {
				return byte(paper - (paper-dark)*ink/(samples*samples))
			}
			img.SetRGBA(x, y, color.RGBA{R: channel(253, 48), G: channel(246, 40), B: channel(230, 32), A: 255})
		}
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// Measure residual contrast in the green channel of an otherwise uniform
// tint. Exclude edge samples and compare means across multiple scales.
func contrast(out []byte, size int) float64 {
	var sum, squares float64
	for y := 4; y < size-4; y++ {
		for x := 4; x < size-4; x++ {
			v := float64(out[y*size+x])
			sum += v
			squares += v * v
		}
	}
	count := float64((size - 8) * (size - 8))
	return math.Sqrt(max(0, squares/count-(sum/count)*(sum/count)))
}

func TestHalftone(t *testing.T) {
	s := open(t, *warp)
	defer imgdecode.BeginBatch()()
	for _, samples := range []int{1, 8} {
		var sums [2]float64
		var count float64
		for _, size := range []int{256, 249, 206, 160, 128, 108, 82, 64, 54, 43} {
			for _, f := range []float64{1.3, 1.7, 1.93} {
				k := int(math.Round(float64(size) * f / 2))
				data := dots(t, k, samples)
				var levels [2]float64
				for i, fastJPEG := range []bool{true, false} {
					pixels, info, err := imgdecode.DecodeBytesScaled(data, "dots.jpg", imgdecode.Hint{MaxWidth: size, FastJPEG: fastJPEG})
					if err != nil || !info.Reduced {
						t.Fatalf("decode %+v %v", info, err)
					}
					img, ok := pixels.(*image.RGBA)
					if !ok {
						t.Fatalf("expected native RGBA, got %T", pixels)
					}
					levels[i] = contrast(s.draw(t, img, n, size), size)
					sums[i] += levels[i]
				}
				count++
				t.Logf("samples %d size %d cycles %d SD %.2f -> %.2f", samples, size, k, levels[0], levels[1])
			}
		}
		t.Logf("samples %d mean SD %.2f -> %.2f", samples, sums[0]/count, sums[1]/count)
		if sums[1] > .90*sums[0] {
			t.Errorf("samples %d retained %.1f%% of the original contrast", samples, 100*sums[1]/sums[0])
		}
	}
}
