package main

import (
	"image"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func TestPureMixedErrorCardAvailableRectAvoidsValidPage(t *testing.T) {
	tests := []struct {
		name       string
		failedRect image.Rectangle
		validRect  image.Rectangle
		want       image.Rectangle
	}{
		{
			name:       "failed page on right",
			failedRect: image.Rect(768, 422, 1168, 902),
			validRect:  image.Rect(118, 422, 758, 902),
			want:       image.Rect(758, 0, 1280, 1280),
		},
		{
			name:       "failed page on left",
			failedRect: image.Rect(119, 422, 519, 902),
			validRect:  image.Rect(529, 422, 1169, 902),
			want:       image.Rect(0, 0, 529, 1280),
		},
		{
			name:       "rotated failed page above",
			failedRect: image.Rect(400, 100, 700, 500),
			validRect:  image.Rect(400, 510, 700, 1150),
			want:       image.Rect(0, 0, 1280, 510),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := mixedErrorCardAvailableRect(1280, 1280, tt.failedRect, tt.validRect)
			if !ok {
				t.Fatal("mixedErrorCardAvailableRect() unexpectedly rejected visible page rectangles")
			}
			if got != tt.want {
				t.Fatalf("mixedErrorCardAvailableRect() = %v, want %v", got, tt.want)
			}
			if card := errorCardRectWithin(got); card.Overlaps(tt.validRect) {
				t.Fatalf("error card %v overlaps valid page %v", card, tt.validRect)
			}
		})
	}
}

func TestPureEffectiveEbitenUIFontSize(t *testing.T) {
	tests := []struct {
		configured float64
		want       float64
	}{
		{configured: 12, want: 16},
		{configured: 20, want: 20},
		{configured: 24, want: 24},
		{configured: 32, want: 32},
		{configured: 48, want: 32},
		{configured: 72, want: 32},
	}

	for _, tt := range tests {
		if got := effectiveEbitenUIFontSize(tt.configured); got != tt.want {
			t.Errorf("effectiveEbitenUIFontSize(%v) = %v, want %v", tt.configured, got, tt.want)
		}
	}
}

func TestPureApplyConfigResultUpdatesStatus(t *testing.T) {
	g := &Game{
		imageManager: &stubImageManager{},
		zoomState:    NewZoomState(),
		config: Config{
			WindowWidth:  800,
			WindowHeight: 600,
		},
	}
	res := ConfigLoadResult{
		Config: Config{
			WindowWidth:  1024,
			WindowHeight: 768,
		},
		Status:   "Warning",
		Warnings: []string{"normalized value"},
	}

	g.applyConfigResult(res)

	if g.configStatus.Status != "Warning" {
		t.Fatalf("config status = %q, want Warning", g.configStatus.Status)
	}
	if g.config.WindowWidth != 1024 || g.config.WindowHeight != 768 {
		t.Fatalf("config not applied: %+v", g.config)
	}
}

func TestPureIsArchiveExt(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{"ZIP file", "test.zip", true},
		{"RAR file", "test.rar", true},
		{"ZIP uppercase", "test.ZIP", true},
		{"RAR uppercase", "test.RAR", true},
		{"PNG file", "test.png", false},
		{"Text file", "test.txt", false},
		{"No extension", "test", false},
		{"Empty string", "", false},
		{"Path with directory", "/path/to/test.zip", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isArchiveExt(tt.path)
			if result != tt.expected {
				t.Errorf("isArchiveExt(%s) = %v, want %v", tt.path, result, tt.expected)
			}
		})
	}
}

