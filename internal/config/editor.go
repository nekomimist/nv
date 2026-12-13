package config

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// The editor is a snapshot. Each control writes to a local draft.
// Frontends publish the draft only after all fields and the file save succeed.
type FieldValue struct {
	Text  string
	Index int
}

type Field struct {
	Label    string
	Choices  []string
	Checkbox bool
	Value    FieldValue
	Apply    func(FieldValue) error
}

type Section struct {
	Title, Hint string
	Fields      []Field
}

// Sections describes the settings supported by the event-driven viewer.
// Renderer-specific options of the legacy frontend stay in the JSON file.
func Sections(c *Config) []Section {
	mouse := &c.MouseSettings
	zooms := []string{"fit_window", "fit_width", "fit_height", "actual_size"}
	zoom := slices.Index(zooms, c.InitialZoomMode)
	return []Section{
		{"Reading", "The zoom mode applies now and on each new page. The ratio limit controls which pages may appear together.", []Field{
			choice("Initial zoom", []string{"Fit to window", "Fit to width", "Fit to height", "Actual size"}, max(0, zoom), func(i int) { c.InitialZoomMode = zooms[i] }),
			choice("Page order", []string{"Natural", "Simple", "Entry order"}, c.SortMethod, func(i int) { c.SortMethod = i }),
			check("Show facing pages in book mode", &c.BookMode),
			check("Read from right to left", &c.RightToLeft),
			decimal("Page aspect ratio limit", &c.AspectRatioThreshold, AspectRatioThresholdBound),
			check("Start at the top when fitting width", &c.FitWidthAlignTop),
			check("Start at the left when fitting height", &c.FitHeightAlignLeft),
		}},
		{"Window", "Sizes use logical pixels. Reset restores the default window size and exits fullscreen.", []Field{
			check("Fullscreen", &c.Fullscreen),
			integer("Window width", &c.WindowWidth, WindowWidthBound),
			integer("Window height", &c.WindowHeight, WindowHeightBound),
			integer("Default width", &c.DefaultWindowWidth, DefaultWindowWidthBound),
			integer("Default height", &c.DefaultWindowHeight, DefaultWindowHeightBound),
			decimal("Information text size", &c.FontSize, FontSizeBound),
			check("Use fast downscaling", &c.FastScale),
		}},
		{"Mouse", "A sensitivity of 1 keeps the original movement. A drag starts once the pointer crosses the threshold.", []Field{
			check("Enable mouse controls", &mouse.EnableMouse),
			check("Reverse wheel direction", &mouse.WheelInverted),
			decimal("Wheel sensitivity", &mouse.WheelSensitivity, SensitivityBound),
			check("Drag to pan", &mouse.EnableDragPan),
			check("Reverse drag direction", &mouse.DragPanInverted),
			decimal("Drag sensitivity", &mouse.DragSensitivity, SensitivityBound),
			integer("Drag threshold (px)", &mouse.DragThreshold, DragThresholdBound),
			integer("Double-click time (ms)", &mouse.DoubleClickTime, DoubleClickBound),
		}},
		{"Memory", "Set the cache to 0 MiB to disable it. Preloading stops at the next view and obeys both cache limits.", []Field{
			integer("Decoded page cache (MiB)", &c.CacheMiB, Bound[int64]{Max: math.MaxInt64 >> 20}),
			integer("Maximum cached pages", &c.CacheSize, CacheSizeBound),
			check("Preload the next view", &c.PreloadEnabled),
			integer("Preload limit (pages)", &c.PreloadCount, PreloadCountBound),
		}},
	}
}

func choice(label string, names []string, index int, set func(int)) Field {
	return Field{Label: label, Choices: names, Value: FieldValue{Index: index}, Apply: func(v FieldValue) error {
		if v.Index < 0 || v.Index >= len(names) {
			return fmt.Errorf("choose a value for %s", label)
		}
		set(v.Index)
		return nil
	}}
}

func check(label string, target *bool) Field {
	f := Field{Label: label, Checkbox: true, Apply: func(v FieldValue) error {
		*target = v.Index != 0
		return nil
	}}
	if *target {
		f.Value.Index = 1
	}
	return f
}

func integer[T int | int64](label string, target *T, bound Bound[T]) Field {
	return Field{Label: label, Value: FieldValue{Text: strconv.FormatInt(int64(*target), 10)}, Apply: func(v FieldValue) error {
		n, err := strconv.ParseInt(strings.TrimSpace(v.Text), 10, 64)
		if err != nil || n < int64(bound.Min) || n > int64(bound.Max) {
			return fmt.Errorf("%s must be a whole number from %d to %d", label, bound.Min, bound.Max)
		}
		*target = T(n)
		return nil
	}}
}

func decimal(label string, target *float64, bound Bound[float64]) Field {
	return Field{Label: label, Value: FieldValue{Text: strconv.FormatFloat(*target, 'f', -1, 64)}, Apply: func(v FieldValue) error {
		n, err := strconv.ParseFloat(strings.TrimSpace(v.Text), 64)
		if err != nil || math.IsNaN(n) || n < bound.Min || n > bound.Max {
			return fmt.Errorf("%s must be from %g to %g", label, bound.Min, bound.Max)
		}
		*target = n
		return nil
	}}
}
