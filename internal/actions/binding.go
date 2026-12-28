package actions

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Chord is comparable. Modifier order, spelling and repetition do not
// change which physical input a shortcut consumes.
type Chord struct {
	Name             string
	Shift, Ctrl, Alt bool
}

// Parse preserves the recognized parts on error for tolerant input adapters.
// The trailing key or gesture name remains case sensitive.
func Parse(input string) (Chord, error) {
	var chord Chord
	var err error
	for {
		token, rest, found := strings.Cut(input, "+")
		if !found {
			chord.Name = token
			return chord, err
		}
		switch strings.ToLower(token) {
		case "shift":
			chord.Shift = true
		case "ctrl":
			chord.Ctrl = true
		case "alt":
			chord.Alt = true
		default:
			if err == nil {
				err = fmt.Errorf("unknown modifier: %s", token)
			}
		}
		input = rest
	}
}

var keys = strings.Fields(`
 KeyA KeyB KeyC KeyD KeyE KeyF KeyG KeyH KeyI KeyJ KeyK KeyL KeyM
 KeyN KeyO KeyP KeyQ KeyR KeyS KeyT KeyU KeyV KeyW KeyX KeyY KeyZ
 Key0 Key1 Key2 Key3 Key4 Key5 Key6 Key7 Key8 Key9
 Space Backspace Enter Escape Tab Home End PageUp PageDown
 ArrowUp ArrowDown ArrowLeft ArrowRight
 Comma Period Slash Semicolon Quote Minus Equal
 F1 F2 F3 F4 F5 F6 F7 F8 F9 F10 F11 F12
 Numpad0 Numpad1 Numpad2 Numpad3 Numpad4 Numpad5 Numpad6 Numpad7 Numpad8 Numpad9
 NumpadEnter NumpadAdd NumpadSubtract
`)

var mouse = strings.Fields(`
 LeftClick RightClick MiddleClick Back Forward
 WheelUp WheelDown WheelLeft WheelRight
 DoubleLeftClick DoubleRightClick DoubleMiddleClick
`)

func KeyNames() []string   { return slices.Clone(keys) }
func MouseNames() []string { return slices.Clone(mouse) }

func ValidateKeys(bindings map[string][]string) error {
	return validate(bindings, "key", keys)
}

func ValidateMouse(bindings map[string][]string) error {
	return validate(bindings, "mouse action", mouse)
}

func validate(bindings map[string][]string, kind string, valid []string) error {
	assigned := make(map[Chord]string, len(bindings))
	for _, action := range slices.Sorted(maps.Keys(bindings)) {
		for _, name := range bindings[action] {
			chord, err := Parse(name)
			if err != nil {
				return fmt.Errorf("invalid %s %q for action %q: %w", kind, name, action, err)
			}
			if !slices.Contains(valid, chord.Name) {
				return fmt.Errorf("unknown %s %q for action %q", kind, chord.Name, action)
			}
			if other, exists := assigned[chord]; exists {
				return fmt.Errorf("%s conflict: %q is bound to both %q and %q", kind, name, other, action)
			}
			assigned[chord] = action
		}
	}
	return nil
}

// Overrides contains only the action names explicitly supplied by the
// user. An empty slice deliberately disables an action.
type Overrides struct {
	Keys, Mouse map[string][]string
}

// Resolve takes ownership of a fresh defaults map. Explicit bindings take
// priority over implicit ones, including aliases introduced by a frontend.
// Conflicts between two explicit actions are still validation errors.
func Resolve(defaults, overrides map[string][]string) map[string][]string {
	if len(overrides) == 0 {
		return defaults
	}
	taken := make(map[Chord]bool, len(overrides))
	for action, bindings := range overrides {
		defaults[action] = slices.Clone(bindings)
		for _, binding := range bindings {
			if ch, err := Parse(binding); err == nil {
				taken[ch] = true
			}
		}
	}
	for action, bindings := range defaults {
		if _, explicit := overrides[action]; explicit {
			continue
		}
		defaults[action] = slices.DeleteFunc(bindings, func(binding string) bool {
			ch, _ := Parse(binding)
			return taken[ch]
		})
	}
	return defaults
}
