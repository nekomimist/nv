package main

import (
	"os"

	"nv/internal/config"
)

type Config = config.Config
type ConfigLoadResult = config.Result
type MouseSettings = config.MouseSettings

const (
	SortNatural    = config.SortNatural
	SortSimple     = config.SortSimple
	SortEntryOrder = config.SortEntryOrder
	defaultWidth   = config.DefaultWidth
	minWidth       = config.MinWidth
)

func defaultConfig() Config        { return config.Defaults() }
func getConfigPath() string        { return config.Path() }
func loadConfig() ConfigLoadResult { return loadConfigFromPath(config.Path()) }

func loadConfigFromPath(path string) ConfigLoadResult {
	result := config.Load(path)
	if result.Status == "Default" {
		infoKV("config", "config_not_found", "path", path, "reason", "use_defaults")
	} else if !result.HasError {
		infoKV("config", "config_loaded", "path", path)
	}
	for _, warning := range result.Warnings {
		warnKV("config", "config_invalid", "path", path, "error", warning, "reason", "use_defaults")
	}
	return result
}

func saveConfigToPath(cfg Config, path string) error {
	if err := config.Save(cfg, path); err != nil {
		return err
	}
	infoKV("config", "config_saved", "path", path)
	return nil
}

func (g *Game) writeSettings(cfg Config) error {
	path := g.settingsPath()
	if g.configStatus.Status == "" {
		return saveConfigToPath(cfg, path)
	}
	// Keep the complete, editable template on first launch.
	if g.configStatus.Status == "Default" {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return saveConfigToPath(cfg, path)
		}
	}
	return config.Update(path, g.configStatus.Config, cfg)
}

// getSortMethodName returns the human-readable name of a sort method
func getSortMethodName(sortMethod int) string {
	strategy := GetSortStrategy(sortMethod)
	return strategy.Name()
}
