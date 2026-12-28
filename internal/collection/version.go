package collection

import "time"

// FileVersion identifies the input behind a page, including replacements
// with the same size and timestamp. Use Equal to compare snapshots.
type FileVersion struct {
	Size     int64
	modified time.Time
	id       fileID
}

func (v FileVersion) Equal(other FileVersion) bool {
	return v.Size == other.Size && v.modified.Equal(other.modified) && v.id.equal(other.id)
}

func (p ImagePath) Version() (FileVersion, error) {
	if p.ArchivePath != "" {
		return statSource(p.ArchivePath)
	}
	return statSource(p.Path)
}
