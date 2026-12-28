//go:build cgo && native_decode && (windows || linux)

package collection

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"nv/testdata/testio"
)

func nativeZIPFixture(t testing.TB, method uint16, data []byte, descriptor bool) *zipArchiveHandle {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	fh := &zip.FileHeader{Name: "画像.jpg", Method: method}
	var w io.Writer
	var err error
	if descriptor {
		w, err = z.CreateHeader(fh)
	} else {
		fh.CRC32 = crc32.ChecksumIEEE(data)
		fh.UncompressedSize64 = uint64(len(data))
		fh.CompressedSize64 = uint64(len(data))
		w, err = z.CreateRaw(fh)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pages.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := openArchiveHandle(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testio.Close(t, h) })
	return h.(*zipArchiveHandle)
}

func TestNativeZIP(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), minNativeZIP/16)
	for _, tc := range []struct {
		name       string
		method     uint16
		descriptor bool
	}{
		{"store", zip.Store, false},
		{"store_descriptor", zip.Store, true},
		{"deflate", zip.Deflate, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := nativeZIPFixture(t, tc.method, data, tc.descriptor)
			f := h.files[0]
			if (f.Flags&zipDescriptor != 0) != tc.descriptor {
				t.Fatal("wrong test fixture")
			}
			dst := make([]byte, 0, len(data)*2)
			got, err := h.readNativeZIP(f, dst)
			if err != nil || !bytes.Equal(got, data) || &got[0] != &dst[:1][0] {
				t.Fatalf("direct read = %d bytes, %v", len(got), err)
			}
			if _, err := h.readZIPFile(f, int64(len(data)-1), dst); !errors.Is(err, ErrInputTooLarge) {
				t.Fatalf("bypassed size limit: %v", err)
			}
			// Change the payload while leaving both checksum records intact.
			offset, err := f.DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.OpenFile(h.file.Name(), os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer testio.Close(t, file)
			corrupt := func(at int64) {
				t.Helper()
				if _, err := file.WriteAt([]byte{0xff, 0xff, 0xff, 0xff}, at); err != nil {
					t.Fatal(err)
				}
			}
			reject := func() {
				t.Helper()
				if _, err := readStandardZIP(f, nil); err == nil {
					t.Fatal("standard reader accepted corruption")
				}
				if out, err := h.readNativeZIP(f, dst); err == nil || out != nil {
					t.Fatalf("direct read returned %d bytes, %v", len(out), err)
				}
			}
			if tc.descriptor {
				crcAt := offset + int64(f.CompressedSize64) + 4
				corrupt(crcAt)
				reject()
				if _, err := file.WriteAt(binary.LittleEndian.AppendUint32(nil, f.CRC32), crcAt); err != nil {
					t.Fatal(err)
				}
			}
			corrupt(offset)
			reject()
		})
	}
}

func TestNativeZIPDescriptor(t *testing.T) {
	const crc = 0x11223344
	for _, sig := range []bool{false, true} {
		b := []byte{0}
		if sig {
			b = binary.LittleEndian.AppendUint32(b, 0x08074b50)
		}
		b = binary.LittleEndian.AppendUint32(b, crc)
		b = append(b, make([]byte, 8)...)
		if err := verifyZIPDescriptor(bytes.NewReader(b), 1, crc); err != nil {
			t.Fatal(err)
		}
		if err := verifyZIPDescriptor(bytes.NewReader(b), 1, crc+1); !errors.Is(err, zip.ErrChecksum) {
			t.Fatal(err)
		}
		for n := 1; n < len(b); n++ {
			if err := verifyZIPDescriptor(bytes.NewReader(b[:n]), 1, crc); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("signature %v, length %d: %v", sig, n, err)
			}
		}
	}
}

