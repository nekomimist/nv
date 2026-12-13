package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func loadJSON(t *testing.T, raw string) Result {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadErrorsAreIsolated(t *testing.T) {
	for _, raw := range []string{
		`{"keybindings":{"next":["KeyU"]},"font_size":"big"}`,
		`{"mousebindings":{"next":[]}, "book_mode":42}`,
		`null`,
	} {
		r := loadJSON(t, raw)
		if !r.HasError || !reflect.DeepEqual(r.Config, Defaults()) {
			t.Fatalf("%s: %+v", raw, r)
		}
	}
	if got := Load(t.TempDir()); !got.HasError {
		t.Fatal("reading a directory should be an error")
	}
}

func TestLoadPartialConfig(t *testing.T) {
	r := loadJSON(t, `{"book_mode":true,"keybindings":{"next":[],"previous":["Alt+KeyY"]},"mousebindings":null,"mouse_settings":{"wheel_inverted":true}}`)
	c := r.Config
	if r.Status != "OK" || !c.BookMode || len(c.Keybindings["next"]) != 0 || !reflect.DeepEqual(c.Keybindings["previous"], []string{"Alt+KeyY"}) ||
		len(c.Keybindings["help"]) == 0 || len(c.Mousebindings["next"]) == 0 || !c.MouseSettings.WheelInverted || !c.MouseSettings.EnableMouse {
		t.Fatalf("partial config: %+v", r)
	}
	updated := Validated(c)
	updated.Config.Keybindings["previous"][0] = "KeyX"
	if c.Keybindings["previous"][0] != "Alt+KeyY" {
		t.Fatal("bindings shared between configurations")
	}
}

func TestLoadInvalidCategoryAndRanges(t *testing.T) {
	r := loadJSON(t, `{"font_size":500,"aspect_ratio_threshold":5,"keybindings":{"next":["keyX"]},"mousebindings":{"next":["Back"]},"mouse_settings":{"drag_sensitivity":700}}`)
	c := r.Config
	if r.Status != "Warning" || !reflect.DeepEqual(c.Keybindings, Defaults().Keybindings) || c.Mousebindings["next"][0] != "Back" {
		t.Fatalf("bad fallback: %+v", r)
	}
	if c.FontSize != FontSizeBound.Max || c.AspectRatioThreshold != AspectRatioThresholdBound.Max || c.MouseSettings.DragSensitivity != SensitivityBound.Max {
		t.Fatalf("out of range: %+v", c)
	}
}

func TestPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", filepath.Join(dir, "windows"))
	if got := Path(); got != filepath.Join(dir, "nekomimist", "nv", "config.json") {
		t.Fatal(got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if got := Path(); got != filepath.Join(dir, "windows", "nekomimist", "nv", "config.json") {
		t.Fatal(got)
	}
}

func TestExplicitGesturesTakePriority(t *testing.T) {
	r := loadJSON(t, `{"keybindings":{"next":["ArrowRight"],"previous":[]},"mousebindings":{"previous":["LeftClick"]}}`)
	if r.Status != "OK" || len(r.Config.Keybindings["pan_right"]) != 0 || len(r.Config.Keybindings["previous"]) != 0 ||
		!reflect.DeepEqual(r.Config.Mousebindings["next"], []string{"WheelDown"}) || len(r.Overrides.Keys) != 2 || len(r.Overrides.Mouse) != 1 {
		t.Fatalf("bad override: %+v", r)
	}
	bad := loadJSON(t, `{"keybindings":{"next":["ArrowRight"],"previous":["ArrowRight"]},"mousebindings":{"next":[]}}`)
	if bad.Status != "Warning" || bad.Overrides.Keys != nil || len(bad.Overrides.Mouse) != 1 {
		t.Fatalf("accepted explicit conflict: %+v", bad)
	}
}
