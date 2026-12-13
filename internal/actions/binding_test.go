package actions

import "testing"

func TestPureKeybindingConflictDetection(t *testing.T) {
	tests := []struct {
		name        string
		keybindings map[string][]string
		expectError bool
	}{
		{
			name: "no conflicts",
			keybindings: map[string][]string{
				"exit":     {"Escape"},
				"help":     {"Shift+Slash"},
				"next":     {"Space"},
				"previous": {"Backspace"},
			},
			expectError: false,
		},
		{
			name: "direct key conflict",
			keybindings: map[string][]string{
				"exit": {"Escape"},
				"help": {"Escape"},
			},
			expectError: true,
		},
		{
			name: "modifier key conflict",
			keybindings: map[string][]string{
				"exit": {"Shift+KeyA"},
				"help": {"Shift+KeyA"},
			},
			expectError: true,
		},
		{
			name: "multiple keys one conflict",
			keybindings: map[string][]string{
				"exit": {"Escape", "KeyQ"},
				"help": {"Shift+Slash", "KeyQ"},
			},
			expectError: true,
		},
		{
			name: "valid modifier combinations",
			keybindings: map[string][]string{
				"action1": {"KeyA"},
				"action2": {"Shift+KeyA"},
				"action3": {"Ctrl+KeyA"},
				"action4": {"Alt+KeyA"},
			},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateKeys(tt.keybindings)
			if tt.expectError && err == nil {
				t.Error("Expected validation error, but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no validation error, but got: %v", err)
			}
		})
	}
}

func TestPureMousebindingConflictDetection(t *testing.T) {
	tests := []struct {
		name          string
		mousebindings map[string][]string
		expectError   bool
	}{
		{
			name: "no conflicts",
			mousebindings: map[string][]string{
				"next":     {"LeftClick"},
				"previous": {"RightClick"},
				"help":     {"Alt+RightClick"},
			},
			expectError: false,
		},
		{
			name: "direct mouse action conflict",
			mousebindings: map[string][]string{
				"next": {"LeftClick"},
				"help": {"LeftClick"},
			},
			expectError: true,
		},
		{
			name: "wheel action conflict",
			mousebindings: map[string][]string{
				"next":     {"WheelDown"},
				"previous": {"WheelDown"},
			},
			expectError: true,
		},
		{
			name: "modifier mouse conflict",
			mousebindings: map[string][]string{
				"action1": {"Shift+LeftClick"},
				"action2": {"Shift+LeftClick"},
			},
			expectError: true,
		},
		{
			name: "valid modifier combinations",
			mousebindings: map[string][]string{
				"action1": {"LeftClick"},
				"action2": {"Shift+LeftClick"},
				"action3": {"Ctrl+LeftClick"},
				"action4": {"Alt+LeftClick"},
			},
			expectError: false,
		},
		{
			name: "double-click combinations",
			mousebindings: map[string][]string{
				"action1": {"LeftClick"},
				"action2": {"DoubleLeftClick"},
			},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateMouse(tt.mousebindings)
			if tt.expectError && err == nil {
				t.Error("Expected validation error, but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no validation error, but got: %v", err)
			}
		})
	}
}

func TestPureSplitModifiers(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantName  string
		wantShift bool
		wantCtrl  bool
		wantAlt   bool
		wantOK    bool
	}{
		{name: "no modifiers", input: "KeyB", wantName: "KeyB", wantOK: true},
		{name: "one modifier", input: "Shift+KeyB", wantName: "KeyB", wantShift: true, wantOK: true},
		{name: "two modifiers", input: "Shift+Ctrl+KeyB", wantName: "KeyB", wantShift: true, wantCtrl: true, wantOK: true},
		{name: "three modifiers", input: "Shift+Ctrl+Alt+KeyB", wantName: "KeyB", wantShift: true, wantCtrl: true, wantAlt: true, wantOK: true},
		{name: "modifier case insensitive", input: "SHIFT+KeyB", wantName: "KeyB", wantShift: true, wantOK: true},
		{name: "duplicate modifier", input: "Shift+Shift+KeyB", wantName: "KeyB", wantShift: true, wantOK: true},
		{name: "unknown modifier", input: "Foo+KeyB", wantName: "KeyB", wantOK: false},
		{name: "unknown modifier among valid ones", input: "Shift+Foo+KeyB", wantName: "KeyB", wantShift: true, wantOK: false},
		{name: "empty string", input: "", wantName: "", wantOK: true},
		{name: "modifier-only string", input: "Shift", wantName: "Shift", wantOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ch, err := Parse(tt.input)
			name, shift, ctrl, alt, ok := ch.Name, ch.Shift, ch.Ctrl, ch.Alt, err == nil
			if name != tt.wantName || shift != tt.wantShift || ctrl != tt.wantCtrl || alt != tt.wantAlt || ok != tt.wantOK {
				t.Errorf("Parse(%q) = (%q, %t, %t, %t, %t), want (%q, %t, %t, %t, %t)",
					tt.input, name, shift, ctrl, alt, ok,
					tt.wantName, tt.wantShift, tt.wantCtrl, tt.wantAlt, tt.wantOK)
			}
		})
	}
}

func TestNormalizedConflicts(t *testing.T) {
	if err := ValidateKeys(map[string][]string{"a": {"ctrl+SHIFT+KeyQ"}, "b": {"Shift+Ctrl+KeyQ"}}); err == nil {
		t.Fatal("reordered chord accepted twice")
	}
	if err := ValidateMouse(map[string][]string{"a": {"Alt+Alt+LeftClick"}, "b": {"alt+LeftClick"}}); err == nil {
		t.Fatal("repeated modifier allowed conflict")
	}
}

func TestCatalogIsolation(t *testing.T) {
	keys, mouse := DefaultKeys(), DefaultMouse()
	if err := ValidateKeys(keys); err != nil {
		t.Fatal(err)
	}
	if err := ValidateMouse(mouse); err != nil {
		t.Fatal(err)
	}
	keys["exit"][0] = "KeyE"
	mouse["next"][0] = "Forward"
	defs := Definitions()
	if len(keys) != len(defs) || len(mouse) != len(defs) {
		t.Fatal("duplicate definition")
	}
	defs[0].Keys[0] = "KeyX"
	if DefaultKeys()["exit"][0] != "Escape" || DefaultMouse()["next"][0] != "LeftClick" {
		t.Fatal("defaults mutated")
	}
}
