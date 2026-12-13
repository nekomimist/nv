package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSettingsLockAcrossProcesses(t *testing.T) {
	const child = "NV_TEST_SETTINGS_LOCK"
	if os.Getenv(child) == "child" {
		// The parent locked the full lower-case name before the file existed.
		h, err := configMutex("SETTINGS.json")
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := windows.CloseHandle(h); err != nil {
				t.Error(err)
			}
		}()
		if result, err := windows.WaitForSingleObject(h, 0); err != nil || result != uint32(windows.WAIT_TIMEOUT) {
			t.Fatalf("parent lock not detected: %d, %v", result, err)
		}
		return
	}
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	err = withConfigLock(filepath.Join(dir, "settings.json"), func() error {
		cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestSettingsLockAcrossProcesses$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), child+"=child")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Log(string(out))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
