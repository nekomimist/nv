// Package testbook generates identical inputs for loader and window benchmarks.
package testbook

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"nv/internal/collection"
	"nv/testdata/testio"
)

// SquarePages returns separate files or stored ZIP members with the same
// synthetic pixels, and the encoded length of each image.
func SquarePages(b testing.TB, kind string, side, count int) ([]collection.ImagePath, int) {
	b.Helper()
	if kind != "JPEG" && kind != "PNG" && kind != "ZIP_JPEG" {
		b.Fatalf("unsupported test format %q", kind)
	}
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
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
	paths := make([]collection.ImagePath, 0, count)
	archive := filepath.Join(dir, "pages.zip")
	var writer *zip.Writer
	if kind == "ZIP_JPEG" {
		// Stream the archive. Buffering every page in memory pollutes the
		// process peak before a long-running viewer trial even starts.
		f, err := os.Create(archive)
		if err != nil {
			b.Fatal(err)
		}
		defer testio.Close(b, f)
		writer = zip.NewWriter(f)
	}
	for i := range count {
		name := strconv.Itoa(i) + ext
		if writer != nil {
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
	if writer != nil {
		if err := writer.Close(); err != nil {
			b.Fatal(err)
		}
	}
	return paths, buf.Len()
}
