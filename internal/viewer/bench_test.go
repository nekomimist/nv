package viewer

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

// BenchmarkRevisit measures a warm back-and-forth turn. Include file or
// archive I/O and worker handoff but exclude the window and GPU upload.
func BenchmarkRevisit(b *testing.B) {
	for _, kind := range []string{"JPEG", "PNG", "ZIP_JPEG"} {
		b.Run(kind, func(b *testing.B) {
			paths := benchmarkPair(b, kind)
			ready := make(chan struct{}, 1)
			loader := NewLoader(paths, func() { ready <- struct{}{} }, DefaultOptions())
			defer loader.Close()
			turn := func(i int) {
				loader.Request(Request{Index: i, Hint: imgdecode.Hint{MaxWidth: 1280, MaxHeight: 960}})
				<-ready
				result := loader.Take()
				if result == nil || result.Err != nil || result.Index != i || result.First.Pixels == nil {
					b.Fatalf("page %d: %+v", i, result)
				}
			}
			turn(0)
			turn(1)
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				turn(i)
				i = 1 - i
			}
		})
	}
}

func benchmarkPair(b *testing.B, kind string) []collection.ImagePath {
	b.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2048, 2048))
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(31*x + 7*y), G: uint8(3*x + 19*y), B: uint8(11*x + 13*y), A: 255})
		}
	}
	dir := b.TempDir()
	var buf bytes.Buffer
	ext := ".jpg"
	if kind == "PNG" {
		ext = ".png"
		if err := png.Encode(&buf, img); err != nil {
			b.Fatal(err)
		}
	} else if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		b.Fatal(err)
	}
	var paths []collection.ImagePath
	archive := filepath.Join(dir, "pages.zip")
	var z bytes.Buffer
	writer := zip.NewWriter(&z)
	for _, name := range []string{"a" + ext, "b" + ext} {
		if kind == "ZIP_JPEG" {
			dst, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if err != nil {
				b.Fatal(err)
			}
			if _, err = dst.Write(buf.Bytes()); err != nil {
				b.Fatal(err)
			}
			paths = append(paths, collection.ImagePath{Path: archive + ":" + name, ArchivePath: archive, EntryPath: name})
		} else {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
				b.Fatal(err)
			}
			paths = append(paths, collection.ImagePath{Path: path})
		}
	}
	if kind == "ZIP_JPEG" {
		if err := writer.Close(); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(archive, z.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
	}
	return paths
}
