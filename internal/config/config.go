// Package config owns the shared NV settings file and its validation rules.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"nv/internal/actions"
)

// Window size constants
const (
	DefaultCacheMiB = 128
	DefaultWidth    = 800
	DefaultHeight   = 600
	MinWidth        = 400
	MinHeight       = 300
)

// Sort method constants
const (
	SortNatural    = 0 // Natural sort order (e.g., file1, file2, file10)
	SortSimple     = 1 // Simple string sort (lexicographical)
	SortEntryOrder = 2 // Maintain original order (no sort)
)

// MouseSettings contains mouse-specific configuration
type MouseSettings struct {
	WheelSensitivity float64 `json:"wheel_sensitivity"`
	DoubleClickTime  int     `json:"double_click_time"` // milliseconds
	DragThreshold    int     `json:"drag_threshold"`    // pixels
	EnableMouse      bool    `json:"enable_mouse"`
	WheelInverted    bool    `json:"wheel_inverted"`
	EnableDragPan    bool    `json:"enable_drag_pan"`   // Enable drag to pan
	DragSensitivity  float64 `json:"drag_sensitivity"`  // Drag movement sensitivity
	DragPanInverted  bool    `json:"drag_pan_inverted"` // Invert drag pan direction (both X and Y axes)
}

// MouseDefaults returns the default mouse settings
func MouseDefaults() MouseSettings {
	return MouseSettings{
		WheelSensitivity: 1.0,
		DoubleClickTime:  300, // milliseconds
		DragThreshold:    5,   // pixels
		EnableMouse:      true,
		WheelInverted:    false,
		EnableDragPan:    true,  // Enable drag to pan by default
		DragSensitivity:  1.0,   // 1:1 mouse movement to pan ratio
		DragPanInverted:  false, // false = mouse/trackball style (drag to move image)
	}
}

// Result contains the result of loading configuration
type Result struct {
	Overrides actions.Overrides
	Config    Config
	HasError  bool
	Warnings  []string
	Status    string // "OK", "Warning", "Error"
}

type Config struct {
	WindowWidth          int                 `json:"window_width"`
	WindowHeight         int                 `json:"window_height"`
	DefaultWindowWidth   int                 `json:"default_window_width"`
	DefaultWindowHeight  int                 `json:"default_window_height"`
	AspectRatioThreshold float64             `json:"aspect_ratio_threshold"`
	RightToLeft          bool                `json:"right_to_left"`
	FontSize             float64             `json:"font_size"`
	SortMethod           int                 `json:"sort_method"`
	BookMode             bool                `json:"book_mode"`
	Fullscreen           bool                `json:"fullscreen"`
	CacheSize            int                 `json:"cache_size"`
	CacheMiB             int64               `json:"cache_mib"`
	FastScale            bool                `json:"fast_scale"`
	MaxImageDimension    int                 `json:"max_image_dimension"`
	TransitionFrames     int                 `json:"transition_frames"`
	PreloadEnabled       bool                `json:"preload_enabled"`
	PreloadCount         int                 `json:"preload_count"`
	InitialZoomMode      string              `json:"initial_zoom_mode"`
	FitWidthAlignTop     bool                `json:"fit_width_align_top"`
	FitHeightAlignLeft   bool                `json:"fit_height_align_left"`
	Keybindings          map[string][]string `json:"keybindings"`
	Mousebindings        map[string][]string `json:"mousebindings"`
	MouseSettings        MouseSettings       `json:"mouse_settings"`
}

func Path() string {
	var configDir string

	// Try to get XDG_CONFIG_HOME on Unix-like systems, APPDATA on Windows
	if xdgConfig := os.Getenv("XDG_CONFIG_HOME"); xdgConfig != "" {
		configDir = xdgConfig
	} else if appData := os.Getenv("APPDATA"); appData != "" {
		// Windows: use %APPDATA%
		configDir = appData
	} else {
		// Fallback: use ~/.config on Unix-like systems
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "config.json" // fallback to current directory
		}
		configDir = filepath.Join(homeDir, ".config")
	}

	return filepath.Join(configDir, "nekomimist", "nv", "config.json")
}

// Defaults returns the built-in default configuration used both as
// the starting point for loading (before file/JSON overrides are applied)
// and as the fallback whenever a value must be reset.
func Defaults() Config {
	c := defaultValues()
	c.Keybindings = actions.DefaultKeys()
	c.Mousebindings = actions.DefaultMouse()
	return c
}

func defaultValues() Config {
	return Config{
		WindowWidth:          DefaultWidth,
		WindowHeight:         DefaultHeight,
		DefaultWindowWidth:   DefaultWidth,  // Default window width
		DefaultWindowHeight:  DefaultHeight, // Default window height
		AspectRatioThreshold: 1.5,           // Default threshold for aspect ratio compatibility
		RightToLeft:          false,         // Default to left-to-right reading (Western style)
		FontSize:             24.0,          // Default font size
		SortMethod:           SortNatural,   // Default to natural sort
		BookMode:             false,         // Default to single page mode
		Fullscreen:           false,         // Default to windowed mode
		CacheSize:            16,            // Default cache size for images
		CacheMiB:             DefaultCacheMiB,
		MaxImageDimension:    0,            // Default: use the built-in tiling threshold
		TransitionFrames:     0,            // Default: no forced transition frames
		PreloadEnabled:       true,         // Default: enable preloading
		InitialZoomMode:      "fit_window", // Default: fit to window
		FitWidthAlignTop:     false,
		FitHeightAlignLeft:   false,
		PreloadCount:         4,               // Default: preload up to 4 images
		MouseSettings:        MouseDefaults(), // Default mouse settings
	}
}

