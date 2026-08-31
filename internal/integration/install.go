// Package integration installs editor/agent integrations that report agent
// lifecycle state back to gwn (per-window status files gwn reads to render
// idle/working/blocked on agent rows).
package integration

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed gwn-agent-state.js
var opencodePlugin string

// InstallOpencode writes the gwn opencode plugin into the user's global
// opencode plugin directory (~/.config/opencode/plugins/), so opencode
// sessions gwn launches report their state. It returns the path written.
// The plugin is overwritten on every install so upgrades are idempotent.
func InstallOpencode() (string, error) {
	dir := opencodePluginDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	dest := filepath.Join(dir, "gwn-agent-state.js")
	if err := os.WriteFile(dest, []byte(opencodePlugin), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", dest, err)
	}
	return dest, nil
}

func opencodePluginDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "opencode", "plugins")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "opencode", "plugins")
}
