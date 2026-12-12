package main

import (
	"errors"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func idleTestGame() *Game {
	cfg := defaultConfig()
	g := &Game{
		config: cfg, zoomState: NewZoomState(),
		imageManager:   &stubImageManager{paths: []ImagePath{{Path: "test.png"}}},
		displayContent: &DisplayContent{LeftImage: viewportPage(800, 600), Metadata: DisplayMetadata{LeftPage: 1, ActualImages: 1, TotalPages: 1}},
	}
	g.renderer = NewRenderer(g)
	g.keybindingManager = NewKeybindingManager(cfg.Keybindings)
	g.mousebindingManager = NewMousebindingManager(cfg.Mousebindings, cfg.MouseSettings)
	g.inputHandler = NewInputHandler(g, g, g.keybindingManager, g.mousebindingManager)
	return g
}

// Include the normal keyboard and mouse fast path, window state checks,
// and the decision to skip a frame after a dialog has been closed.
func BenchmarkIdleViewer(b *testing.B) {
	g := idleTestGame()
	g.uiController = NewUIController(g)
	screen := ebiten.NewImage(800, 600)
	b.Cleanup(screen.Deallocate)
	g.uiController.Update()
	g.Draw(screen)
	b.ReportAllocs()
	for b.Loop() {
		if err := g.Update(); err != nil {
			b.Fatal(err)
		}
		g.Draw(screen)
	}
}

func TestGUI_LazyViewerUI(t *testing.T) {
	for _, mode := range []string{"settings", "help", "failure"} {
		t.Run(mode, func(t *testing.T) {
			g := idleTestGame()
			g.layoutWithScale(720, 496, 1.5)
			screen := ebiten.NewImage(1080, 744)
			t.Cleanup(screen.Deallocate)
			g.updateUI()
			g.Draw(screen)
			if g.uiController != nil || g.renderer.overlayFont != nil {
				t.Fatal("plain image initialized the UI")
			}
			g.showOverlayMessage("message")
			g.updateUI()
			g.Draw(screen)
			if g.uiController != nil || g.renderer.overlayFont == nil {
				t.Fatal("HUD should only initialize the font")
			}
			g.showOverlayMessage("")
			switch mode {
			case "settings":
				g.ToggleSettings()
			case "help":
				g.ToggleHelp()
			case "failure":
				g.displayContent.LeftImage = newFailedDisplayImage("bad.jpg", errors.New("broken"))
			}
			g.updateUI()
			c := g.uiController
			if c == nil || !c.NeedsRedraw() {
				t.Fatal("first visible widget did not request a draw")
			}
			g.Draw(screen)
			switch mode {
			case "settings":
				if c.settingsScroller == nil || !c.lastSettingsVisible {
					t.Fatal("missing settings")
				}
				g.ToggleSettings()
			case "help":
				if !c.lastHelpVisible || c.lastHelpLayoutWidth != 1080 {
					t.Fatal("help did not use physical width")
				}
				g.ToggleHelp()
			case "failure":
				if c.errorWindows[0].window == nil {
					t.Fatal("missing error card")
				}
				g.displayContent.LeftImage = viewportPage(800, 600)
			}
			g.updateUI()
			g.Draw(screen)
			g.updateUI()
			if c.NeedsRedraw() || c.hasVisibleUI() || c.HasFocus() {
				t.Fatal("hidden widgets stayed active")
			}
			g.ToggleSettings()
			g.updateUI()
			g.Draw(screen)
			if c != g.uiController || !c.lastSettingsVisible {
				t.Fatal("lost controller on reopen")
			}
			g.ToggleSettings()
			g.updateUI()
			g.Draw(screen)
		})
	}
}
