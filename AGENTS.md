# Agents guide for gwn

Context for AI agents (Claude Code, OpenCode, etc.) working in this repo.

## What this is

`gwn` is a Go TUI application. It is a single binary with no server component. The source is small and self-contained. Dependencies are vendored under `vendor/`.

## Project layout

```
main.go                        entry point — calls cmd.Execute()
cmd/
  root.go                      default command: scan → TUI
  open.go                      `gwn open <path>` subcommand
  integration.go               `gwn integration install opencode` subcommand
internal/
  config/config.go             TOML config struct, XDG path resolution, default writer
  scanner/git.go               Workspace type, git repo detection, worktree listing
  scanner/scanner.go           Parallel directory scan over configured paths
  state/state.go               JSON state persistence, atomic write, flock
  tmux/client.go               Thin os/exec wrappers for tmux commands
  tmux/session.go              Session naming, OpenWorkspace, SpawnAgent, AgentKey
  integration/install.go       Embeds + installs the opencode plugin
  integration/gwn-agent-state.js  opencode plugin: lifecycle events → status files
  ui/app.go                    bubbletea Model — all TUI logic lives here
  ui/styles.go                 lipgloss styles (catppuccin mocha palette) and icons
docs/tmux.conf                 tmux keybinding snippet for the user to copy
flake.nix                      Nix package + devShell
vendor/                        Vendored Go dependencies (do not edit manually)
```

## How to build

```bash
nix develop          # enter the dev shell (provides go, gopls, golangci-lint)
go build ./...       # compile
go vet ./...         # lint
```

Or build the Nix package directly:

```bash
nix build
./result/bin/gwn --help
```

## Dependency management

Dependencies are vendored. After any `go get` or `go.mod` change:

```bash
go mod tidy
go mod vendor
```

The flake uses `vendorHash = null` because the `vendor/` directory is committed. Do not change this to a hash.

## Key design decisions

**Session layout: diff + shell + on-demand agents.** `tmux.PrepareOpen` gives a freshly created session exactly two windows: `diff` (window 1, runs `cfg.ReviewCommand`/`cfg.DiffCommand`) and `shell` (window 2, selected on open). No agent starts automatically. Agents are launched on demand from the active view via `Ctrl+A`, which opens a picker of the configured `[[agents]]` (`config.Agent`: `name` + `command`). Picking one calls `tmux.SpawnAgent` to create a new window named after the agent (`tmux.AgentWindowName` bare-names it, `-2`/`-3` on collision) with `GWN_AGENT_KEY` injected into its environment, then jumps to it via `tmux.JumpToWindow`. gwn persists nothing about agents — the tmux window *is* the record; the next scan rediscovers it.

**Agent windows are "not fixed" windows.** `ui.ScanAgents` lists every session's windows in one call (`tmux.ListAllWindows`, i.e. `list-windows -a`) and treats every window that isn't `diff` or `shell` as an agent; `cmd/root.go` uses it at startup and the UI on each resource tick. Since gwn only ever creates `diff`, `shell`, and agent windows, this is exact. Results hang off `Workspace.Agents` / `WorktreeInfo.Agents` (`scanner.AgentWindow`: session, index, name, state) and render as indented, jumpable sub-rows under each session row in the **active view only** (`buildActiveFiltered`). Selecting an agent row (`openSelected` → `jumpToAgent`) drops you into that specific tmux window. `listItem.agentIdx` (-1 = not an agent row) carries this; every non-agent `listItem` literal must set `agentIdx: -1`.

The old `editor`/`assistant`/`assistant_rules` config fields are now inert (nothing auto-launches an assistant), left in the struct only so existing `config.toml` files still decode.

**No network calls except explicit user actions.** All git introspection (worktree listing, branch detection) is local, via `git worktree list --porcelain` and `git show-ref`. The `go-git` library is imported but only used for `PlainOpen` to detect if a directory is a git repo. The deliberate exceptions are `Ctrl+G` (`scanner.CloneBare`, shells out to `git clone`/`fetch`/`ls-remote`), `Ctrl+F` (`scanner.Fetch`, shells out to `git fetch`), and `Ctrl+R` (`scanner.ListOpenPRs`/`scanner.CheckoutPR`, shell out to `gh pr list` and `git fetch origin pull/<n>/head`; `scanner.SyncPR` fast-forwards an already-existing PR worktree) — all explicitly triggered by the user, never automatic. In particular, `AddWorktree` never fetches on its own; it only looks at already-fetched `refs/remotes/origin/*` and, after `Ctrl+R`, `refs/heads/pr-<n>`.

**Bare repo + worktree layout.** A workspace directory can optionally be `<repo>/.bare` (a bare git dir) plus one subdirectory per worktree (`<repo>/<branch>`). `scanner.bareGitDir` detects this. Because `scanDir` only reads one level per scan root and skips dotfiles, worktree subdirectories nested this way are never independently rescanned as duplicate top-level entries — this is why the layout exists (see `AddWorktree`/`CloneBare` in `scanner/git.go`). Plain (non-bare) repos still get worktrees created as sibling directories (`<repo>-<branch>`), which *can* show up as duplicate top-level entries since they live at the same scan depth as the original repo.