func TestPureIsSupportedExt(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{"PNG file", "test.png", true},
		{"JPG file", "test.jpg", true},
		{"JPEG file", "test.jpeg", true},
		{"JPEG XL file", "test.jxl", true},
		{"WebP file", "test.webp", true},
		{"BMP file", "test.bmp", true},
		{"GIF file", "test.gif", true},
		{"PNG uppercase", "test.PNG", true},
		{"JPG uppercase", "test.JPG", true},
		{"JPEG XL uppercase", "test.JXL", true},
		{"Text file", "test.txt", false},
		{"No extension", "test", false},
		{"Empty string", "", false},
		{"Multiple dots", "test.backup.jpg", true},
		{"Path with directory", "/path/to/test.png", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isSupportedExt(tt.path)
			if result != tt.expected {
				t.Errorf("isSupportedExt(%s) = %v, want %v", tt.path, result, tt.expected)
			}
		})
	}
}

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
			expectedWidth:         defaultWidth,
			expectedHeight:        600,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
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
			expectedHeight:        defaultHeight,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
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
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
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
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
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

			configResult := loadConfigFromPath(configPath)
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
			expectedWidth:  defaultWidth,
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
			expectedHeight: defaultHeight,
		},
		{
			name: "Both default sizes too small",
			configJSON: `{
				"window_width": 800,
				"window_height": 600,
				"default_window_width": 100,
				"default_window_height": 100
			}`,
			expectedWidth:  defaultWidth,
			expectedHeight: defaultHeight,
		},
		{
			name: "Missing default window size fields",
			configJSON: `{
				"window_width": 800,
				"window_height": 600
			}`,
			expectedWidth:  defaultWidth,
			expectedHeight: defaultHeight,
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

			configResult := loadConfigFromPath(configPath)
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
			expectedHeight:        defaultHeight,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Window height above ceiling clamps",
			configJSON:            `{"window_height": 999999}`,
			expectedWidth:         defaultWidth,
			expectedHeight:        8192,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Default window width above ceiling clamps",
			configJSON:            `{"default_window_width": 999999}`,
			expectedWidth:         defaultWidth,
			expectedHeight:        defaultHeight,
			expectedDefaultWidth:  8192,
			expectedDefaultHeight: defaultHeight,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Default window height above ceiling clamps",
			configJSON:            `{"default_window_height": 999999}`,
			expectedWidth:         defaultWidth,
			expectedHeight:        defaultHeight,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: 8192,
			expectedMaxImageDim:   0,
			expectedFontSize:      24.0,
		},
		{
			name:                  "Max image dimension above ceiling clamps",
			configJSON:            `{"max_image_dimension": 999999}`,
			expectedWidth:         defaultWidth,
			expectedHeight:        defaultHeight,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
			expectedMaxImageDim:   16383,
			expectedFontSize:      24.0,
		},
		{
			// 11.0 sits strictly between the settings UI's old floor
			// (10.0) and the unified floor (12.0); it must still reset
			// to the default font size at load time.
			name:                  "Font size between old and unified floor resets to default",
			configJSON:            `{"font_size": 11.0}`,
			expectedWidth:         defaultWidth,
			expectedHeight:        defaultHeight,
			expectedDefaultWidth:  defaultWidth,
			expectedDefaultHeight: defaultHeight,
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

			config := loadConfigFromPath(configPath).Config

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

func TestPureNormalizeConfigPath(t *testing.T) {
	tempDir := t.TempDir()
	configDir := filepath.Join(tempDir, "configs")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() {
		if chdirErr := os.Chdir(originalWD); chdirErr != nil {
			t.Fatalf("restore wd: %v", chdirErr)
		}
	}()

	if err := os.Chdir(tempDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	relPath := filepath.Join("configs", "..", "configs", "viewer.json")
	got, err := normalizeConfigPath(relPath)
	if err != nil {
		t.Fatalf("normalizeConfigPath failed: %v", err)
	}

	want := filepath.Join(configDir, "viewer.json")
	if got != want {
		t.Fatalf("normalizeConfigPath = %q, want %q", got, want)
	}
}

func TestPureSingleInstanceEndpointDependsOnNormalizedConfigPath(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "viewer.json")

	first := singleInstanceEndpoint(configPath)
	second := singleInstanceEndpoint(filepath.Clean(filepath.Join(tempDir, ".", "viewer.json")))
	third := singleInstanceEndpoint(filepath.Join(tempDir, "other.json"))

	if first != second {
		t.Fatalf("expected same endpoint for same normalized path, got %q and %q", first, second)
	}
	if first == third {
		t.Fatalf("expected different endpoint for different config paths, got %q", first)
	}
}

func TestPureNewForwardRequestNormalizesArgs(t *testing.T) {
	tempDir := t.TempDir()
	imagePath := filepath.Join(tempDir, "sample.png")
	if err := os.WriteFile(imagePath, []byte("x"), 0644); err != nil {
		t.Fatalf("write image path: %v", err)
	}

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() {
		if chdirErr := os.Chdir(originalWD); chdirErr != nil {
			t.Fatalf("restore wd: %v", chdirErr)
		}
	}()

	if err := os.Chdir(tempDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	req, err := newForwardRequest([]string{"./sample.png"})
	if err != nil {
		t.Fatalf("newForwardRequest failed: %v", err)
	}
	if req.ActivateOnly {
		t.Fatal("expected non-activate request")
	}
	if len(req.Args) != 1 {
		t.Fatalf("args len = %d, want 1", len(req.Args))
	}
	if req.Args[0] != imagePath {
		t.Fatalf("normalized arg = %q, want %q", req.Args[0], imagePath)
	}
}

func TestPureReplaceCollectionFromArgsResetsRuntimeState(t *testing.T) {
	tempDir := t.TempDir()
	imagePath := filepath.Join(tempDir, "page1.png")
	if err := os.WriteFile(imagePath, []byte("x"), 0644); err != nil {
		t.Fatalf("write image path: %v", err)
	}

	imageManager := &stubImageManager{}
	g := &Game{
		imageManager: imageManager,
		zoomState:    NewZoomState(),
		config: Config{
			BookMode:        true,
			InitialZoomMode: "actual_size",
		},
		idx:                  5,
		bookMode:             false,
		tempSingleMode:       true,
		showHelp:             true,
		showInfo:             true,
		showSettings:         true,
		settingsIndex:        3,
		pageInputMode:        true,
		pageInputBuffer:      "42",
		rotationAngle:        90,
		flipH:                true,
		flipV:                true,
		learnedSpreadAspects: []float64{2.0, 2.1},
	}
	g.zoomState.Mode = ZoomModeFitWidth
	g.zoomState.Level = 2.5
	g.zoomState.PanOffsetX = 123
	g.zoomState.PanOffsetY = -45

	args := []string{imagePath}
	paths := []ImagePath{{Path: imagePath}}

	g.replaceCollectionFromArgs(args, paths)

	if got := g.idx; got != 0 {
		t.Fatalf("idx = %d, want 0", got)
	}
	if !g.bookMode {
		t.Fatal("expected bookMode to reset from config")
	}
	if !g.tempSingleMode {
		t.Fatal("expected single-file launch in book mode to enable tempSingleMode")
	}
	if g.rotationAngle != 0 || g.flipH || g.flipV {
		t.Fatalf("transform state not reset: rotation=%d flipH=%v flipV=%v", g.rotationAngle, g.flipH, g.flipV)
	}
	if g.showHelp || g.showInfo || g.showSettings || g.pageInputMode {
		t.Fatalf("ui mode flags not reset: help=%v info=%v settings=%v pageInput=%v", g.showHelp, g.showInfo, g.showSettings, g.pageInputMode)
	}
	if g.pageInputBuffer != "" {
		t.Fatalf("pageInputBuffer = %q, want empty", g.pageInputBuffer)
	}
	if len(g.learnedSpreadAspects) != 0 {
		t.Fatalf("learnedSpreadAspects = %v, want empty", g.learnedSpreadAspects)
	}
	if g.collectionSource.Mode != CollectionSourceArgs {
		t.Fatalf("collectionSource.Mode = %v, want args", g.collectionSource.Mode)
	}
	if !reflect.DeepEqual(g.collectionSource.Args, args) {
		t.Fatalf("collectionSource.Args = %v, want %v", g.collectionSource.Args, args)
	}
	if g.launchSingleFile != imagePath {
		t.Fatalf("launchSingleFile = %q, want %q", g.launchSingleFile, imagePath)
	}
	if g.zoomState.Mode != ZoomModeManual || g.zoomState.Level != 1.0 {
		t.Fatalf("zoom reset failed: mode=%v level=%v", g.zoomState.Mode, g.zoomState.Level)
	}
	if g.zoomState.PanOffsetX != 0 || g.zoomState.PanOffsetY != 0 {
		t.Fatalf("pan reset failed: x=%v y=%v", g.zoomState.PanOffsetX, g.zoomState.PanOffsetY)
	}
	if got := imageManager.GetPathsCount(); got != 1 {
		t.Fatalf("paths count = %d, want 1", got)
	}
	if got := len(imageManager.preloadDirections); got != 1 || imageManager.preloadDirections[0] != NavigationJump {
		t.Fatalf("preload directions = %v, want [jump]", imageManager.preloadDirections)
	}
	if g.displayContent == nil || g.displayContent.Metadata.TotalPages != 1 {
		t.Fatalf("display content metadata = %+v, want total pages 1", g.displayContent)
	}
}

func TestPureConfigSaveFollowsSymlinkAcrossReplacements(t *testing.T) {
	dir := t.TempDir()
	link, target := filepath.Join(dir, "config.json"), filepath.Join(dir, "settings.json")
	if err := os.Symlink(filepath.Base(target), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cfg := defaultConfig()
	for _, size := range []float64{12, 36} {
		cfg.FontSize = size
		if err := saveConfigToPath(cfg, link); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Readlink(link); err != nil {
			t.Fatal("config link was replaced:", err)
		}
		if got := loadConfigFromPath(target).Config.FontSize; got != size {
			t.Fatalf("target font size = %g, want %g", got, size)
		}
	}
}

func TestPureCollectImages(t *testing.T) {
	tempDir := t.TempDir()

	testFiles := []struct {
		name      string
		shouldAdd bool
	}{
		{"image1.jpg", true},
		{"image2.png", true},
		{"image3.webp", true},
		{"image4.jxl", true},
		{"document.txt", false},
		{"Image4.PNG", true},
		{"backup.bak", false},
		{"photo.jpeg", true},
	}

	var expectedFiles []ImagePath
	for _, file := range testFiles {
		filePath := filepath.Join(tempDir, file.name)
		f, err := os.Create(filePath)
		if err != nil {
			t.Fatalf("Failed to create test file %s: %v", file.name, err)
		}
		f.Close()

		if file.shouldAdd {
			expectedFiles = append(expectedFiles, ImagePath{
				Path:        filePath,
				ArchivePath: "",
				EntryPath:   "",
			})
		}
	}

	result, err := collectImages([]string{tempDir}, SortNatural)
	if err != nil {
		t.Fatalf("collectImages failed: %v", err)
	}

	if len(result) != len(expectedFiles) {
		t.Errorf("Expected %d images, got %d", len(expectedFiles), len(result))
		for i, expected := range expectedFiles {
			t.Errorf("Expected[%d]: %+v", i, expected)
		}
		for i, got := range result {
			t.Errorf("Got[%d]: %+v", i, got)
		}
	}

	singleFile := filepath.Join(tempDir, "image1.jpg")
	result, err = collectImages([]string{singleFile}, SortNatural)
	if err != nil {
		t.Fatalf("collectImages with single file failed: %v", err)
	}

	expectedSingle := ImagePath{
		Path:        singleFile,
		ArchivePath: "",
		EntryPath:   "",
	}
	if len(result) != 1 || !reflect.DeepEqual(result[0], expectedSingle) {
		t.Errorf("Expected [%+v], got %v", expectedSingle, result)
	}
}

func TestPureExpandToDirectorySwitchesCollectionSource(t *testing.T) {
	tempDir := t.TempDir()
	originalFile := filepath.Join(tempDir, "page2.jpg")
	otherFile := filepath.Join(tempDir, "page10.jpg")

	for _, path := range []string{originalFile, otherFile} {
		if err := os.WriteFile(path, []byte("test"), 0644); err != nil {
			t.Fatalf("Failed to create file %s: %v", path, err)
		}
	}

	initialPaths := []ImagePath{{Path: originalFile}}
	imageManager := &stubImageManager{}
	imageManager.SetPaths(initialPaths)

	g := &Game{
		imageManager:     imageManager,
		config:           Config{SortMethod: SortNatural},
		collectionSource: newArgsCollectionSource([]string{originalFile}),
		launchSingleFile: originalFile,
		zoomState:        NewZoomState(),
		bookMode:         false,
		fullscreen:       true,
		currentLogicalW:  800,
		currentLogicalH:  600,
	}

	g.expandToDirectoryAndJump()

	if g.collectionSource.Mode != CollectionSourceExpandedSingleDirectory {
		t.Fatalf("expected expanded directory source, got %v", g.collectionSource.Mode)
	}

	if got := g.imageManager.GetPathsCount(); got != 2 {
		t.Fatalf("expected 2 paths after expansion, got %d", got)
	}

	currentPath, ok := g.imageManager.GetPath(g.idx)
	if !ok {
		t.Fatal("expected current path after expansion")
	}
	if currentPath.Path != originalFile {
		t.Fatalf("expected current file %s after expansion, got %s", originalFile, currentPath.Path)
	}
}

func TestPureSingleImageMode(t *testing.T) {
	g := &Game{}
	initializeSingleFileMode(g, []string{"dir.jpg"}, []ImagePath{{Path: filepath.Join("dir.jpg", "p.png")}})
	if g.launchSingleFile != "" {
		t.Fatalf("treated directory as a single image: %q", g.launchSingleFile)
	}
	initializeSingleFileMode(g, []string{"p.png"}, []ImagePath{{Path: "p.png"}})
	if g.launchSingleFile != "p.png" {
		t.Fatal("did not recognize a single image")
	}
}

func TestPureExpandDottedPath(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"page2.jpg", "page10.jpg", "page1.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.ToSlash(dir) + "/./page2.jpg"
	for _, tc := range []struct{ method, selected int }{
		{SortNatural, 1},
		{SortSimple, 2},
		{SortEntryOrder, 2},
	} {
		im := &stubImageManager{}
		im.SetPaths([]ImagePath{{Path: path}})
		g := &Game{
			imageManager:     im,
			launchSingleFile: path,
			config:           Config{SortMethod: tc.method},
			collectionSource: newArgsCollectionSource([]string{path}),
			zoomState:        NewZoomState(),
			fullscreen:       true,
			currentLogicalW:  800,
			currentLogicalH:  600,
		}
		g.expandToDirectoryAndJump()
		p, ok := im.GetPath(g.idx)
		if !ok || im.GetPathsCount() != 3 || g.idx != tc.selected || p.Path != filepath.Clean(path) {
			t.Fatalf("method %d: selected %q at %d of %d", tc.method, p.Path, g.idx, im.GetPathsCount())
		}
	}
}

func TestPureReloadPathsForCurrentSourceKeepsExpandedDirectorySelection(t *testing.T) {
	tempDir := t.TempDir()
	originalFile := filepath.Join(tempDir, "page2.jpg")
	files := []string{
		filepath.Join(tempDir, "page01.jpg"),
		originalFile,
		filepath.Join(tempDir, "page10.jpg"),
	}

	for _, path := range files {
		if err := os.WriteFile(path, []byte("test"), 0644); err != nil {
			t.Fatalf("Failed to create file %s: %v", path, err)
		}
	}

	initialPaths, err := collectImagesFromSameDirectory(originalFile, SortNatural)
	if err != nil {
		t.Fatalf("collectImagesFromSameDirectory failed: %v", err)
	}

	imageManager := &stubImageManager{}
	imageManager.SetPaths(initialPaths)

	originalIdx := collection.SiblingIndex(initialPaths, originalFile)
	if originalIdx < 0 {
		t.Fatalf("expected to find original file in initial paths")
	}

	g := &Game{
		imageManager:     imageManager,
		idx:              originalIdx,
		config:           Config{SortMethod: SortSimple},
		collectionSource: newExpandedDirectorySource(originalFile),
		launchSingleFile: originalFile,
		zoomState:        NewZoomState(),
		bookMode:         false,
		fullscreen:       true,
		currentLogicalW:  800,
		currentLogicalH:  600,
	}

	if ok := g.reloadPathsForCurrentSource(); !ok {
		t.Fatal("expected reloadPathsForCurrentSource to succeed")
	}

	if got := g.imageManager.GetPathsCount(); got != 3 {
		t.Fatalf("expected 3 paths after reload, got %d", got)
	}

	currentPath, ok := g.imageManager.GetPath(g.idx)
	if !ok {
		t.Fatal("expected current path after reload")
	}
	if currentPath.Path != originalFile {
		t.Fatalf("expected current file %s after sort reload, got %s", originalFile, currentPath.Path)
	}
}

func TestPureApplyNewConfigReloadsFromCurrentSource(t *testing.T) {
	tempDir := t.TempDir()
	originalFile := filepath.Join(tempDir, "page2.jpg")
	files := []string{
		filepath.Join(tempDir, "page01.jpg"),
		originalFile,
		filepath.Join(tempDir, "page10.jpg"),
	}

	for _, path := range files {
		if err := os.WriteFile(path, []byte("test"), 0644); err != nil {
			t.Fatalf("Failed to create file %s: %v", path, err)
		}
	}

	initialPaths, err := collectImagesFromSameDirectory(originalFile, SortNatural)
	if err != nil {
		t.Fatalf("collectImagesFromSameDirectory failed: %v", err)
	}

	imageManager := &stubImageManager{}
	imageManager.SetPaths(initialPaths)

	originalIdx := collection.SiblingIndex(initialPaths, originalFile)
	if originalIdx < 0 {
		t.Fatalf("expected to find original file in initial paths")
	}

	g := &Game{
		imageManager: imageManager,
		idx:          originalIdx,
		bookMode:     false,
		fullscreen:   true,
		config: Config{
			SortMethod: SortNatural,
			Fullscreen: true,
		},
		collectionSource: newExpandedDirectorySource(originalFile),
		launchSingleFile: originalFile,
		zoomState:        NewZoomState(),
		currentLogicalW:  800,
		currentLogicalH:  600,
	}

	newCfg := g.config
	newCfg.SortMethod = SortSimple

	g.applyNewConfig(newCfg)

	if g.collectionSource.Mode != CollectionSourceExpandedSingleDirectory {
		t.Fatalf("expected expanded directory source after config apply, got %v", g.collectionSource.Mode)
	}

	if got := g.imageManager.GetPathsCount(); got != 3 {
		t.Fatalf("expected 3 paths after config apply reload, got %d", got)
	}

	currentPath, ok := g.imageManager.GetPath(g.idx)
	if !ok {
		t.Fatal("expected current path after config apply")
	}
	if currentPath.Path != originalFile {
		t.Fatalf("expected current file %s after config apply, got %s", originalFile, currentPath.Path)
	}
}

func TestPureImagePathCreation(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		archivePath string
		entryPath   string
		expected    ImagePath
	}{
		{
			name:     "Regular file",
			path:     "/path/to/image.jpg",
			expected: ImagePath{Path: "/path/to/image.jpg", ArchivePath: "", EntryPath: ""},
		},
		{
			name:        "Archive entry",
			path:        "archive.zip:image.png",
			archivePath: "archive.zip",
			entryPath:   "image.png",
			expected:    ImagePath{Path: "archive.zip:image.png", ArchivePath: "archive.zip", EntryPath: "image.png"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var imagePath ImagePath
			if tt.archivePath != "" {
				imagePath = ImagePath{
					Path:        tt.path,
					ArchivePath: tt.archivePath,
					EntryPath:   tt.entryPath,
				}
			} else {
				imagePath = ImagePath{
					Path:        tt.path,
					ArchivePath: "",
					EntryPath:   "",
				}
			}

			if !reflect.DeepEqual(imagePath, tt.expected) {
				t.Errorf("ImagePath creation failed.\nExpected: %+v\nGot: %+v", tt.expected, imagePath)
			}
		})
	}
}

func TestPureSettingsCatalogDrivesDisplayOrder(t *testing.T) {
	order := settingsListOrder()
	if len(order) != len(editableSettingSpecs)+2 {
		t.Fatalf("settings order length = %d, want %d", len(order), len(editableSettingSpecs)+2)
	}
	seen := make(map[string]bool, len(editableSettingSpecs))
	for i, spec := range editableSettingSpecs {
		if spec.ID == "" || spec.Label == "" {
			t.Fatalf("setting %d has incomplete metadata: %+v", i, spec)
		}
		if seen[spec.ID] {
			t.Fatalf("duplicate setting ID %q", spec.ID)
		}
		seen[spec.ID] = true
		if order[i] != spec.ID {
			t.Fatalf("settings order[%d] = %q, want %q", i, order[i], spec.ID)
		}
		if spec.Control == settingControlEnum && len(spec.Options) == 0 {
			t.Fatalf("enum setting %q has no options", spec.ID)
		}
	}
	if order[len(order)-2] != "[ Save ]" || order[len(order)-1] != "[ Cancel ]" {
		t.Fatalf("settings actions = %v, want Save then Cancel", order[len(order)-2:])
	}
}

func TestPureSettingsControlAdapters(t *testing.T) {
	cfg := defaultConfig()
	setSettingBoolValue(&cfg, "BookMode", true)
	if value, ok := settingBoolValue(cfg, "BookMode"); !ok || !value {
		t.Fatalf("BookMode adapter = (%v, %v), want (true, true)", value, ok)
	}
}

func TestPureSettingsNumericInputAdapters(t *testing.T) {
	cfg := defaultConfig()
	for _, spec := range editableSettingSpecs {
		if spec.Control != settingControlNumber {
			continue
		}
		value, ok := getSettingNumericInputText(cfg, spec.ID)
		if !ok {
			t.Fatalf("numeric setting %q has no editable value adapter", spec.ID)
		}
		if _, ok := applySettingNumericInput(&cfg, spec.ID, value); !ok {
			t.Fatalf("numeric setting %q rejected its current value %q", spec.ID, value)
		}
	}

	if !validSettingNumericInput(settingNumberInt, "1920") || validSettingNumericInput(settingNumberInt, "19.2") {
		t.Fatal("integer input validation accepted or rejected the wrong syntax")
	}
	if !validSettingNumericInput(settingNumberFloat, "1.25") || validSettingNumericInput(settingNumberFloat, "1.2.5") {
		t.Fatal("float input validation accepted or rejected the wrong syntax")
	}
	if _, ok := applySettingNumericInput(&cfg, "WindowWidth", "99999"); !ok || cfg.WindowWidth != windowWidthBound.max {
		t.Fatalf("WindowWidth clamp = (%d, %v), want (%d, true)", cfg.WindowWidth, ok, windowWidthBound.max)
	}
	if normalized, ok := applySettingNumericInput(&cfg, "FontSize", "19.25"); !ok || normalized != "19.25" || cfg.FontSize != 19.25 {
		t.Fatalf("FontSize commit = (%q, %v, %v), want (19.25, true, 19.25)", normalized, ok, cfg.FontSize)
	}
	if _, ok := applySettingNumericInput(&cfg, "MaxImageDimension", "1"); !ok || cfg.MaxImageDimension != 512 {
		t.Fatalf("MaxImageDimension minimum = (%d, %v), want (512, true)", cfg.MaxImageDimension, ok)
	}
	if normalized, ok := applySettingNumericInput(&cfg, "MaxImageDimension", "0"); !ok || normalized != "0" || cfg.MaxImageDimension != 0 {
		t.Fatalf("MaxImageDimension auto = (%q, %v, %d), want (0, true, 0)", normalized, ok, cfg.MaxImageDimension)
	}
}

func TestPureSettingsNumericInputRejectsWithoutMutation(t *testing.T) {
	for _, spec := range editableSettingSpecs {
		if spec.Control != settingControlNumber {
			continue
		}
		for _, input := range []string{"", ".", "invalid", "NaN", "Inf", "-Inf", "1e999"} {
			t.Run(spec.ID+"/"+input, func(t *testing.T) {
				cfg := defaultConfig()
				before := cfg
				if text, ok := applySettingNumericInput(&cfg, spec.ID, input); ok || text != "" {
					t.Fatalf("invalid input returned (%q, %v)", text, ok)
				}
				if !reflect.DeepEqual(cfg, before) {
					t.Fatal("invalid input changed config")
				}
			})
		}
	}
}

func TestPureSettingsNumericInputSpecialCases(t *testing.T) {
	tests := []struct {
		setting string
		input   string
		want    string
		ok      bool
	}{
		{"WindowWidth", "1.5", "", false},
		{"WindowWidth", "999999999999999999999999", "", false},
		{"MaxImageDimension", "-1", "0", true},
		{"MaxImageDimension", "511", "512", true},
		{"MaxImageDimension", "512", "512", true},
		{"Mouse.WheelSensitivity", "0.01", "0.1", true},
		{"Mouse.DragSensitivity", "99", "5", true},
		{"Mouse.DoubleClickTime", "1", "100", true},
		{"Mouse.DragThreshold", "99", "20", true},
		{"unknown", "123", "", false},
		{"BookMode", "1", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.setting+"/"+tt.input, func(t *testing.T) {
			cfg := defaultConfig()
			before := cfg
			text, ok := applySettingNumericInput(&cfg, tt.setting, tt.input)
			if text != tt.want || ok != tt.ok {
				t.Fatalf("commit = (%q, %v), want (%q, %v)", text, ok, tt.want, tt.ok)
			}
			if !ok && !reflect.DeepEqual(cfg, before) {
				t.Fatal("rejected input changed config")
			}
			if ok {
				if stored, valid := getSettingNumericInputText(cfg, tt.setting); !valid || stored != tt.want {
					t.Fatalf("stored value = (%q, %v), want %q", stored, valid, tt.want)
				}
			}
		})
	}
	if text, ok := applySettingNumericInput(nil, "WindowWidth", "800"); ok || text != "" {
		t.Fatalf("nil config returned (%q, %v)", text, ok)
	}
}

func TestPureHelpColumnWidthsFitSupportedWindows(t *testing.T) {
	for _, width := range []int{minWidth, defaultWidth, 1640} {
		const preferredActionWidth = 340
		action, binding, description := helpColumnWidths(width, preferredActionWidth, 960)
		if action <= 0 || binding <= 0 || description <= 0 {
			t.Fatalf("helpColumnWidths(%d) = (%d, %d, %d), want positive widths", width, action, binding, description)
		}
		available := max(180, width-helpTableHorizontalChrome)
		if action+binding+description != available {
			t.Fatalf("helpColumnWidths(%d) uses %d px, want all %d available pixels", width, action+binding+description, available)
		}
		if action > available*35/100 && available*35/100 >= 60 {
			t.Fatalf("helpColumnWidths(%d) action width %d exceeds its responsive limit", width, action)
		}
		if width == 1640 && action != preferredActionWidth {
			t.Fatalf("helpColumnWidths(%d) action width = %d, want measured width %d", width, action, preferredActionWidth)
		}
	}
}

func TestPureLoadConfigDefaults(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "nonexistent.json")

	configResult := loadConfigFromPath(configPath)
	config := configResult.Config

	if config.WindowWidth != defaultWidth {
		t.Errorf("Expected WindowWidth %d, got %d", defaultWidth, config.WindowWidth)
	}
	if config.WindowHeight != defaultHeight {
		t.Errorf("Expected WindowHeight %d, got %d", defaultHeight, config.WindowHeight)
	}
	if config.DefaultWindowWidth != defaultWidth {
		t.Errorf("Expected DefaultWindowWidth %d, got %d", defaultWidth, config.DefaultWindowWidth)
	}
	if config.DefaultWindowHeight != defaultHeight {
		t.Errorf("Expected DefaultWindowHeight %d, got %d", defaultHeight, config.DefaultWindowHeight)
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
			err := validateKeybindings(tt.keybindings)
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
			err := validateMousebindings(tt.mousebindings)
			if tt.expectError && err == nil {
				t.Error("Expected validation error, but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no validation error, but got: %v", err)
			}
		})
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
			name, shift, ctrl, alt, ok := splitModifiers(tt.input)
			if name != tt.wantName || shift != tt.wantShift || ctrl != tt.wantCtrl || alt != tt.wantAlt || ok != tt.wantOK {
				t.Errorf("splitModifiers(%q) = (%q, %t, %t, %t, %t), want (%q, %t, %t, %t, %t)",
					tt.input, name, shift, ctrl, alt, ok,
					tt.wantName, tt.wantShift, tt.wantCtrl, tt.wantAlt, tt.wantOK)
			}
		})
	}
}

