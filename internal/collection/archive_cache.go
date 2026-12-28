package collection

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"weak"

	"github.com/hashicorp/golang-lru/v2/simplelru"
)

// maxCachedArchiveHandles bounds how many archive files can be kept open
// at once. Archive image loads are rarely interleaved across more than a
// couple of archives at a time (current archive plus maybe one being
// preloaded across a boundary), so a small bound keeps file-descriptor and
// memory use predictable.
const maxCachedArchiveHandles = 3

// ArchiveCache is a small bounded cache of open archiveHandles,
// keyed by archive path. It exists to avoid the O(n^2) cost of reopening
// (and, for solid RAR/7z archives, re-decompressing entries 0..k-1) an
// archive on every single entry read during a read-through.
//
// Ownership: ArchiveCache is NOT safe for concurrent use and takes
// no locks of its own. Each image worker owns one cache and closes it on exit.
type ArchiveCache struct {
	lru   *simplelru.LRU[string, archiveHandle]
	input inputBuffer
}

// Maximum strongly held input per worker, including a second buffer for
// a spread and any preceding members of a solid archive.
const maxBufferedInput = 8 << 20

type inputBuffer struct {
	data    []byte
	spare   []byte
	extra   weak.Pointer[[]byte]
	path    ImagePath
	version FileVersion
	earlier []earlierPage
}

// Invalidate the old contents before any read, including a short one.
// A nil buffer requests independently owned bytes.
func (b *inputBuffer) take() []byte {
	if b == nil {
		return nil
	}
	b.path = ImagePath{}
	b.version = FileVersion{}
	b.earlier = nil
	if b.data == nil {
		if p := b.extra.Value(); p != nil {
			b.extra = weak.Pointer[[]byte]{}
			return *p
		}
	}
	return b.data
}

func (b *inputBuffer) keep(data []byte, path ImagePath, version FileVersion) []byte {
	if b != nil && cap(data) <= maxBufferedInput {
		b.data, b.path, b.version = data, path, version
		if cap(b.spare) > maxBufferedInput-cap(data) {
			// A pair can exceed the budget even when each page fits.
			// Let GC reclaim the older buffer on its next cycle. Keep
			// its capacity usable until then, never its previous content.
			spare := b.spare
			b.extra = weak.Make(&spare)
			b.spare = nil
		}
	}
	// The spare capacity may contain compressed input or a previous page.
	return data[:len(data):len(data)]
}

func NewArchiveCache() *ArchiveCache {
	l, err := simplelru.NewLRU(maxCachedArchiveHandles, func(_ string, h archiveHandle) { _ = h.Close() })
	if err != nil {
		// maxCachedArchiveHandles is a positive constant; NewLRU only
		// errors when size <= 0, so this is unreachable in practice.
		panic(fmt.Sprintf("archive handle cache: %v", err))
	}
	return &ArchiveCache{lru: l}
}

// ReadEntry retains the unrestricted entry API for the regular viewer.
func (c *ArchiveCache) ReadEntry(archivePath, entryName string) ([]byte, error) {
	return c.ReadImage(ImagePath{ArchivePath: archivePath, EntryPath: entryName}, 0)
}

// BorrowAhead restricts BorrowImage to files and ZIP entries within
// the limit both before and after decompression.
func (c *ArchiveCache) BorrowAhead(path ImagePath, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("invalid read-ahead limit %d", limit)
	}
	if path.ArchivePath != "" && !strings.EqualFold(filepath.Ext(path.ArchivePath), ".zip") {
		return nil, errors.New("archive ineligible for read-ahead")
	}
	return c.readImage(path, limit, true, &c.input)
}

// ReadImage reads the encoded image, bounding the unpacked size of a
// single archive entry independently of the size of the entire archive.
// Zero means no explicit limit. Each worker owns a separate cache.
func (c *ArchiveCache) ReadImage(path ImagePath, limit int64) ([]byte, error) {
	return c.readImage(path, limit, false, nil)
}

// BorrowImage returns read-only input valid until the next borrow or
// CloseAll on this worker. The decoder must finish before either call.
func (c *ArchiveCache) BorrowImage(path ImagePath, limit int64) ([]byte, error) {
	return c.readImage(path, limit, false, &c.input)
}

