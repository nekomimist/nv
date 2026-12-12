package imgdecode

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"testing"
)

func wrapJXL(codestream []byte, split bool) []byte {
	var out bytes.Buffer
	out.WriteString("\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a")
	box := func(name string, data []byte) {
		out.Write(binary.BigEndian.AppendUint32(nil, uint32(8+len(data))))
		out.WriteString(name)
		out.Write(data)
	}
	box("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))
	if split {
		half := len(codestream) / 2
		box("jxlp", append([]byte{0, 0, 0, 0}, codestream[:half]...))
		box("jxlp", append([]byte{0x80, 0, 0, 1}, codestream[half:]...))
	} else {
		box("jxlc", codestream)
	}
	return out.Bytes()
}

func TestJXLContainers(t *testing.T) {
	src := syntheticImage(35, 27)
	raw := encodeTestJXL(t, src)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"raw", raw},
		{"container", wrapJXL(raw, false)},
		{"split", wrapJXL(raw, true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !isJXLData(tc.data) {
				t.Fatal("missed JPEG XL signature")
			}
			limit := int64(len(src.Pix))
			for _, cap := range []int64{1, limit - 1} {
				if _, _, err := DecodeBytesScaled(tc.data, "page.png", Hint{MaxRGBABytes: cap}); !errors.Is(err, errImageTooLarge) {
					t.Fatalf("limit %d: %v", cap, err)
				}
			}
			got, info, err := DecodeBytesScaled(tc.data, "page.png", Hint{MaxRGBABytes: limit})
			if err != nil || got.Bounds() != src.Bounds() || info != infoFromImage(src) {
				t.Fatalf("decode: %+v, %v", info, err)
			}
			for y := range info.Height {
				for x := range info.Width {
					if c := color.NRGBAModel.Convert(got.At(x, y)); c != src.At(x, y) {
						t.Fatalf("(%d,%d): got %v, want %v", x, y, c, src.At(x, y))
					}
				}
			}
		})
	}
}

func TestJXLFullPrecision(t *testing.T) {
	src := image.NewNRGBA64(image.Rect(0, 0, 17, 13))
	for y := range src.Rect.Dy() {
		for x := range src.Rect.Dx() {
			src.SetNRGBA64(x, y, color.NRGBA64{
				R: uint16(3001*x + y), G: uint16(4411*y + x), B: 0xff03, A: uint16(65535 - 37*x*y),
			})
		}
	}
	img, err := DecodeBytes(encodeTestJXL(t, src), "test.jxl")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := img.(*image.NRGBA64)
	if !ok || !bytes.Equal(got.Pix, src.Pix) {
		t.Fatalf("lossless 16-bit pixels did not round trip (decoded as %T)", img)
	}
}
