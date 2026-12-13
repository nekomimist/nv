// Package testio contains I/O checks shared by tests and benchmarks.
package testio

import (
	"io"
	"testing"
)

// Close reports cleanup errors without interrupting other deferred work.
func Close(t testing.TB, c io.Closer) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Errorf("close %T: %v", c, err)
	}
}
