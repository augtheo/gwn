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

//go:embed gwn-agent-state.ts
var opencodeTUIPlugin string

const opencodeServerPlugin = `import { Plugin } from "@opencode/plugin"

export default Plugin.define({
  id: "gwn.agent-state.server",
  setup() {},
})
`

// InstallOpencode writes the gwn OpenCode V2 plugin directory into the user's
// global opencode plugin directory (~/.config/opencode/plugins/gwn-agent-state/),
// so opencode sessions gwn launches report their open tabs and state and accept
// focus requests. It returns the directory written. Overwritten on every install.
func InstallOpencode() (string, error) {
	pluginsDir := opencodePluginDir()
	// Remove legacy V1 single-file plugin if present.
	_ = os.Remove(filepath.Join(pluginsDir, "gwn-agent-state.js"))

	dir := filepath.Join(pluginsDir, "gwn-agent-state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	// Avoid package.json exports so OpenCode uses direct file discovery.
	// OpenCode v2.3.2 probes all four part entrypoints (server, tui, rpc,
	// gui-experimental.cjs), so stub the unused ones alongside tui.ts.
	_ = os.Remove(filepath.Join(dir, "package.json"))
	_ = os.Remove(filepath.Join(dir, "index.ts"))

	files := map[string]string{
		"server.ts":            opencodeServerPlugin,
		"rpc.ts":               "export {}\n",
		"gui-experimental.cjs": "module.exports = {}\n",
		"tui.ts":               opencodeTUIPlugin,
	}
	for name, content := range files {
		dest := filepath.Join(dir, name)
		if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
			return "", fmt.Errorf("write %s: %w", dest, err)
		}
	}
	return dir, nil
}

func opencodePluginDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "opencode", "plugins")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "opencode", "plugins")
}