func TestPureKeybindingManagerRebuildsParsedOnUpdate(t *testing.T) {
	km := NewKeybindingManager(map[string][]string{
		"next": {"Space"},
	})

	if combos := km.parsed["next"]; len(combos) != 1 || combos[0].Key != ebiten.KeySpace {
		t.Fatalf("initial parsed state incorrect: %+v", km.parsed)
	}
	if _, exists := km.parsed["previous"]; exists {
		t.Fatalf("unexpected parsed entry for 'previous' before update: %+v", km.parsed)
	}

	km.UpdateKeybindings(map[string][]string{
		"previous": {"Backspace"},
	})

	if _, exists := km.parsed["next"]; exists {
		t.Fatalf("stale parsed entry for 'next' survived UpdateKeybindings: %+v", km.parsed)
	}
	if combos := km.parsed["previous"]; len(combos) != 1 || combos[0].Key != ebiten.KeyBackspace {
		t.Fatalf("updated parsed state incorrect: %+v", km.parsed)
	}
}

func TestPureMousebindingManagerRebuildsParsedOnUpdate(t *testing.T) {
	mm := NewMousebindingManager(map[string][]string{
		"next": {"LeftClick"},
	}, GetDefaultMouseSettings())

	if combos := mm.parsed["next"]; len(combos) != 1 || combos[0].Button != ebiten.MouseButtonLeft {
		t.Fatalf("initial parsed state incorrect: %+v", mm.parsed)
	}
	if _, exists := mm.parsed["previous"]; exists {
		t.Fatalf("unexpected parsed entry for 'previous' before update: %+v", mm.parsed)
	}

	mm.UpdateMousebindings(map[string][]string{
		"previous": {"WheelDown"},
	})

	if _, exists := mm.parsed["next"]; exists {
		t.Fatalf("stale parsed entry for 'next' survived UpdateMousebindings: %+v", mm.parsed)
	}
	if combos := mm.parsed["previous"]; len(combos) != 1 || !combos[0].IsWheel {
		t.Fatalf("updated parsed state incorrect: %+v", mm.parsed)
	}
}

