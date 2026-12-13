//go:build !windows

package config

import "sync"

// The Unix frontend normally has one process per configuration.
// Serialize overlapping updates from callers in that process.
var writes sync.Mutex

func withConfigLock(_ string, write func() error) error {
	writes.Lock()
	defer writes.Unlock()
	return write()
}
