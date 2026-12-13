package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPureConfigValidation(t *testing.T) {
	tests := []struct {
		name                  string
		configJSON            string
		expectedWidth         int
		expectedHeight        int
		expectedDefaultWidth  int
		expectedDefaultHeight int
		expectedRatio         float64
		expectedRTL           bool
	}{
		{
			name: "Valid config",
			configJSON: `{
				"window_width": 1000,
				"window_height": 800,
				"default_window_width": 1024,
				"default_window_height": 768,
				"aspect_ratio_threshold": 2.0,
				"right_to_left": true
			}`,
			expectedWidth:         1000,
			expectedHeight:        800,
			expectedDefaultWidth:  1024,
			expectedDefaultHeight: 768,
			expectedRatio:         2.0,
			expectedRTL:           true,
		},
		{
			name: "Width too small",
			configJSON: `{
				"window_width": 200,
				"window_height": 600,
				"aspect_ratio_threshold": 1.5,
				"right_to_left": false
			}`,
			expectedWidth:         DefaultWidth,
			expectedHeight:        600,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedRatio:         1.5,
			expectedRTL:           false,
		},
		{
			name: "Height too small",
			configJSON: `{
				"window_width": 800,
				"window_height": 100,
				"aspect_ratio_threshold": 1.5,
				"right_to_left": false
			}`,
			expectedWidth:         800,
			expectedHeight:        DefaultHeight,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedRatio:         1.5,
			expectedRTL:           false,
		},
		{
			name: "Invalid aspect ratio threshold",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"aspect_ratio_threshold": 0.5,
				"right_to_left": false
			}`,
			expectedWidth:         800,
			expectedHeight:        600,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedRatio:         1.5,
			expectedRTL:           false,
		},
		{
			name: "Default window size too small",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"default_window_width": 200,
				"default_window_height": 100,
				"aspect_ratio_threshold": 1.5,
				"right_to_left": false
			}`,
			expectedWidth:         800,
			expectedHeight:        600,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedRatio:         1.5,
			expectedRTL:           false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			configPath := filepath.Join(tempDir, ".nv.json")

			err := os.WriteFile(configPath, []byte(tt.configJSON), 0644)
			if err != nil {
				t.Fatalf("Failed to write test config: %v", err)
			}

			configResult := Load(configPath)
			config := configResult.Config

			if config.WindowWidth != tt.expectedWidth {
				t.Errorf("Expected width %d, got %d", tt.expectedWidth, config.WindowWidth)
			}
			if config.WindowHeight != tt.expectedHeight {
				t.Errorf("Expected height %d, got %d", tt.expectedHeight, config.WindowHeight)
			}
			if config.DefaultWindowWidth != tt.expectedDefaultWidth {
				t.Errorf("Expected default width %d, got %d", tt.expectedDefaultWidth, config.DefaultWindowWidth)
			}
			if config.DefaultWindowHeight != tt.expectedDefaultHeight {
				t.Errorf("Expected default height %d, got %d", tt.expectedDefaultHeight, config.DefaultWindowHeight)
			}
			if config.AspectRatioThreshold != tt.expectedRatio {
				t.Errorf("Expected ratio %.1f, got %.1f", tt.expectedRatio, config.AspectRatioThreshold)
			}
			if config.RightToLeft != tt.expectedRTL {
				t.Errorf("Expected RightToLeft %t, got %t", tt.expectedRTL, config.RightToLeft)
			}
		})
	}
}

func TestPureDefaultWindowSizeValidation(t *testing.T) {
	tests := []struct {
		name           string
		configJSON     string
		expectedWidth  int
		expectedHeight int
	}{
		{
			name: "Valid default window size",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"default_window_width": 1024,
				"default_window_height": 768
			}`,
			expectedWidth:  1024,
			expectedHeight: 768,
		},
		{
			name: "Default width too small",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"default_window_width": 200,
				"default_window_height": 600
			}`,
			expectedWidth:  DefaultWidth,
			expectedHeight: 600,
		},
		{
			name: "Default height too small",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"default_window_width": 800,
				"default_window_height": 200
			}`,
			expectedWidth:  800,
			expectedHeight: DefaultHeight,
		},
		{
			name: "Both default sizes too small",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"default_window_width": 100,
				"default_window_height": 100
			}`,
			expectedWidth:  DefaultWidth,
			expectedHeight: DefaultHeight,
		},
		{
			name: "Missing default window size fields",
			configJSON: `{
				"window_width": 800,
				"window_height": 600
			}`,
			expectedWidth:  DefaultWidth,
			expectedHeight: DefaultHeight,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			configPath := filepath.Join(tempDir, ".nv.json")

			err := os.WriteFile(configPath, []byte(tt.configJSON), 0644)
			if err != nil {
				t.Fatalf("Failed to write test config: %v", err)
			}

			configResult := Load(configPath)
			config := configResult.Config

			if config.DefaultWindowWidth != tt.expectedWidth {
				t.Errorf("Expected default width %d, got %d", tt.expectedWidth, config.DefaultWindowWidth)
			}
			if config.DefaultWindowHeight != tt.expectedHeight {
				t.Errorf("Expected default height %d, got %d", tt.expectedHeight, config.DefaultWindowHeight)
			}
		})
	}
}

