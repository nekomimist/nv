package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
)

// The viewer replaces the file during a save. Lock its name so all NV
// instances in the same Windows session serialize the entire update even
// when the file doesn't exist yet. No lock file is left in the user's folder.
func configMutex(path string) (windows.Handle, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	path, _, err = configWriteTarget(path)
	if err != nil {
		return 0, err
	}
	key := sha256.Sum256([]byte(strings.ToLower(path)))
	name, err := windows.UTF16PtrFromString(fmt.Sprintf("Local\\NV.Config.%x", key))
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return 0, fmt.Errorf("open settings lock: %w", err)
	}
	return h, nil
}

func withConfigLock(path string, write func() error) (err error) {
	h, err := configMutex(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(h)) }()
	// Mutex ownership belongs to the OS thread. Even if a writer exited
	// unexpectedly we can re-read and validate the complete file.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	event, err := windows.WaitForSingleObject(h, 1500)
	if err != nil {
		return fmt.Errorf("wait for settings lock: %w", err)
	}
	if event != windows.WAIT_OBJECT_0 && event != windows.WAIT_ABANDONED {
		return errors.New("another NV instance is saving settings, try again")
	}
	defer func() { err = errors.Join(err, windows.ReleaseMutex(h)) }()
	return write()
}
