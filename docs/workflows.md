# Git & PR Workflows

## Creating worktrees

Select any git repo (or one of its worktrees) and press `Ctrl+T` to create a new worktree. Type a branch name and hit `Enter`:

- If the branch already exists locally, it is checked out into the new worktree.
- Else if it exists on `origin` (already fetched, e.g. via `Ctrl+F`), a local branch is created tracking it (`git worktree add --track -b <branch> ... origin/<branch>`).
- Otherwise a new branch is created off the current `HEAD`.

If a `branch_prefixes` rule matches the repo, the prompt is pre-filled with `<prefix>/`. Full branch names (including `/`) are preserved as git refs; only the filesystem directory name is flattened (`/` and other non-alphanumeric characters become `-`).

Where the new worktree lands depends on the repo's layout:

- **Bare repos** get worktrees nested inside, at `<repo>/<flattened-branch>`.
- **Plain repos** get a sibling directory named `<repo>-<flattened-branch>`. Because this sibling lives at the same scan depth as the repo itself, it can show up as its own top-level entry in addition to being nested under the repo.

To fetch new branches from `origin`, select a repo (or multiple repos in Visual mode `V`) and press `Ctrl+F`. Fetching is always explicit — `Ctrl+T` never makes network calls on its own.

## Cloning repos (bare + worktrees)

Press `Ctrl+G` from anywhere in the list and type a repo to clone:

- `owner/repo` — uses `default_git_host` from config (defaults to `github.com`)
- `host/owner/repo` — any host
- a full `git@...` or `https://...` URL — used as-is

Shorthand forms use `clone_protocol` (`https` by default, or `ssh`).

`gwn` clones the repo as a **bare** repo into `<repo-name>/.bare`, configures the `origin` fetch refspec, detects the default branch, and prompts you to create the first worktree. The target `scan_path` is chosen by matching the repo's owner against your configured `scan_paths` by directory name (case-insensitively), falling back to the first `scan_path`.

Because `gwn` scans one level deep and skips dotfiles, worktrees nested inside `<repo>/` never appear as duplicate top-level entries.

## Reviewing a PR

Select a bare repo and press `Ctrl+R`:

1. `gwn` lists open PRs via `gh pr list` (with fuzzy filtering, direct PR number/URL checkout, and GitHub search).
2. Pressing `Enter` fetches the PR head (`git fetch origin pull/<n>/head:pr-<n>`) and creates a worktree for it.
3. The tmux session opens with its `diff` window running `review_command` (default: `hunk diff --watch origin/main...HEAD`).
4. It also gets a review agent window running `review_agent_command` (default: `opencode --prompt {prompt}`), selected on open. `{prompt}` is replaced with the shell-quoted `review_prompt`, which by default asks the agent to review PR #`{pr}` using the `code-review` skill. Set `review_agent_command = ""` to disable. This only happens when the session is first created; reopening an existing session doesn't spawn another agent.

Press `Ctrl+Y` on a PR worktree to run `review_import_command` and import GitHub review comments into the active review session.

## Sparse checkout

For large monorepos, press `Ctrl+S` on a worktree to edit its sparse-checkout directories, or toggle sparse checkout when creating/reviewing worktrees. See [git-performance.md](git-performance.md) for details on how `gwn` keeps monorepo worktree operations fast.
