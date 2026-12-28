//go:build !windows || !cgo || !native_decode

package imgdecode

// BeginBatch is a no-op for codecs without an apartment lifetime.
func BeginBatch() func() { return func() {} }
