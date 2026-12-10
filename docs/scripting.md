# Scripting & External Integrations

## CLI subcommands

Open a specific workspace without the TUI (creates the tmux session if needed and switches to it):

```bash
gwn open ~/projects/augtheo/myapp
```

Check out and open a PR non-interactively (same flow as `Ctrl+R`; reattaches if already checked out):

```bash
gwn review ~/projects/work/cli 13824
```

`<path>` is the bare-repo container directory that `gwn` scans, not a worktree path.

## `gh-dash` integration

[`gh-dash`](https://github.com/dlvhdr/gh-dash) pairs well with `gwn review` — use `gh-dash` to find PRs and bind a key to open them in `gwn`:

```yaml
repoPaths:
  "your-org/cli": "~/projects/work/cli"

keybindings:
  prs:
    - key: R
      name: gwn review
      command: gwn review {{.RepoPath}} {{.PrNumber}}
```
