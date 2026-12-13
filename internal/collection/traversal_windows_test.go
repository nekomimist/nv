//go:build windows && cgo && native_decode

package collection

import (
	"flag"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"nv/testdata/testio"
	"nv/testdata/winmem"
)

var trialBook = flag.String("archive-trial", "", "archive to measure in both directions on a local volume")

// Keep archive costs separate from image decode, pixel caching and upload.
// A new cache for each direction avoids measuring the last entry twice.
func TestArchiveTraversal(t *testing.T) {
	if *trialBook == "" {
		t.Skip("set -archive-trial to a test book")
	}
	path := filepath.Join(t.TempDir(), "test"+filepath.Ext(*trialBook))
	func() {
		src, err := os.Open(*trialBook)
		if err != nil {
			t.Fatal(err)
		}
		defer testio.Close(t, src)
		dst, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer testio.Close(t, dst)
		if _, err := io.Copy(dst, src); err != nil {
			t.Fatal(err)
		}
	}()
	start := time.Now()
	book, err := OpenOrdered(t.Context(), []string{path}, Entry)
	if err != nil {
		t.Fatal(err)
	}
	count := len(book.Paths)
	t.Logf("listed %d pages in %.2f ms, CPUs=%d", count, time.Since(start).Seconds()*1000, runtime.NumCPU())
	checksums := make([]uint32, count)
	for _, direction := range []int{1, -1} {
		c := NewArchiveCache()
		debug.FreeOSMemory()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		var total int64
		var elapsed, first time.Duration
		for n := range count {
			i := n
			if direction < 0 {
				i = count - 1 - n
			}
			start = time.Now()
			data, err := c.BorrowImage(book.Paths[i], 256<<20)
			elapsed += time.Since(start)
			if n == 0 {
				first = elapsed
			}
			if err != nil {
				c.CloseAll()
				t.Fatal(err)
			}
			total += int64(len(data))
			sum := crc32.ChecksumIEEE(data)
			if direction < 0 && sum != checksums[i] {
				c.CloseAll()
				t.Fatalf("page %d differs", i)
			}
			checksums[i] = sum
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		stats, err := winmem.Process()
		c.CloseAll()
		if err != nil {
			t.Fatal(err)
		}
		const mib = 1 << 20
		t.Logf("direction=%d input=%.2f MiB first=%.2f all=%.2f ms alloc=%.2f live=%.2f private=%.2f peakWS=%.2f MiB",
			direction, float64(total)/mib, first.Seconds()*1000, elapsed.Seconds()*1000,
			float64(after.TotalAlloc-before.TotalAlloc)/mib, float64(after.HeapAlloc)/mib, float64(stats.PrivateUsage)/mib, float64(stats.PeakWorkingSetSize)/mib)
	}
}