func TestPureConfigValidationCeilings(t *testing.T) {
	tests := []struct {
		name                  string
		configJSON            string
		expectedWidth         int
		expectedHeight        int
		expectedDefaultWidth  int
		expectedDefaultHeight int
		expectedMaxImageDim   int
		expectedFontSize      float64
	}{
		{
			name:                  "Window width above ceiling clamps",
			configJSON:            `{"window_width": 999999}`,
			expectedWidth:         8192,
			expectedHeight:        DefaultHeight,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Window height above ceiling clamps",
			configJSON:            `{"window_height": 999999}`,
			expectedWidth:         DefaultWidth,
			expectedHeight:        8192,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Default window width above ceiling clamps",
			configJSON:            `{"default_window_width": 999999}`,
			expectedWidth:         DefaultWidth,
			expectedHeight:        DefaultHeight,
			expectedDefaultWidth:  8192,
			expectedDefaultHeight: DefaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Default window height above ceiling clamps",
			configJSON:            `{"default_window_height": 999999}`,
			expectedWidth:         DefaultWidth,
			expectedHeight:        DefaultHeight,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: 8192,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Max image dimension above ceiling clamps",
			configJSON:            `{"max_image_dimension": 999999}`,
			expectedWidth:         DefaultWidth,
			expectedHeight:        DefaultHeight,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedMaxImageDim:   16383,
			expectedFontSize:      24.0,
		},
		{
			// 11.0 sits strictly between the settings UI's old floor
			// (10.0) and the unified floor (12.0); it must still reset
			// to the default font size at load time.
			name:                  "Font size between old and unified floor resets to default",
			configJSON:            `{"font_size": 11.0}`,
			expectedWidth:         DefaultWidth,
			expectedHeight:        DefaultHeight,
			expectedDefaultWidth:  DefaultWidth,
			expectedDefaultHeight: DefaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			configPath := filepath.Join(tempDir, ".nv.json")

			if err := os.WriteFile(configPath, []byte(tt.configJSON), 0644); err != nil {
				t.Fatalf("Failed to write test config: %v", err)
			}

			config := Load(configPath).Config

			if config.WindowWidth != tt.expectedWidth {
				t.Errorf("Expected width %d, got %d", tt.expectedWidth, config.WindowWidth)
			}
			if config.WindowHeight != tt.expectedHeight {
				t.Errorf("Expected height %d, got %d", tt.expectedHeight, config.WindowHeight)
			}
			if config.DefaultWindowWidth != tt.expectedDefaultWidth {
				t.Errorf("Expected default width %d, got %d", tt.expectedDefaultWidth, config.DefaultWindowWidth)
			}
			if config.DefaultWindowHeight != tt.expectedDefaultHeight {
				t.Errorf("Expected default height %d, got %d", tt.expectedDefaultHeight, config.DefaultWindowHeight)
			}
			if config.MaxImageDimension != tt.expectedMaxImageDim {
				t.Errorf("Expected max image dimension %d, got %d", tt.expectedMaxImageDim, config.MaxImageDimension)
			}
			if config.FontSize != tt.expectedFontSize {
				t.Errorf("Expected font size %.1f, got %.1f", tt.expectedFontSize, config.FontSize)
			}
		})
	}
}

