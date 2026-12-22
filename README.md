# gwn

[![ci](https://github.com/augtheo/gwn/actions/workflows/ci.yml/badge.svg)](https://github.com/augtheo/gwn/actions/workflows/ci.yml)

A terminal workspace navigator for git worktrees, tmux sessions, and coding agents.

```
  gwn

 ╭──────────────────────────────────────────╮
 │ search workspaces...                     │
 ╰──────────────────────────────────────────╯

  myapp ▾  main ●
   feat/auth ●
   fix/typo ○
  cognite-sdk  main ○
  scripts  ○

 NORMAL  i//: search  j/k gg/G ^d/^u: move  enter/l: open  h: collapse  tab: active  ^t/^g/^f/^r: worktree/clone/fetch/review  q: quit
```

## Features

- **Vim-style modal TUI** — Normal, Insert, and Visual modes with fuzzy search and MRU ordering
- **Git worktrees & bare repos** — create (`Ctrl+T`), delete (`Ctrl+X` / `dd`), prune merged (`Ctrl+P`), sparse checkout (`Ctrl+S`), fetch (`Ctrl+F`), and clone as bare (`Ctrl+G`)
- **PR review workflow** — pick an open PR (`Ctrl+R`), check it out into a worktree, open its diff in tmux, and import review comments (`Ctrl+Y`)
- **Tmux sessions** — each workspace opens with `diff` and `shell` windows, with live session indicators and a dedicated **Active** view (`Tab`)
- **On-demand coding agents** — launch configured agents (e.g. `opencode`) into their own tmux windows from the Active view (`Ctrl+A`), with live working/idle/blocked status glyphs
- **Scriptable CLI** — `gwn open <path>` and `gwn review <path> <pr>` for tmux bindings and tools like `gh-dash`

## Requirements

- tmux 3.3+
- `git` in `PATH`
- Nix (recommended) or Go (to build from source)
- Optional:
  - A Nerd Font for icons (can be disabled in config)
  - [`gh`](https://cli.github.com/) (authenticated) for PR review (`Ctrl+R`)
  - [`hunk`](https://github.com/modem-dev/hunk) for the default `diff_command` / `review_command`

## Installation

### Nix flake (with Cachix)

Pre-built binaries for `x86_64-linux` and `aarch64-darwin` are published to `augtheo.cachix.org`.

Run directly:

```bash
nix run github:augtheo/gwn
```

Install into your profile:

```bash
cachix use augtheo   # optional: pull pre-built binary
nix profile install github:augtheo/gwn
```

Or add to Home Manager / NixOS:

```nix
# flake.nix
inputs.gwn.url = "github:augtheo/gwn";

# home.nix
home.packages = [ inputs.gwn.packages.${system}.default ];
```

### From source

```bash
git clone https://github.com/augtheo/gwn.git
cd gwn
nix build          # produces ./result/bin/gwn
# or: nix develop && go build -o gwn .
```

## Tmux integration

Add to `~/.config/tmux/tmux.conf` (or `~/.tmux.conf`) to open `gwn` in a floating popup with `Alt+P`:

```tmux
bind -n M-p display-popup \
  -E \
  -w 80% \
  -h 70% \
  -b rounded \
  -T " workspaces " \
  "gwn"
```

See [`docs/tmux.conf`](docs/tmux.conf) for the full snippet.

## Keybindings

`gwn` starts in vim-style **Normal** mode (set `vim_mode = false` in config to always type directly into search).

| Key | Action |
|-----|--------|
| `j` / `k` (`↑` / `↓`, `Ctrl+j`/`Ctrl+k`) | Move down / up (supports counts, e.g. `5j`) |
| `gg` / `G` | Jump to top / bottom |
| `Ctrl+D` / `Ctrl+U` | Half-page down / up |
| `Enter` / `l` | Open workspace, expand repo, or jump to agent window |
| `h` | Collapse worktrees or jump to parent repo |
| `Tab` | Toggle between **All** and **Active** views |
| `i` / `a` / `/` | Enter Insert mode to fuzzy-filter (`Esc` returns to Normal) |
| `V` | Visual line select (for batch fetch/delete) |
| `Ctrl+A` | Spawn a coding agent in the selected session (Active view) |
| `Ctrl+T` | Create a new worktree |
| `Ctrl+G` | Clone a remote repo as a bare repo |
| `Ctrl+F` | Fetch from `origin` |
| `Ctrl+R` | Pick and check out an open PR for review |
| `Ctrl+Y` | Import PR review comments |
| `Ctrl+S` | Edit sparse-checkout directories |
| `Ctrl+X` / `dd` | Delete worktree (or kill session in Active view) |
| `Ctrl+P` | Prune merged worktrees |
| `q` / `Ctrl+C` | Quit |

## Configuration

On first launch, `gwn` writes a default config to `~/.config/gwn/config.toml` (respecting `$XDG_CONFIG_HOME`):

```toml
scan_paths = [
  "~/projects/work",
  "~/projects/personal",
]

scan_depth         = 1
session_prefix     = ""
auto_attach_single = true
nerd_font_icons    = true
vim_mode           = true
default_git_host   = "github.com"
clone_protocol     = "https"
review_command     = "hunk diff --watch origin/main...HEAD"
review_agent_command = "opencode --prompt {prompt}"  # launched in new PR review sessions; "" disables
diff_command       = "hunk diff --watch"

[[agents]]
name    = "opencode"
command = "opencode"

[[branch_prefixes]]
path   = "~/projects/work"
prefix = "augtheo"

[appearance]
theme = "mocha"
```

## Documentation

- [Git & PR workflows](docs/workflows.md) — bare repos, worktrees, cloning, PR review, and sparse checkout
- [Sessions & coding agents](docs/agents.md) — tmux session layout, on-demand agents, and opencode status integration
- [Scripting & integrations](docs/scripting.md) — `gwn open`, `gwn review`, and `gh-dash` setup
- [Git performance](docs/git-performance.md) — optimizations for large monorepo worktrees
- [Tmux config snippet](docs/tmux.conf)

## License

[MIT](LICENSE)
