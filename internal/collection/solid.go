package collection

import "bytes"

// When going backwards through a solid stream, the decoder has to scan
// its prefix again. Keep a few of the encoded images it would discard.
// This never schedules work beyond the requested entry.
const maxEarlierPages = 8

type earlierPage struct {
	number int
	name   string
	data   []byte
}

// All entries belong to the same archive and file version as b.path.
func (b *inputBuffer) lookup(path ImagePath) ([]byte, bool) {
	if path == b.path {
		return b.data, true
	}
	for _, p := range b.earlier {
		if p.number == path.EntryNumber && p.name == path.EntryPath {
			return p.data, true
		}
	}
	return nil, false
}

type earlierPages struct {
	pages []earlierPage
	free  int
}

func (p *earlierPages) accept(distance int, name string, size uint64, limit int64) bool {
	// Leave room for closer members before taking a large, distant one.
	return distance > 0 && distance <= maxEarlierPages && size > 0 &&
		size <= uint64(p.free/distance) && (limit <= 0 || size <= uint64(limit)) && IsImage(name)
}

func (p *earlierPages) add(number int, name string, data []byte) {
	if cap(data) > p.free {
		return
	}
	p.free -= cap(data)
	p.pages = append(p.pages, earlierPage{number, name, data})
}

// The requested entry may have grown the worker's primary buffer.
func (p *earlierPages) fit(available int) []earlierPage {
	for i := len(p.pages) - 1; i >= 0; i-- {
		available -= cap(p.pages[i].data)
		if available < 0 {
			clear(p.pages[:i+1])
			return p.pages[i+1:]
		}
	}
	return p.pages
}

func (h *sevenZipArchiveHandle) readEarlier(path ImagePath, limit int64, earlier *earlierPages) {
	target, n := h.entry(path)
	if target == nil || target.UncompressedSize == 0 || checkInputSize(target.UncompressedSize, limit) != nil {
		return
	}
	if h.cursor > 0 && h.cursor < n && h.files[h.cursor-1].Stream == target.Stream {
		return // already have a better forward position
	}
	for i := max(1, n-maxEarlierPages); i < n && i <= len(h.files); i++ {
		f := h.files[i-1]
		if f.Stream != target.Stream || !earlier.accept(n-i, f.Name, f.UncompressedSize, limit) || f.FileInfo().IsDir() {
			continue
		}
		data, err := h.ReadEntry(ImagePath{EntryPath: f.Name, EntryNumber: i}, limit, nil)
		if err != nil {
			return // the requested page still gets its own read
		}
		earlier.add(i, f.Name, data)
	}
}

// rardecode does not export the solid flag. Probe only the short main
// headers of ordinary, single-volume archives, without moving the reader.
// Unknown layouts just skip the optimization. rardecode still validates
// the archive and every page we retain.
func (h *rarArchiveHandle) solidHint() bool {
	var head [64]byte
	n, _ := h.file.ReadAt(head[:], 0)
	return rarSolid(head[:n])
}

func rarSolid(b []byte) bool {
	if len(b) < 14 || !bytes.HasPrefix(b, []byte("Rar!\x1a\x07")) {
		return false
	}
	switch b[6] {
	case 0: // RAR 1.5–4.x main header, solid and not multi-volume
		return len(b) >= 20 && b[9] == 0x73 && b[10]&0x09 == 0x08
	case 1: // RAR 5, only single-byte integers in the main header
		if b[7] != 0 || b[12] < 3 || b[12] >= 128 || int(b[12]) > len(b)-13 || b[13] != 1 {
			return false
		}
		body := b[14 : 13+int(b[12])]
		if body[0]&^0x05 != 0 { // allow extra area and skip-if-unknown
			return false
		}
		if body[0]&1 != 0 {
			if int(body[1]) > len(body)-3 {
				return false
			}
			body = body[1:]
		}
		return body[1]&0x85 == 0x04 // solid, no volume or continuation bit
	}
	return false
}