// PreserveInput extends the lifetime of the last borrow through one
// additional borrow on the same worker. Call it once between the two
// reads. The next read uses separate storage, including on failure.
func (c *ArchiveCache) PreserveInput() {
	c.input = inputBuffer{data: c.input.spare, spare: c.input.data, extra: c.input.extra}
}

func (c *ArchiveCache) readImage(path ImagePath, limit int64, ahead bool, input *inputBuffer) ([]byte, error) {
	if path.ArchivePath == "" {
		f, err := os.Open(path.Path)
		if err != nil {
			return nil, err
		}
		defer closeInput(f)
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() < 0 {
			return nil, fmt.Errorf("%s is not a regular file", path.Path)
		}
		size := uint64(info.Size())
		if err := checkInputSize(size, limit); err != nil {
			return nil, err
		}
		// Filesystem size comes from the open file, unlike archive metadata.
		data, err := readExact(f, size, input.take())
		if err != nil {
			return nil, err
		}
		// Regular files are always reread into the worker's buffer.
		return input.keep(data, ImagePath{}, FileVersion{}), nil
	}
	cached, err := c.handleFor(path)
	if err != nil {
		return nil, err
	}
	if ahead {
		h, ok := cached.(*zipArchiveHandle)
		if !ok {
			return nil, errors.New("archive does not support random reads")
		}
		entry := h.entry(path)
		if entry == nil || entry.CompressedSize64 > uint64(limit) {
			return nil, errors.New("entry ineligible for read-ahead")
		}
		data, err := h.readZIPFile(entry, limit, input.take())
		if err != nil {
			return nil, err
		}
		return input.keep(data, path, cached.Version()), nil
	}
	var earlier earlierPages
	if input != nil && input.path.ArchivePath == path.ArchivePath && input.version.Equal(cached.Version()) {
		if data, ok := input.lookup(path); ok {
			if err := checkInputSize(uint64(len(data)), limit); err != nil {
				return nil, err
			}
			return data[:len(data):len(data)], nil
		}
		// The last actual read may be several hits behind the current page.
		if jump := input.path.EntryNumber - path.EntryNumber; path.EntryNumber > 1 && jump > 0 && jump <= maxEarlierPages+1 {
			earlier.free = maxBufferedInput - cap(input.data) - cap(input.spare)
		}
	}
	dst := input.take()
	if h, ok := cached.(*sevenZipArchiveHandle); ok && earlier.free > 0 {
		h.readEarlier(path, limit, &earlier)
	}
	data, err := cached.ReadEntry(path, limit, dst)
	if errors.Is(err, errArchivePositionPassed) {
		c.lru.Remove(path.ArchivePath)
		cached, err = c.open(path.ArchivePath)
		if err != nil {
			return nil, err
		}
		if h, ok := cached.(*rarArchiveHandle); ok && earlier.free > 0 && h.solidHint() {
			data, err = h.readWithEarlier(path, limit, dst, &earlier)
		} else {
			data, err = cached.ReadEntry(path, limit, dst)
		}
	}
	if err != nil {
		return nil, err
	}
	result := input.keep(data, path, cached.Version())
	if len(earlier.pages) > 0 && cap(data) <= maxBufferedInput {
		input.earlier = earlier.fit(maxBufferedInput - cap(input.data) - cap(input.spare))
	}
	return result, nil
}

// Compare with the original handle's snapshot. A renamed book can have
// the same size and timestamp as the file now occupying its path.
func (c *ArchiveCache) handleFor(path ImagePath) (archiveHandle, error) {
	if cached, ok := c.lru.Get(path.ArchivePath); ok {
		version, err := path.Version()
		if err != nil {
			c.lru.Remove(path.ArchivePath)
			return nil, err
		}
		if cached.Version().Equal(version) {
			return cached, nil
		}
		c.lru.Remove(path.ArchivePath)
	}
	return c.open(path.ArchivePath)
}

func (c *ArchiveCache) open(archivePath string) (archiveHandle, error) {
	handle, err := openArchiveHandle(archivePath)
	if err != nil {
		return nil, err
	}
	c.lru.Add(archivePath, handle)
	return handle, nil
}

// CloseAll closes and purges every cached handle. Call this when the
// owning goroutine (asyncLoadWorker) exits so file handles are released
// promptly instead of waiting for GC.
func (c *ArchiveCache) CloseAll() {
	c.lru.Purge()
	c.input = inputBuffer{}
}