**Startup avoids subprocesses.** Each process spawn costs ~20ms on macOS, so the blocking startup path (`runTUI` → `scanner.Scan` → `reconcile`) runs no `git` commands: `.bare` detection, `gwn.monorepo`, and worktree listing read git's admin files directly (`internal/scanner/gitfs.go`), falling back to the git CLI for layouts they don't understand. tmux state comes from a single `list-windows -a`; per-session memory/CPU (a `ps` walk) is hidden by default and only computed while shown (`Ctrl+O` toggles `Model.showResources`; `show_resources = true` in config turns it on at launch). Per-worktree status (`AnnotateWorktree`) runs in the background with 3 git calls per worktree (`status`, one `for-each-ref` using `%(ahead-behind:HEAD)`, one `config --get-regexp`), capped at NumCPU concurrent, with a legacy fallback for git < 2.41 or unborn HEADs. `GWN_TRACE=1 gwn` prints phase timings to stderr; `GWN_TRACE=exit gwn` also runs all annotations synchronously and exits, for headless benchmarking.

**Tmux interaction is purely via the CLI.** No tmux socket library. `os/exec` wrapping `tmux` subcommands is sufficient and more stable across tmux versions.

**State is keyed by absolute path.** When updating state, always use `filepath.Abs` first. The state file is written atomically (write to `.tmp`, then `os.Rename`).

**Expansion state in the TUI is keyed by workspace path**, not by list index. Indices change when the fuzzy filter query changes; paths do not. The `Model.expanded` field is `map[string]bool`.

**Session naming.** `tmux.SessionName(prefix, path)` uses `filepath.Base(path)` and sanitizes to `[a-zA-Z0-9-]`. For worktrees, `tmux.WorktreeSessionName(prefix, repoName, branch)` concatenates and sanitizes — it does not use `filepath.Base` because branch names can contain `/`.

**Claude Code turn-state hints.** `scanner.ClaudeState` (`Workspace.ClaudeState` / `WorktreeInfo.ClaudeState`) reflects whether the Claude Code session in a workspace is `running`, `waiting` (Claude responded, your turn), or needs `attention` (permission prompt / idle nudge). This is read at scan time from `$XDG_DATA_HOME/gwn/claude-status/<path-with-/-replaced-by-_>.json` (see `readClaudeState` in `scanner/git.go`) — gwn itself never writes these files. They're produced by Claude Code hooks (`UserPromptSubmit`/`Stop`/`Notification`/`SessionEnd`) configured outside this repo, in the `augtheo/dotfiles` `home/programs/claude-code.nix` module (`gwnClaudeStatus` script, branch `claude-status-hint`). Changing the file naming/location or the JSON `state` values needs a matching change on both sides.

Per-agent status is wired via an integration contract. `scanner.AgentWindow.State` is filled from `$XDG_DATA_HOME/gwn/agent-status/<key>.json`, where `<key>` is `tmux.AgentKey(session, window)` = `"<session>__<window>"`. gwn injects that key into each spawned agent window's environment as `GWN_AGENT_KEY` (`tmux.SpawnAgent` → `NewWindow -e`), and an integration writes the status file under the same key — so N agents in one worktree each report independently (no path collision). The bundled producer is an opencode plugin (`internal/integration/gwn-agent-state.js`, embedded and installed by `gwn integration install opencode` into `~/.config/opencode/plugins/`) that maps opencode lifecycle events to states: `session.idle`→`waiting`, `permission.asked`/`session.error`→`attention`, `message.updated`/`permission.replied`/`tool.execute.before`→`running`. The reader is `scanner.ReadAgentState`; agent rows refresh on the 5s resource tick (`scanAgents`/`applyAgents`), and a `running` agent keeps the spinner animating (`anyAgentRunning`). Claude Code has no per-window producer yet, so claude agent rows render and jump but show no state glyph until one exists (its key would be the same `session__window` scheme).

## Adding a new config field

1. Add the field to `Config` in `internal/config/config.go` with a `toml` tag.
2. Set a sensible default in `defaults()`.
3. Use it wherever needed. The config is passed through from `cmd/root.go` into the scanner/UI/tmux layers.

## Adding a new tmux command

Add a thin wrapper in `internal/tmux/client.go` following the existing pattern (`exec.Command("tmux", ...)` + error return). Keep business logic in `session.go`, not `client.go`.

## Changing the TUI

All bubbletea logic is in `internal/ui/app.go`. The model fields are:

- `all []scanner.Workspace` — full unfiltered list from the scanner
- `filtered []listItem` — current view after fuzzy filter + worktree expansion
- `expanded map[string]bool` — which repo paths have their worktrees shown
- `cursor int` — index into `filtered`

`refilter()` rebuilds `filtered` from `all` + current query + `expanded`. It is called on every keystroke that changes the search input, and after every `toggleExpand()`. Keep it fast — it runs on the hot path.

Styles are all in `internal/ui/styles.go`. The palette is catppuccin mocha hardcoded as lipgloss colors. To change a color, edit the `col*` vars there.