func TestPureConfigSaveFollowsSymlinkAcrossReplacements(t *testing.T) {
	dir := t.TempDir()
	link, target := filepath.Join(dir, "config.json"), filepath.Join(dir, "settings.json")
	if err := os.Symlink(filepath.Base(target), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cfg := Defaults()
	for _, size := range []float64{12, 36} {
		cfg.FontSize = size
		if err := Save(cfg, link); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Readlink(link); err != nil {
			t.Fatal("config link was replaced:", err)
		}
		if got := Load(target).Config.FontSize; got != size {
			t.Fatalf("target font size = %g, want %g", got, size)
		}
	}
}

func TestPureLoadConfigDefaults(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "nonexistent.json")

	configResult := Load(configPath)
	config := configResult.Config

	if config.WindowWidth != DefaultWidth {
		t.Errorf("Expected WindowWidth %d, got %d", DefaultWidth, config.WindowWidth)
	}
	if config.WindowHeight != DefaultHeight {
		t.Errorf("Expected WindowHeight %d, got %d", DefaultHeight, config.WindowHeight)
	}
	if config.DefaultWindowWidth != DefaultWidth {
		t.Errorf("Expected DefaultWindowWidth %d, got %d", DefaultWidth, config.DefaultWindowWidth)
	}
	if config.DefaultWindowHeight != DefaultHeight {
		t.Errorf("Expected DefaultWindowHeight %d, got %d", DefaultHeight, config.DefaultWindowHeight)
	}
	if config.AspectRatioThreshold != 1.5 {
		t.Errorf("Expected AspectRatioThreshold 1.5, got %f", config.AspectRatioThreshold)
	}
	if config.RightToLeft != false {
		t.Errorf("Expected RightToLeft false, got %t", config.RightToLeft)
	}
	if config.FontSize != 24.0 {
		t.Errorf("Expected FontSize 24.0, got %f", config.FontSize)
	}
	if config.SortMethod != SortNatural {
		t.Errorf("Expected SortMethod %d, got %d", SortNatural, config.SortMethod)
	}
	if config.BookMode != false {
		t.Errorf("Expected BookMode false, got %t", config.BookMode)
	}
	if config.Fullscreen != false {
		t.Errorf("Expected Fullscreen false, got %t", config.Fullscreen)
	}
	if config.CacheSize != 16 {
		t.Errorf("Expected CacheSize 16, got %d", config.CacheSize)
	}
	if config.TransitionFrames != 0 {
		t.Errorf("Expected TransitionFrames 0, got %d", config.TransitionFrames)
	}
	if config.PreloadEnabled != true {
		t.Errorf("Expected PreloadEnabled true, got %t", config.PreloadEnabled)
	}
	if config.PreloadCount != 4 {
		t.Errorf("Expected PreloadCount 4, got %d", config.PreloadCount)
	}
	if len(config.Keybindings) == 0 {
		t.Error("Expected default keybindings to be populated")
	}
	if len(config.Mousebindings) == 0 {
		t.Error("Expected default mouse bindings to be populated")
	}
	if config.MouseSettings.EnableMouse != true {
		t.Errorf("Expected MouseSettings.EnableMouse true, got %t", config.MouseSettings.EnableMouse)
	}
}

func TestPureMouseSettingsValidation(t *testing.T) {
	tests := []struct {
		name           string
		input          MouseSettings
		expectedOutput MouseSettings
		description    string
	}{
		{
			name: "valid settings",
			input: MouseSettings{
				WheelSensitivity: 1.5,
				DoubleClickTime:  250,
				DragThreshold:    8,
				EnableMouse:      true,
				WheelInverted:    false,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 1.5,
				DoubleClickTime:  250,
				DragThreshold:    8,
				EnableMouse:      true,
				WheelInverted:    false,
			},
		},
		{
			name: "wheel sensitivity too low",
			input: MouseSettings{
				WheelSensitivity: 0.05,
				DoubleClickTime:  300,
				DragThreshold:    5,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  300,
				DragThreshold:    5,
			},
		},
		{
			name: "wheel sensitivity too high",
			input: MouseSettings{
				WheelSensitivity: 10.0,
				DoubleClickTime:  300,
				DragThreshold:    5,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 5.0,
				DoubleClickTime:  300,
				DragThreshold:    5,
			},
		},
		{
			name: "double click time too low",
			input: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  50,
				DragThreshold:    5,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  300,
				DragThreshold:    5,
			},
		},
		{
			name: "double click time too high",
			input: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  2000,
				DragThreshold:    5,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  1000,
				DragThreshold:    5,
			},
		},
		{
			name: "drag threshold too low",
			input: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  300,
				DragThreshold:    0,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  300,
				DragThreshold:    5,
			},
		},
		{
			name: "drag threshold too high",
			input: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  300,
				DragThreshold:    50,
			},
			expectedOutput: MouseSettings{
				WheelSensitivity: 1.0,
				DoubleClickTime:  300,
				DragThreshold:    20,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateMouseSettings(tt.input)

			if result.WheelSensitivity != tt.expectedOutput.WheelSensitivity {
				t.Errorf("WheelSensitivity: expected %f, got %f", tt.expectedOutput.WheelSensitivity, result.WheelSensitivity)
			}
			if result.DoubleClickTime != tt.expectedOutput.DoubleClickTime {
				t.Errorf("DoubleClickTime: expected %d, got %d", tt.expectedOutput.DoubleClickTime, result.DoubleClickTime)
			}
			if result.DragThreshold != tt.expectedOutput.DragThreshold {
				t.Errorf("DragThreshold: expected %d, got %d", tt.expectedOutput.DragThreshold, result.DragThreshold)
			}
			if result.EnableMouse != tt.expectedOutput.EnableMouse {
				t.Errorf("EnableMouse: expected %t, got %t", tt.expectedOutput.EnableMouse, result.EnableMouse)
			}
			if result.WheelInverted != tt.expectedOutput.WheelInverted {
				t.Errorf("WheelInverted: expected %t, got %t", tt.expectedOutput.WheelInverted, result.WheelInverted)
			}
		})
	}
}