func TestPureWheelOnlyFrameDoesNotDeferActionThatAlsoUsesLeftClick(t *testing.T) {
	handler := &InputHandler{pendingMouseAction: &PendingMouseAction{}}
	if handler.shouldDeferLeftClickAction("next", true) {
		t.Fatal("left-click action deferred without a pending release")
	}
	handler.pendingMouseAction.SetPending("next", 0, 0)
	if handler.shouldDeferLeftClickAction("next", false) {
		t.Fatalf("wheel-only next action was incorrectly deferred as a left-click action")
	}

	if !handler.shouldDeferLeftClickAction("next", true) {
		t.Fatalf("left-click next action was not deferred")
	}
}

// TestPureDecodeBudgetHint exercises decodeBudgetForSlot's pure core
// directly, with an arbitrary device scale factor, so it doesn't need a live
// Ebiten monitor (decodeBudgetForSlot itself calls
// ebiten.Monitor().DeviceScaleFactor(); see its doc comment).
func TestPureDecodeBudgetHint(t *testing.T) {
	tests := []struct {
		name        string
		mode        ZoomMode
		logicalW    int
		logicalH    int
		deviceScale float64
		bookSlot    bool
		want        imgdecode.Hint
	}{
		{
			name: "fit_window_single_1x_scale",
			mode: ZoomModeFitWindow, logicalW: 1920, logicalH: 1080, deviceScale: 1.0,
			want: imgdecode.Hint{MaxWidth: 1920, MaxHeight: 1080},
		},
		{
			name: "fit_window_single_2x_device_scale",
			mode: ZoomModeFitWindow, logicalW: 1920, logicalH: 1080, deviceScale: 2.0,
			want: imgdecode.Hint{MaxWidth: 3840, MaxHeight: 2160},
		},
		{
			name: "fit_width_single_only_constrains_width",
			mode: ZoomModeFitWidth, logicalW: 1920, logicalH: 1080, deviceScale: 1.0,
			want: imgdecode.Hint{MaxWidth: 1920},
		},
		{
			name: "fit_height_single_only_constrains_height",
			mode: ZoomModeFitHeight, logicalW: 1920, logicalH: 1080, deviceScale: 1.0,
			want: imgdecode.Hint{MaxHeight: 1080},
		},
		{
			name: "manual_always_unconstrained_regardless_of_scale",
			mode: ZoomModeManual, logicalW: 1920, logicalH: 1080, deviceScale: 2.0,
			want: imgdecode.Hint{},
		},
		{
			name: "manual_book_slot_still_unconstrained",
			mode: ZoomModeManual, logicalW: 1920, logicalH: 1080, deviceScale: 1.0, bookSlot: true,
			want: imgdecode.Hint{},
		},
		{
			name: "fit_window_book_slot_halves_width_minus_gap",
			mode: ZoomModeFitWindow, logicalW: 1600, logicalH: 900, deviceScale: 1.0, bookSlot: true,
			want: imgdecode.Hint{MaxWidth: 795, MaxHeight: 900}, // (1600-imageGap)/2 = (1600-10)/2 = 795
		},
		{
			name: "fit_window_book_slot_rounds_up_fractional_pixel",
			mode: ZoomModeFitWindow, logicalW: 1601, logicalH: 900, deviceScale: 1.0, bookSlot: true,
			want: imgdecode.Hint{MaxWidth: 796, MaxHeight: 900}, // (1601-10)/2 = 795.5 -> ceil 796
		},
		{
			name: "fit_width_book_slot_with_device_scale",
			mode: ZoomModeFitWidth, logicalW: 1000, logicalH: 800, deviceScale: 1.5, bookSlot: true,
			want: imgdecode.Hint{MaxWidth: 745}, // (1000*1.5-10)/2 = (1500-10)/2 = 745
		},
		{
			name: "fit_height_book_slot_does_not_halve_height",
			mode: ZoomModeFitHeight, logicalW: 1600, logicalH: 900, deviceScale: 1.0, bookSlot: true,
			want: imgdecode.Hint{MaxHeight: 900},
		},
		{
			name: "zero_logical_size_before_first_layout_is_unconstrained",
			mode: ZoomModeFitWindow, logicalW: 0, logicalH: 0, deviceScale: 1.0,
			want: imgdecode.Hint{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decodeBudgetHint(tt.mode, devicePixels(tt.logicalW, tt.logicalH, tt.deviceScale), 0, tt.bookSlot)
			if got != tt.want {
				t.Fatalf("decodeBudgetHint(%v, %d, %d, %v, bookSlot=%v) = %+v, want %+v",
					tt.mode, tt.logicalW, tt.logicalH, tt.deviceScale, tt.bookSlot, got, tt.want)
			}
		})
	}
}