func TestNativeZIPBounds(t *testing.T) {
	data := bytes.Repeat([]byte{42}, minNativeZIP+1)
	h := nativeZIPFixture(t, zip.Deflate, data, true)
	for _, change := range []func(*zip.File){
		func(f *zip.File) { f.Flags |= 1 },
		func(f *zip.File) { f.Method = 99 },
		func(f *zip.File) { f.Name += "/" },
		func(f *zip.File) { f.CRC32 = 0 },
		func(f *zip.File) { f.UncompressedSize64 = minNativeZIP - 1 },
		func(f *zip.File) { f.UncompressedSize64 = maxBufferedInput },
		func(f *zip.File) { f.CompressedSize64 = ^uint64(0) },
	} {
		f := *h.files[0]
		change(&f)
		if out, err := h.readNativeZIP(&f, nil); err != nil || out != nil {
			t.Errorf("unsupported entry entered direct read: %d bytes, %v", len(out), err)
		}
	}
	for _, n := range []int{len(data) - 1, len(data) + 1} {
		f := *h.files[0]
		f.UncompressedSize64 = uint64(n)
		if out, err := h.readNativeZIP(&f, nil); err == nil || out != nil {
			t.Fatalf("accepted wrong output size %d", n)
		}
	}
}

func TestNativeZIPBorrowed(t *testing.T) {
	large := bytes.Repeat([]byte("page A"), 1<<16)
	small := bytes.Repeat([]byte("page B"), 1<<15)
	page := func(data []byte) ImagePath {
		h := nativeZIPFixture(t, zip.Deflate, data, true)
		return ImagePath{ArchivePath: h.file.Name(), EntryPath: h.files[0].Name, EntryNumber: 1}
	}
	a, b := page(large), page(small)
	c := NewArchiveCache()
	defer c.CloseAll()
	check := func(data, want []byte, err error) {
		t.Helper()
		if err != nil || !bytes.Equal(data, want) || len(data) != cap(data) {
			t.Fatalf("page len=%d cap=%d, want %d, err=%v", len(data), cap(data), len(want), err)
		}
	}
	owned, err := c.ReadImage(a, 0)
	check(owned, large, err)
	buf, err := c.BorrowAhead(a, int64(len(large)))
	check(buf, large, err)
	base := &buf[0]
	if base == &owned[0] || cap(c.input.data) <= len(large) || cap(c.input.data) > maxBufferedInput {
		t.Fatal("missing or shared DEFLATE workspace")
	}
	buf, err = c.BorrowImage(b, 0)
	check(buf, small, err)
	if &buf[0] != base || !bytes.Equal(owned, large) {
		t.Fatal("borrow failed to reuse its private workspace")
	}
	buf, err = c.BorrowImage(a, 0)
	check(buf, large, err)
	if &buf[0] != base {
		t.Fatal("smaller page discarded spare capacity")
	}
}

func BenchmarkZIPPayload(b *testing.B) {
	data := make([]byte, 2<<20)
	rng := rand.New(rand.NewPCG(23, 11))
	for i := range data {
		data[i] = byte(rng.Uint32())
	}
	for _, tc := range []struct {
		name   string
		method uint16
		raw    []byte
	}{
		{"store", zip.Store, data},
		{"deflate_random", zip.Deflate, data},
		{"deflate_repeated", zip.Deflate, bytes.Repeat(data[:8192], len(data)/8192)},
	} {
		h := nativeZIPFixture(b, tc.method, tc.raw, true)
		for _, mode := range []string{"standard", "native"} {
			b.Run(tc.name+"/"+mode, func(b *testing.B) {
				read := readStandardZIP
				if mode == "native" {
					read = h.readNativeZIP
				}
				f := h.files[0]
				buf, err := read(f, nil)
				if err != nil || !bytes.Equal(buf, tc.raw) {
					b.Fatalf("unexpected payload: %d bytes, %v", len(buf), err)
				}
				b.SetBytes(int64(len(tc.raw)))
				b.ReportAllocs()
				for b.Loop() {
					if _, err := read(f, buf); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
