//go:build windows && cgo

package viewperf

import (
	"archive/zip"
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"nv/testdata/testio"
)

var (
	logicalW = flag.Int("width", 720, "window width in logical pixels for both viewers")
	logicalH = flag.Int("height", 500, "window height in logical pixels for both viewers")
	regular  = flag.String("regular", "", "path to the Ebitengine Windows binary")
	preview  = flag.String("preview", "", "path to the Win32 binary")
	restore  = flag.Bool("check-restore", false, "also check activation and file forwarding to a minimized Win32 window")
	preload  = flag.Bool("preload", true, "enable preloading in both viewers")
	cacheMiB = flag.Int("cache-mib", -1, "Win32 viewer cache budget in MiB (-1 uses the default)")
	trials   = flag.Int("trials", 1, "trials per viewer, alternating launch order")
	idle     = flag.Duration("idle", 3*time.Second, "interval to sample process CPU time")
	gap      = flag.Duration("gap", 120*time.Millisecond, "delay after each visible page change")
	pages    = flag.Int("pages", 2, "distinct pages in the archive (2-64)")
	turns    = flag.Int("turns", 4, "round trips through the archive after the initial presentation")
)

// Keep the original two-page benchmark unchanged. Every further page
// gets its own marker, so a skipped page cannot pass as a fast turn.
func marker(i int) color.RGBA {
	switch i {
	case 0:
		return color.RGBA{20, 215, 40, 255}
	case 1:
		return color.RGBA{215, 30, 170, 255}
	}
	channel := func(n int) byte { return byte(24 + 54*(n&3)) }
	return color.RGBA{channel(i), channel(i >> 2), channel(i >> 4), 255}
}

func writeArchive(t *testing.T, dest string) {
	const size = 2048
	file, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer testio.Close(t, file)
	z := zip.NewWriter(file)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetRGBA(x, y, color.RGBA{byte(x + y), byte(x/3 - y), byte(x ^ y), 255})
		}
	}
	for i := range *pages {
		draw.Draw(img, image.Rect(900, 900, 1148, 1148), image.NewUniform(marker(i)), image.Point{}, draw.Src)
		entry, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%02d.jpg", i), Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(entry, img, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
}

func trial(t *testing.T, dir, archive, app string, win32 bool) {
	t.Helper()
	cfg := app + ".json"
	data := fmt.Sprintf(`{"window_width":%d,"window_height":%d,"preload_enabled":%t}`, *logicalW, *logicalH, *preload)
	if err := os.WriteFile(cfg, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	previous := int('P')
	args := []string{"-c", cfg}
	if win32 {
		previous = 0x25
		if *cacheMiB >= 0 {
			args = append(args, fmt.Sprintf("-cache-mib=%d", *cacheMiB))
		}
		if *restore {
			args = append(args, "-single-instance")
		}
	}
	steps := *turns * (*pages - 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second+*idle+time.Duration(steps)*2*(time.Second+*gap))
	defer cancel()
	cmd := exec.CommandContext(ctx, app, append(args, archive)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "EBITENGINE_GRAPHICS_LIBRARY=directx")
	var log bytes.Buffer
	cmd.Stderr = &log
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := monitor(cmd.Process.Pid)
	defer func() {
		child.close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("%s exit %v", app, err)
		}
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	first := child.timing(t, start, marker(0), 0)
	time.Sleep(600 * time.Millisecond)
	before := child.sample(t)
	time.Sleep(*idle)
	after := child.sample(t)
	next, back := make([]float64, 0, steps), make([]float64, 0, steps)
	for n := range *turns {
		for i := 1; i < *pages; i++ {
			next = append(next, child.timing(t, time.Now(), marker(i), 0x20))
			time.Sleep(*gap)
		}
		if *pages > 2 && n == 0 {
			turn := child.sample(t)
			fmt.Printf("%s page %d working %.2f MiB private %.2f MiB peak %.2f MiB\n",
				filepath.Base(app), *pages, turn.working_mib, turn.private_mib, turn.peak_mib)
		}
		for i := *pages - 2; i >= 0; i-- {
			back = append(back, child.timing(t, time.Now(), marker(i), previous))
			time.Sleep(*gap)
		}
	}
	end := child.sample(t)
	if win32 && *restore {
		// Return to page 2, then distinguish activate-only from opening a
		// new book. Both commands must restore the same process and HWND.
		child.timing(t, time.Now(), marker(1), 0x20)
		for i := range 2 {
			child.minimize(t)
			forward := args
			if i == 1 {
				forward = append(forward, archive)
			}
			request, finish := context.WithTimeout(ctx, 5*time.Second)
			launch := exec.CommandContext(request, app, forward...)
			launch.Dir = dir
			out, err := launch.CombinedOutput()
			finish()
			if err != nil {
				t.Fatalf("launch %d: %v %s", i, err, out)
			}
			child.timing(t, time.Now(), marker(1-i), 0)
		}
		t.Log("restored the same window after both activation and forwarding")
	}
	fmt.Printf("%s client %dx%d dpi %d first %.2f ms idle %.0f ms CPU %.2f ms cycles %.2f M working %.2f MiB private %.2f MiB peak %.2f MiB next %.2f back %.2f ms\n",
		filepath.Base(app), child.info.width, child.info.height, child.info.dpi,
		first, float64(*idle)/1e6, after.cpu_ms-before.cpu_ms, (after.cycles-before.cycles)/1e6,
		after.working_mib, after.private_mib, end.peak_mib, next, back)
}

// Each executable and its inputs live on the same local volume. The
// temporary configurations also isolate their named pipes.
func TestWindowTiming(t *testing.T) {
	if *regular == "" && *preview == "" {
		t.Skip("specify -regular or -preview")
	}
	if *trials < 1 || *turns < 0 || *pages < 2 || *pages > 64 || *cacheMiB < -1 || *idle < 0 || *gap < 0 || *logicalW <= 0 || *logicalH <= 0 {
		t.Fatal("invalid trial count, turns, page count, duration or window size")
	}
	prepare(t)
	dir := t.TempDir()
	archive := filepath.Join(dir, "input.zip")
	writeArchive(t, archive)
	var apps [2]string
	for i, path := range []string{*regular, *preview} {
		if path == "" {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		apps[i] = filepath.Join(dir, []string{"ebiten.exe", "win32.exe"}[i])
		if err := os.WriteFile(apps[i], src, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range *trials {
		for j := range 2 {
			k := (i + j) % 2
			if apps[k] != "" {
				trial(t, dir, archive, apps[k], k == 1)
			}
		}
	}
}
