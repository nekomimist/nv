package buildinfo

import (
	"runtime"
	"strings"
	"testing"
)

func TestDetails(t *testing.T) {
	oldVersion, oldBuilt, oldCommit := version, built, commit
	t.Cleanup(func() { version, built, commit = oldVersion, oldBuilt, oldCommit })
	platform := runtime.GOOS + "/" + runtime.GOARCH
	for _, tc := range []struct {
		value, date, revision, want string
	}{
		{"1.0.0\n", "", "", "nv version v1.0.0 (" + platform + ")"},
		{"1.2.3-rc.1+build.4", "2026-12-29", "abc1234", "nv version v1.2.3-rc.1+build.4 (" + platform + ", commit abc1234, built on 2026-12-29)"},
		{"1.2.3", "2026-12-29", "unknown", "nv version v1.2.3 (" + platform + ", built on 2026-12-29)"},
	} {
		version, built, commit = tc.value, tc.date, tc.revision
		if got := Details(); got != tc.want {
			t.Errorf("Details() = %q, want %q", got, tc.want)
		}
		if Version() != strings.TrimSpace(tc.value) || Label() != "v"+Version() {
			t.Errorf("unexpected version %q or label %q", Version(), Label())
		}
	}
}
