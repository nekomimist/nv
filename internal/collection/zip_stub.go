//go:build !cgo || !native_decode || (!windows && !linux)

package collection

import "archive/zip"

func (*zipArchiveHandle) readNativeZIP(*zip.File, []byte) ([]byte, error) {
	return nil, nil
}
