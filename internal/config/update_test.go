package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdatePreservesUnknownKeysAndConcurrentEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"future":9007199254740993,"mouse_settings":{"unknown":7},"keybindings":{"next":[]},"WINDOW_WIDTH":905}`), 0600); err != nil {
		t.Fatal(err)
	}
	base := Load(path).Config
	first, second := base, base
	first.MouseSettings.DragSensitivity = 2.0
	first.WindowWidth = 981
	second.MouseSettings.WheelInverted = true
	second.BookMode = true
	for _, cfg := range []Config{first, second} {
		if err := Update(path, base, cfg); err != nil {
			t.Fatal(err)
		}
	}
	got := Load(path).Config
	if !got.BookMode || !got.MouseSettings.WheelInverted || got.MouseSettings.DragSensitivity != 2 || got.WindowWidth != 981 {
		t.Fatalf("changes lost: %+v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "9007199254740993") || !strings.Contains(string(raw), `"unknown": 7`) || strings.Contains(string(raw), "previous") || strings.Contains(string(raw), "window_width") {
		t.Fatalf("unexpected rewrite (%v): %s", err, raw)
	}
	second.WindowWidth = 1011
	if err := Update(path, base, second); err == nil {
		t.Fatal("missed conflict")
	}
	if after, _ := os.ReadFile(path); string(after) != string(raw) {
		t.Fatal("rewrote conflicting file")
	}
}

func TestUpdateSparseAndBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	base := Defaults()
	if err := Update(path, base, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unnecessary creation")
	}
	c := base
	c.Fullscreen = true
	if err := Update(path, base, c); err != nil {
		t.Fatal(err)
	}
	if got := Load(path); got.Status != "OK" || !got.Config.Fullscreen {
		t.Fatal(got)
	}
	for _, raw := range []string{"{", `{"book_mode":7}`, "null"} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Update(path, base, c); err == nil {
			t.Fatal("overwrote invalid file")
		}
		if after, _ := os.ReadFile(path); string(after) != raw {
			t.Fatal("changed broken config")
		}
	}
}

func TestFirstSaveRespectsAnInterveningCreation(t *testing.T) {
	dir := t.TempDir()
	base := Defaults()
	path := filepath.Join(dir, "fresh.json")
	if err := UpdateOrCreate(path, base, base); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"keybindings"`) {
		t.Fatalf("missing initial template: %s %v", data, err)
	}
	path = filepath.Join(dir, "shared.json")
	if err := os.WriteFile(path, []byte(`{"future":7,"cache_size":13}`), 0600); err != nil {
		t.Fatal(err)
	}
	next := base
	next.MouseSettings.DragThreshold = 6
	if err := UpdateOrCreate(path, base, next); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"future": 7`) || strings.Contains(string(data), `"keybindings"`) {
		t.Fatalf("unexpected replacement: %s %v", data, err)
	}
	if got := Load(path).Config; got.CacheSize != 13 || got.MouseSettings.DragThreshold != 6 {
		t.Fatal(got)
	}
}
