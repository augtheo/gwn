# Sessions & Coding Agents

## Session layout

When you open a workspace:

1. If a tmux session for that workspace already exists, `gwn` switches to it.
2. Otherwise, `gwn` creates a new session with two base windows:
   - Window 1 `diff` — runs `review_command` for PR worktrees (opened via `Ctrl+R`), or `diff_command` otherwise
   - Window 2 `shell` — a plain shell (selected on open)
   - For PR worktrees only, a review agent window running `review_agent_command` (selected on open instead of `shell`) — see [workflows.md](workflows.md#reviewing-a-pr)

Session names are derived from the directory name (or `reponame-branchname` for worktrees), with non-alphanumeric characters replaced by `-`.

State (session names, last-accessed times) is persisted at `~/.local/share/gwn/state.json` (respecting `$XDG_DATA_HOME`).

## On-demand agents

Press `Tab` to switch to the **Active** view, then press `Ctrl+A` on a session to open a picker of your configured `[[agents]]`:

```toml
[[agents]]
name    = "opencode"
command = "opencode"
```

Selecting an agent spawns a new tmux window named after the agent (with `-2`, `-3`, … on collision) and jumps straight to it. Agent windows appear as indented, jumpable sub-rows under their session in the Active view.

## Agent status integration

Agent sub-rows can display a live status glyph — **working**, **idle** (your turn), or **blocked** (waiting on permission or errored) — when the agent reports its state back to `gwn`.

For [opencode](https://opencode.ai), `gwn` ships a bundled plugin. Install or upgrade it with:

```bash
gwn integration install opencode
```

This writes `gwn-agent-state.js` into `~/.config/opencode/plugins/` (respecting `$XDG_CONFIG_HOME`).

### How it works

When `gwn` spawns an agent window, it injects `GWN_AGENT_KEY=<session>__<window>` into that window's environment. The plugin writes the agent's current state to `~/.local/share/gwn/agent-status/<key>.json` (respecting `$XDG_DATA_HOME`), and `gwn` reads it back on its 5s refresh tick. Because the key includes the window name, multiple agents in the same worktree report independently. If `GWN_AGENT_KEY` is unset, the plugin is a no-op.
