//go:build !windows

package collection

import "os"

type fileID struct{ info os.FileInfo }

func (id fileID) equal(other fileID) bool {
	if id.info == nil || other.info == nil {
		return id.info == nil && other.info == nil
	}
	return os.SameFile(id.info, other.info)
}

func sourceVersion(info os.FileInfo, err error) (FileVersion, error) {
	if err != nil {
		return FileVersion{}, err
	}
	return FileVersion{Size: info.Size(), modified: info.ModTime(), id: fileID{info}}, nil
}

func openArchiveFile(path string) (archiveFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return archiveFile{}, err
	}
	v, err := sourceVersion(f.Stat())
	if err != nil {
		_ = f.Close()
		return archiveFile{}, err
	}
	return archiveFile{file: f, version: v}, nil
}

func statSource(path string) (FileVersion, error) { return sourceVersion(os.Stat(path)) }
