package config

import (
	"reflect"
	"testing"
)

func TestEditorValues(t *testing.T) {
	c := Defaults()
	c.MouseSettings.WheelSensitivity = 1.23456789
	original := c
	fields := map[string]Field{}
	for _, s := range Sections(&c) {
		if s.Title == "" || s.Hint == "" || len(s.Fields) == 0 {
			t.Fatal("empty section")
		}
		for _, f := range s.Fields {
			if _, ok := fields[f.Label]; ok {
				t.Fatal("duplicate field", f.Label)
			}
			fields[f.Label] = f
			if err := f.Apply(f.Value); err != nil {
				t.Fatal(err)
			}
			if !f.Checkbox && len(f.Choices) == 0 {
				for _, text := range []string{"", "NaN", "Infinity", "-10", "4px", "50000000000000000000000000"} {
					if err := f.Apply(FieldValue{Text: text}); err == nil {
						t.Fatalf("%s accepted %q", f.Label, text)
					}
				}
			}
		}
	}
	if !reflect.DeepEqual(c, original) {
		t.Fatal("opening editor changed settings")
	}
	for label, v := range map[string]FieldValue{
		"Initial zoom": {Index: 2}, "Fullscreen": {Index: 1}, "Decoded page cache (MiB)": {Text: "0"}, "Page aspect ratio limit": {Text: " 1.75 "},
	} {
		if err := fields[label].Apply(v); err != nil {
			t.Fatal(err)
		}
	}
	if !c.Fullscreen || c.InitialZoomMode != "fit_height" || c.CacheMiB != 0 || c.AspectRatioThreshold != 1.75 {
		t.Fatal(c)
	}
	if err := fields["Initial zoom"].Apply(FieldValue{Index: 4}); err == nil {
		t.Fatal("accepted missing choice")
	}
}
