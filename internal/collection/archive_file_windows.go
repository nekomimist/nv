package collection

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type fileID struct{ volume, high, low uint32 }

func (id fileID) equal(other fileID) bool { return id == other }

// Allow Explorer to move a book during the entire reading session.
func sourceHandle(path string, access uint32) (windows.Handle, error) {
	name := path
	if len(path) >= 248 && !strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(path, `\\.\`) {
		var err error
		name, err = filepath.Abs(path)
		if err != nil {
			return windows.InvalidHandle, err
		}
		if strings.HasPrefix(name, `\\`) {
			name = `\\?\UNC\` + name[2:]
		} else {
			name = `\\?\` + name
		}
	}
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	h, err := windows.CreateFile(p, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return windows.InvalidHandle, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return h, nil
}

func sourceVersion(path string, h windows.Handle) (FileVersion, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return FileVersion{}, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return FileVersion{
		Size:     int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		modified: time.Unix(0, info.LastWriteTime.Nanoseconds()),
		id:       fileID{info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow},
	}, nil
}

func openArchiveFile(path string) (archiveFile, error) {
	h, err := sourceHandle(path, windows.GENERIC_READ)
	if err != nil {
		return archiveFile{}, err
	}
	v, err := sourceVersion(path, h)
	if err != nil {
		_ = windows.CloseHandle(h)
		return archiveFile{}, err
	}
	return archiveFile{file: os.NewFile(uintptr(h), path), version: v}, nil
}

func statSource(path string) (FileVersion, error) {
	// A metadata-only handle avoids reopening the archive for data access
	// and captures the file ID before this path can refer to a new file.
	h, err := sourceHandle(path, 0)
	if err != nil {
		return FileVersion{}, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return sourceVersion(path, h)
}
