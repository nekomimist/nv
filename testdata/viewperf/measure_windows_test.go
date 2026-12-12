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
)

var (
	logicalW = flag.Int("width", 1084, "window width in logical pixels for the regular viewer")
	logicalH = flag.Int("height", 761, "window height in logical pixels for the regular viewer")
	regular  = flag.String("regular", "", "path to the regular Windows binary")
	preview  = flag.String("preview", "", "path to the Win32 preview binary")
	preload  = flag.Bool("preload", true, "enable preloading in both viewers")
	trials   = flag.Int("trials", 1, "trials per viewer, alternating launch order")
	idle     = flag.Duration("idle", 3*time.Second, "interval to sample process CPU time")
	turns    = flag.Int("turns", 4, "round trips after the initial presentation")
)

var patches = [...]color.RGBA{{20, 215, 40, 255}, {215, 30, 170, 255}}

func writeArchive(t *testing.T, dest string) {
	const size = 2048
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetRGBA(x, y, color.RGBA{byte(x + y), byte(x/3 - y), byte(x ^ y), 255})
		}
	}
	for i, patch := range patches {
		draw.Draw(img, image.Rect(900, 900, 1148, 1148), image.NewUniform(patch), image.Point{}, draw.Src)
		entry, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%d.jpg", i), Method: zip.Store})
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
	if err := os.WriteFile(dest, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func trial(t *testing.T, dir, archive, app string, win32 bool) {
	t.Helper()
	cfg := filepath.Join(dir, "settings.json")
	previous := int('P')
	args := []string{"-c", cfg, archive}
	if win32 {
		previous = 0x25
		args = []string{fmt.Sprintf("-preload=%t", *preload), archive}
	} else {
		data := fmt.Sprintf(`{"window_width":%d,"window_height":%d,"preload_enabled":%t}`, *logicalW, *logicalH, *preload)
		if err := os.WriteFile(cfg, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second+*idle+time.Duration(*turns)*2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, app, args...)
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
	first := child.timing(t, start, patches[0], 0)
	time.Sleep(600 * time.Millisecond)
	before := child.sample(t)
	time.Sleep(*idle)
	after := child.sample(t)
	var next, back []float64
	for range *turns {
		next = append(next, child.timing(t, time.Now(), patches[1], 0x20))
		time.Sleep(120 * time.Millisecond)
		back = append(back, child.timing(t, time.Now(), patches[0], previous))
		time.Sleep(120 * time.Millisecond)
	}
	end := child.sample(t)
	fmt.Printf("%s client %dx%d dpi %d first %.2f ms idle %.0f ms CPU %.2f ms cycles %.2f M working %.2f MiB private %.2f MiB peak %.2f MiB next %.2f back %.2f ms\n",
		filepath.Base(app), child.info.width, child.info.height, child.info.dpi,
		first, float64(*idle)/1e6, after.cpu_ms-before.cpu_ms, (after.cycles-before.cycles)/1e6,
		after.working_mib, after.private_mib, end.peak_mib, next, back)
}

// Each executable and its inputs live on the same local volume. The
// regular viewer's temporary config also isolates its named pipe.
func TestWindowTiming(t *testing.T) {
	if *regular == "" && *preview == "" {
		t.Skip("specify -regular or -preview")
	}
	if *trials < 1 || *turns < 0 || *idle < 0 || *logicalW <= 0 || *logicalH <= 0 {
		t.Fatal("invalid trial count, turns, duration or window size")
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
		apps[i] = filepath.Join(dir, []string{"regular.exe", "preview.exe"}[i])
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