// Load merges a JSON object with the shared defaults. Decode into a private
// value: encoding/json may populate maps before reporting a type error.
func Load(path string) Result {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Result{Config: Defaults(), Status: "Default"}
	}
	if err != nil {
		return loadError(fmt.Errorf("read config file: %w", err))
	}
	return parse(data)
}

func parse(data []byte) Result {
	cfg := defaultValues()
	target := &cfg
	if err := json.Unmarshal(data, &target); err != nil {
		return loadError(fmt.Errorf("invalid config file: %w", err))
	}
	if target == nil {
		return loadError(errors.New("invalid config file: expected an object"))
	}
	return Validated(cfg)
}

func loadError(err error) Result {
	return Result{Config: Defaults(), HasError: true, Status: "Error", Warnings: []string{err.Error()}}
}

// Validated also accepts partial, programmatically constructed binding maps.
// Preserve an explicit empty list, which disables an action.
func Validated(cfg Config) Result {
	overrides := actions.Overrides{Keys: cfg.Keybindings, Mouse: cfg.Mousebindings}
	cfg.Keybindings = actions.Resolve(actions.DefaultKeys(), overrides.Keys)
	cfg.Mousebindings = actions.Resolve(actions.DefaultMouse(), overrides.Mouse)
	return validate(cfg, overrides)
}

func validateMouseSettings(s MouseSettings) MouseSettings {
	s.WheelSensitivity = SensitivityBound.Normalize(s.WheelSensitivity)
	s.DragSensitivity = SensitivityBound.Normalize(s.DragSensitivity)
	s.DoubleClickTime = DoubleClickBound.Normalize(s.DoubleClickTime)
	s.DragThreshold = DragThresholdBound.Normalize(s.DragThreshold)
	return s
}

func validate(cfg Config, overrides actions.Overrides) Result {
	var warnings []string
	cfg.WindowWidth = WindowWidthBound.Normalize(cfg.WindowWidth)
	cfg.WindowHeight = WindowHeightBound.Normalize(cfg.WindowHeight)
	cfg.DefaultWindowWidth = DefaultWindowWidthBound.Normalize(cfg.DefaultWindowWidth)
	cfg.DefaultWindowHeight = DefaultWindowHeightBound.Normalize(cfg.DefaultWindowHeight)
	cfg.AspectRatioThreshold = AspectRatioThresholdBound.Normalize(cfg.AspectRatioThreshold)
	cfg.FontSize = FontSizeBound.Normalize(cfg.FontSize)
	cfg.CacheSize = CacheSizeBound.Normalize(cfg.CacheSize)
	if cfg.CacheMiB < 0 || cfg.CacheMiB > math.MaxInt64>>20 {
		cfg.CacheMiB = DefaultCacheMiB
	}
	cfg.MaxImageDimension = MaxImageDimensionBound.Normalize(cfg.MaxImageDimension)
	cfg.TransitionFrames = TransitionFramesBound.Normalize(cfg.TransitionFrames)
	cfg.PreloadCount = PreloadCountBound.Normalize(cfg.PreloadCount)

	if cfg.SortMethod < SortNatural || cfg.SortMethod > SortEntryOrder {
		cfg.SortMethod = SortNatural
	}
	switch cfg.InitialZoomMode {
	case "fit_window", "fit_width", "fit_height", "actual_size":
	default:
		cfg.InitialZoomMode = "fit_window"
	}
	cfg.MouseSettings = validateMouseSettings(cfg.MouseSettings)
	if err := actions.ValidateKeys(cfg.Keybindings); err != nil {
		cfg.Keybindings = actions.DefaultKeys()
		overrides.Keys = nil
		warnings = append(warnings, fmt.Sprintf("Keybinding errors: %v", err))
	}
	if err := actions.ValidateMouse(cfg.Mousebindings); err != nil {
		cfg.Mousebindings = actions.DefaultMouse()
		overrides.Mouse = nil
		warnings = append(warnings, fmt.Sprintf("Mousebinding errors: %v", err))
	}
	status := "OK"
	if len(warnings) > 0 {
		status = "Warning"
	}
	return Result{Overrides: overrides, Config: cfg, Warnings: warnings, Status: status}
}

// Follow the final symlink as a normal write would, including links to new files.
// Renaming directly over that link would detach the user's config from its target.
func configWriteTarget(path string) (string, os.FileInfo, error) {
	for range 40 {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return path, nil, nil
		}
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return path, info, err
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", nil, err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return "", nil, fmt.Errorf("too many symlinks resolving config path %q", path)
}

func Save(config Config, configPath string) error {
	return withConfigLock(configPath, func() error { return save(config, configPath) })
}

func save(config Config, configPath string) error {
	if config.WindowWidth < MinWidth || config.WindowHeight < MinHeight {
		return fmt.Errorf("invalid window size %dx%d", config.WindowWidth, config.WindowHeight)
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	return writeFile(configPath, data)
}

func writeFile(configPath string, data []byte) error {
	configPath, info, err := configWriteTarget(configPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if info != nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("config path is not a regular file: %s", configPath)
		}
		// A writable directory alone should not allow saving over a read-only config.
		existing, err := os.OpenFile(configPath, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		if err := existing.Close(); err != nil {
			return err
		}
	}

	tmp, err := os.CreateTemp(dir, ".nv-config-*")
	if err != nil {
		return err
	}
	if info != nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if err == nil {
		_, err = tmp.Write(data)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), configPath)
	}
	if err != nil {
		if removeErr := os.Remove(tmp.Name()); removeErr != nil && !os.IsNotExist(removeErr) {
			return errors.Join(err, removeErr)
		}
		return err
	}

	return nil
}
