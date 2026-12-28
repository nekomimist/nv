// Package buildinfo provides the version shown by both NV frontends.
package buildinfo

import (
	_ "embed"
	"fmt"
	"runtime"
	"strings"
)

// Keep the version available to go build and go run without Make.
//
//go:embed VERSION
var version string

// Make supplies the build timestamp and source revision via -ldflags.
var built, commit string

func Version() string { return strings.TrimSpace(version) }

func Label() string { return "v" + Version() }

func Details() string {
	fields := []string{runtime.GOOS + "/" + runtime.GOARCH}
	if commit != "" && commit != "unknown" {
		fields = append(fields, "commit "+commit)
	}
	if built != "" {
		fields = append(fields, "built on "+built)
	}
	return fmt.Sprintf("nv version %s (%s)", Label(), strings.Join(fields, ", "))
}
