// Command archivepages writes the 32 JPEG inputs for TestArchiveTraversal.
// Pack the same files with each archiver, keeping the original order.
package main

import (
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: archivepages NEW_DIRECTORY")
	}
	if err := generate(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}

func generate(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	for page := range 32 {
		// Similar sizes stress the reusable buffer. Vary the pixels
		// so the archive cannot compress away identical pages.
		rng := rand.New(rand.NewPCG(123, 456+uint64(page)))
		for i := 0; i < len(img.Pix); i += 4 {
			x, y := i/4%1024, i/4/1024
			n := rng.Uint32()
			img.Pix[i] = byte(x+y+page) + byte(n&63)
			img.Pix[i+1] = byte((x^y)+page) + byte(n>>6&63)
			img.Pix[i+2] = byte(x/3-y-page) + byte(n>>12&63)
			img.Pix[i+3] = 255
		}
		name := filepath.Join(dir, fmt.Sprintf("%02d.jpg", page))
		f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err := errors.Join(jpeg.Encode(f, img, &jpeg.Options{Quality: 88}), f.Close()); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}
