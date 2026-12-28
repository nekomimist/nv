package config

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentUpdates(t *testing.T) {
	base := Defaults()
	changes := []func(*Config){
		func(c *Config) { c.WindowWidth = 733 },
		func(c *Config) { c.RightToLeft = true },
		func(c *Config) { c.CacheSize = 7 },
		func(c *Config) { c.MouseSettings.WheelInverted = true },
		func(c *Config) { c.MouseSettings.DragThreshold = 9 },
	}
	path := filepath.Join(t.TempDir(), "設定.json")
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, edit := range changes {
		wg.Go(func() {
			next := base
			edit(&next)
			<-start
			if err := Update(path, base, next); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	c := Load(path).Config
	if c.WindowWidth != 733 || !c.RightToLeft || c.CacheSize != 7 || !c.MouseSettings.WheelInverted || c.MouseSettings.DragThreshold != 9 {
		t.Fatalf("lost concurrent edits: width=%d rtl=%t pages=%d invert=%t threshold=%d", c.WindowWidth, c.RightToLeft, c.CacheSize, c.MouseSettings.WheelInverted, c.MouseSettings.DragThreshold)
	}
}
