package collection

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode"
)

// archiveEntry describes one entry inside an archive, in physical
// (on-disk) order.
type archiveEntry struct {
	Name  string
	IsDir bool
}

// errArchivePositionPassed is returned by a forward-only archiveHandle
// (currently only the rar implementation) when the requested entry lies
// at or before the last entry whose data was already consumed. Callers
// (ArchiveCache) should close the handle, reopen the archive, and
// retry once.
var errArchivePositionPassed = errors.New("archive: entry position already passed")

// archiveHandle is a minimal read abstraction over ZIP/RAR/7z archives.
// Implementations may optimize monotonically increasing ReadEntry access
// (matching the order returned by Entries); random access must still work
// correctly, just without the speedup — the rar implementation instead
// reports errArchivePositionPassed so the caller can reopen and retry.
type archiveHandle interface {
	Version() FileVersion
	// EntryCount is zero when unknown. Entries walks the directory in order.
	EntryCount() int
	Entries(yield func(archiveEntry) bool)
	// ReadEntry may reuse dst for the decompressed entry. A positive
	// limit caps its size. Pass nil for independently owned bytes.
	ReadEntry(path ImagePath, limit int64, dst []byte) ([]byte, error)
	Close() error
}

type archiveFile struct {
	file    *os.File
	version FileVersion
}

func (a archiveFile) Version() FileVersion { return a.version }

func (a archiveFile) Close() error {
	archiveCloseCount.Add(1)
	return a.file.Close()
}

// archiveOpenCount counts calls to openArchiveHandle, and archiveCloseCount
// counts completed archiveHandle.Close calls. Both exist purely as test
// seams for verifying that ArchiveCache avoids redundant reopens and
// that evicted/stale handles actually get closed.
var (
	archiveOpenCount  atomic.Int64
	archiveCloseCount atomic.Int64
)

// openArchiveHandle opens archivePath and returns an archiveHandle
// implementation chosen by file extension, matching the formats
// recognized by isArchiveExt.
func openArchiveHandle(archivePath string) (archiveHandle, error) {
	archiveOpenCount.Add(1)

	src, err := openArchiveFile(archivePath)
	if err != nil {
		return nil, err
	}
	var handle archiveHandle
	switch strings.ToLower(filepath.Ext(archivePath)) {
	case ".zip":
		handle, err = newZipArchiveHandle(src)
	case ".rar":
		handle, err = newRarArchiveHandle(src)
	case ".7z":
		handle, err = newSevenZipArchiveHandle(src)
	default:
		err = fmt.Errorf("unsupported archive format: %s", filepath.Ext(archivePath))
	}
	if err != nil {
		_ = src.file.Close()
	}
	return handle, err
}

// The directory already holds an ordered slice. Collected paths can
// address it directly, even when two members have the same name. Confirm
// the name before using a position from a possibly older listing.
func member[T any](files []*T, path ImagePath, name func(*T) string) (*T, int) {
	if n := path.EntryNumber; n != 0 {
		if n > 0 && n <= len(files) && name(files[n-1]) == path.EntryPath {
			return files[n-1], n
		}
		return nil, 0
	}
	for i, f := range files {
		if name(f) == path.EntryPath {
			return f, i + 1
		}
	}
	return nil, 0
}

func (a archiveFile) missing(path ImagePath) error {
	return fmt.Errorf("entry %s not found in %s", path.EntryPath, a.file.Name())
}

type zipArchiveHandle struct {
	archiveFile
	files []*zip.File
}

func newZipArchiveHandle(src archiveFile) (archiveHandle, error) {
	r, err := zip.NewReader(src.file, src.version.Size)
	if err != nil {
		return nil, err
	}
	return &zipArchiveHandle{src, r.File}, nil
}

func (h *zipArchiveHandle) EntryCount() int { return len(h.files) }

func (h *zipArchiveHandle) Entries(yield func(archiveEntry) bool) {
	for _, f := range h.files {
		if !yield(archiveEntry{Name: f.Name, IsDir: f.FileInfo().IsDir()}) {
			return
		}
	}
}

func (h *zipArchiveHandle) entry(path ImagePath) *zip.File {
	f, _ := member(h.files, path, func(f *zip.File) string { return f.Name })
	return f
}

func (h *zipArchiveHandle) ReadEntry(path ImagePath, limit int64, dst []byte) ([]byte, error) {
	f := h.entry(path)
	if f == nil {
		return nil, h.missing(path)
	}
	return h.readZIPFile(f, limit, dst)
}

func (h *zipArchiveHandle) readZIPFile(f *zip.File, limit int64, dst []byte) ([]byte, error) {
	if err := checkInputSize(f.UncompressedSize64, limit); err != nil {
		return nil, err
	}
	if data, err := h.readNativeZIP(f, dst); data != nil || err != nil {
		return data, err
	}
	return readStandardZIP(f, dst)
}

func readStandardZIP(f *zip.File, dst []byte) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	return readAndCloseEntry(rc, f.UncompressedSize64, dst)
}

// Each sevenzip.File retains its reader and its decompressed-stream pool.
type sevenZipArchiveHandle struct {
	archiveFile
	files  []*sevenzip.File
	cursor int // last nonempty member in an unfinished stream, one-based
}

func newSevenZipArchiveHandle(src archiveFile) (archiveHandle, error) {
	r, err := sevenzip.NewReader(src.file, src.version.Size)
	if err != nil {
		return nil, err
	}
	return &sevenZipArchiveHandle{archiveFile: src, files: r.File}, nil
}

func (h *sevenZipArchiveHandle) EntryCount() int { return len(h.files) }

func (h *sevenZipArchiveHandle) Entries(yield func(archiveEntry) bool) {
	for _, f := range h.files {
		if !yield(archiveEntry{Name: f.Name, IsDir: f.FileInfo().IsDir()}) {
			return
		}
	}
}

func (h *sevenZipArchiveHandle) entry(path ImagePath) (*sevenzip.File, int) {
	return member(h.files, path, func(f *sevenzip.File) string { return f.Name })
}

func (h *sevenZipArchiveHandle) ReadEntry(path ImagePath, limit int64, dst []byte) ([]byte, error) {
	f, n := h.entry(path)
	if f == nil {
		return nil, h.missing(path)
	}
	if err := checkInputSize(f.UncompressedSize, limit); err != nil {
		return nil, err
	}
	// sevenzip keeps up to NumCPU decompressor dictionaries per solid
	// stream. One reader per worker needs at most one forward cursor.
	// Drop an unusable pool by rebuilding the directory on the same file.
	if h.cursor < 0 || h.cursor > 0 && (n <= h.cursor || f.Stream != h.files[h.cursor-1].Stream) {
		r, err := sevenzip.NewReader(h.file, h.version.Size)
		if err != nil {
			return nil, err
		}
		h.files, h.cursor = r.File, 0
		f, n = h.entry(path)
		if f == nil {
			return nil, h.missing(path)
		}
		if err := checkInputSize(f.UncompressedSize, limit); err != nil {
			return nil, err
		}
	}
	rc, err := f.Open()
	if err != nil {
		h.cursor = -1
		return nil, err
	}
	data, err := readAndCloseEntry(rc, f.UncompressedSize, dst)
	if err != nil {
		h.cursor = -1
	} else if f.UncompressedSize > 0 {
		// Closing the last member of a stream releases its decoder.
		// Empty members and directories do not advance it.
		h.cursor = 0
		for _, next := range h.files[n:] {
			if next.UncompressedSize != 0 {
				if f.Stream == next.Stream {
					h.cursor = n
				}
				break
			}
		}
	}
	return data, err
}

// A RAR cursor can advance only. For a numbered page, the current position
// alone tells us whether to reopen, even in a solid archive. Only callers
// without a listing need to track names that the cursor passed.
type rarArchiveHandle struct {
	archiveFile
	r    *rardecode.Reader
	pos  int
	seen map[string]bool
}

func newRarArchiveHandle(src archiveFile) (archiveHandle, error) {
	r, err := rardecode.NewReader(src.file, "")
	if err != nil {
		return nil, err
	}
	return &rarArchiveHandle{archiveFile: src, r: r}, nil
}

func (h *rarArchiveHandle) EntryCount() int { return 0 }

// Enumeration uses a short-lived handle, separate from the reading cursor.
func (h *rarArchiveHandle) Entries(yield func(archiveEntry) bool) {
	for {
		header, err := h.r.Next()
		if err != nil {
			return
		}
		h.pos++
		if !yield(archiveEntry{Name: header.Name, IsDir: header.IsDir}) {
			return
		}
	}
}

func (h *rarArchiveHandle) ReadEntry(path ImagePath, limit int64, dst []byte) ([]byte, error) {
	return h.readWithEarlier(path, limit, dst, nil)
}

func (h *rarArchiveHandle) readWithEarlier(path ImagePath, limit int64, dst []byte, earlier *earlierPages) ([]byte, error) {
	if path.EntryNumber == 0 {
		if h.seen[path.EntryPath] || h.pos > 0 && h.seen == nil {
			return nil, errArchivePositionPassed
		}
		if h.seen == nil {
			h.seen = make(map[string]bool)
		}
	} else if path.EntryNumber <= h.pos {
		return nil, errArchivePositionPassed
	}

	for {
		header, err := h.r.Next()
		if err != nil {
			if err == io.EOF {
				return nil, h.missing(path)
			}
			return nil, err
		}
		// A rejected or corrupt entry still advances the cursor.
		h.pos++
		if h.seen != nil {
			h.seen[header.Name] = true
		}
		if path.EntryNumber != 0 && path.EntryNumber != h.pos {
			// Next would otherwise decode these solid members to io.Discard.
			if earlier != nil && !header.IsDir && !header.UnKnownSize && header.UnPackedSize > 0 &&
				earlier.accept(path.EntryNumber-h.pos, header.Name, uint64(header.UnPackedSize), limit) {
				if data, err := readSizedEntry(h.r, uint64(header.UnPackedSize), nil); err == nil {
					earlier.add(h.pos, header.Name, data)
				}
			}
			continue
		}
		if header.Name != path.EntryPath {
			if path.EntryNumber != 0 {
				return nil, h.missing(path)
			}
			continue
		}
		if header.UnKnownSize || header.UnPackedSize < 0 {
			return readStream(h.r, limit)
		}
		size := uint64(header.UnPackedSize)
		if err := checkInputSize(size, limit); err != nil {
			return nil, err
		}
		return readSizedEntry(h.r, size, dst)
	}
}

const maxPreallocate = 64 << 20

var ErrInputTooLarge = errors.New("encoded image exceeds input limit")

func checkInputSize(size uint64, limit int64) error {
	if limit > 0 && size > uint64(limit) {
		return fmt.Errorf("%w: %d bytes (limit %d)", ErrInputTooLarge, size, limit)
	}
	return nil
}

// Unknown-size RAR entries need a streaming bound. Read one extra byte
// to distinguish a valid exact fit from an input truncated by the limit.
func readStream(r io.Reader, limit int64) ([]byte, error) {
	if limit > 0 && limit < math.MaxInt64 {
		r = io.LimitReader(r, limit+1)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if err := checkInputSize(uint64(len(b)), limit); err != nil {
		return nil, err
	}
	return b, nil
}

// ZIP and 7z readers can fail when finishing a stream. Preserve any
// earlier read error and only publish the bytes after a clean close.
func readAndCloseEntry(r io.ReadCloser, size uint64, dst []byte) ([]byte, error) {
	data, err := readSizedEntry(r, size, dst)
	if closeErr := r.Close(); err == nil && closeErr != nil {
		return nil, fmt.Errorf("close archive entry: %w", closeErr)
	}
	return data, err
}

// readSizedEntry avoids ReadAll's final copy on typical images. Limit
// speculative allocation from untrusted metadata. Oversized entries keep
// the streaming growth behavior of the original reader.
func readSizedEntry(r io.Reader, size uint64, dst []byte) ([]byte, error) {
	if size > maxPreallocate {
		if size > math.MaxInt {
			return nil, ErrInputTooLarge
		}
		data, err := readStream(r, int64(size))
		if err != nil {
			return nil, err
		}
		if uint64(len(data)) != size {
			return nil, io.ErrUnexpectedEOF
		}
		return data, nil
	}
	return readExact(r, size, dst)
}

// Previous contents are disposable. A small amount of headroom on growth
// avoids allocating a whole new buffer for each slightly larger photo.
// First reads, owned results and oversized inputs use the exact request.
func inputStorage(buf []byte, size int) []byte {
	if size <= cap(buf) {
		return buf[:size]
	}
	capacity := size
	if cap(buf) > 0 && size <= maxBufferedInput {
		capacity = max(size, min(maxBufferedInput, cap(buf)+cap(buf)/8))
	}
	return make([]byte, size, capacity)
}

func readExact(r io.Reader, size uint64, buf []byte) ([]byte, error) {
	if size > math.MaxInt {
		return nil, ErrInputTooLarge
	}
	buf = inputStorage(buf, int(size))
	// ReadFull can suppress an error returned alongside the final bytes.
	// Preserve that error, and always let the archive reader validate EOF.
	off := 0
	var extra [1]byte
	for {
		dst := buf[off:]
		if len(dst) == 0 {
			dst = extra[:]
		}
		n, err := r.Read(dst)
		off += n
		if err != nil && err != io.EOF {
			return nil, err
		}
		if off > len(buf) {
			return nil, fmt.Errorf("entry exceeds declared size %d", size)
		}
		if err == io.EOF {
			if off != len(buf) {
				return nil, io.ErrUnexpectedEOF
			}
			return buf, nil
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
}
