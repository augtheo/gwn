# Git performance in a worktree workflow

`gwn` organizes repositories as a bare git dir with one linked worktree per branch or pull request. Small repos stay fast with default Git settings, so `gwn` leaves them alone. Monorepos do not. Cloning pulls gigabytes of history, creating a worktree writes tens of thousands of files to disk, and `git status` stalls because it has to stat every directory.

This doc covers the Git optimizations `gwn` applies for monorepos and the ones still on the backlog.

## Bare layout and cloning

Every repo `gwn` clones lands at `<repo>/.bare` with worktrees as sibling directories inside `<repo>/`. That keeps worktrees grouped under one directory and out of the top-level scanner.

When monorepo mode is toggled on in the clone form, `gwn` runs `git clone --bare --filter=blob:none`. Git downloads all commits and tree objects, then skips file blobs until a worktree actually checks them out. Local commands like `git log`, `git merge-base`, `git for-each-ref`, and `git ls-tree` still run with zero network traffic. The tradeoff is that checking out a new path or running `git blame` across untouched parts of the tree hits the network on first read.

Plain `git clone --bare` has an annoying quirk. It writes remote branches into `refs/heads/*` and does not set a `remote.origin.fetch` refspec, so later `git fetch` calls do not update `refs/remotes/origin/*`. Previously `gwn` fixed that by setting `remote.origin.fetch`, running a second `git fetch origin`, and calling `git ls-remote --symref` to find the default branch. That meant three network round-trips per clone. Now `gwn` seeds `refs/remotes/origin/*` locally from the freshly cloned `refs/heads/*` via `git update-ref --stdin` and reads the default branch from `.bare/HEAD` with `git symbolic-ref --short HEAD`. Cloning takes one network call.

## Repo-level Git config

Monorepo clones get a fixed set of config keys written into `.bare/config`, plus `gwn.monorepo=true` so `gwn` recognizes them on later scans. These are intentionally not exposed as per-repo toggles in `config.toml`, and there is no retroactive optimize command. Deleting and re-cloning a monorepo is cheap with a blobless clone, and keeping config lean matters more.

Here is what `OptimizeMonorepo` sets and why each key earns its spot:

- `feature.manyFiles = true` turns on `index.version = 4` for a prefix-compressed index, `core.untrackedCache = true` so `git status` skips unchanged directories, and `index.skipHash = true` to avoid hashing the index on every read and write.
- `core.fsmonitor = true` enables Git's built-in FSEvents daemon on macOS. `git status` and `git diff` ask the daemon which paths changed instead of scanning the filesystem. This also speeds up `gwn`'s background dirty checks.
- `checkout.workers = 0` parallelizes `git worktree add` and `git checkout` across all CPU cores instead of running single-threaded.
- `fetch.parallel = 0` parallelizes submodule and multi-remote fetches across cores.
- `core.commitGraph = true`, `fetch.writeCommitGraph = true`, and `gc.writeCommitGraph = true` keep a serialized commit graph up to date. `git log` and `git merge-base --is-ancestor`, which `gwn` calls to detect merged and pushed worktrees, stop walking raw commit objects.
- `core.multiPackIndex = true` and `core.multiPackIndexBitmaps = true` speed up object lookups across multiple packfiles.
- `remote.origin.tagOpt = --no-tags` stops `git fetch` from pulling thousands of CI and release tags on every `Ctrl+F`.
- `extensions.worktreeConfig = true` with `core.repositoryformatversion = 1` gives each linked worktree its own `config.worktree` file so per-worktree settings do not collide.

Two worktree edge cases come up in practice and are handled in code. First, once `extensions.worktreeConfig = true` is set on a bare repo, `core.bare = true` in `.bare/config` leaks into every linked worktree and breaks commands with "must be run in a work tree". `ensureWorktreeConfig` unsets `core.bare` from the shared config and writes `core.bare = true` into `.bare/config.worktree` instead. Second, `fsmonitor--daemon` runs one background process per worktree and can linger or hold handles when a worktree disappears. `RemoveWorktree` and `RemoveWorkspace` run `git fsmonitor--daemon stop` before removing the directory.

`OptimizeMonorepo` also runs `git maintenance start` on a best-effort basis. On macOS this registers `launchd` jobs that run `prefetch`, `commit-graph`, `loose-objects`, `incremental-repack`, and `pack-refs` in the background. `RemoveWorkspace` runs `git maintenance unregister` when deleting a repo.

## Sparse checkout and sparse index

Even with parallel checkout and blobless clones, checking out a whole monorepo when you only care about one service wastes time and disk. `gwn` supports cone-mode sparse checkouts on demand via `Ctrl+S` in the branch picker, the fork prompt, the PR picker, and on existing worktrees in the main list.

When creating a sparse worktree, `gwn` runs four steps:

```sh
git -C <gitDir> worktree add --no-checkout <dest> <branch>
git -C <dest> sparse-checkout init --cone --sparse-index
git -C <dest> sparse-checkout set -- <dirs...>
git -C <dest> checkout
```

`--no-checkout` prevents Git from materializing the full tree before shrinking it. `--cone` keeps root-level files like `Makefile`, `go.mod`, or `flake.nix` along with every file under the chosen directories. `--sparse-index` is what makes the index fast. Without it, Git still stores an entry for every file in the monorepo even when only one directory is on disk. With a sparse index, unexpanded directories collapse into single tree entries so `git status`, `git add`, and `git commit` scale with the size of the checked-out service instead of the whole repo.

Because `extensions.worktreeConfig = true` is enabled before setup, each worktree in the same bare repo can check out a different set of directories, or stay full. One worktree can have `services/billing`, another can have `services/auth` and `libs/shared`, and a third can be a full checkout.

The directory picker lists paths directly from Git tree objects using `git ls-tree -z -r -d --name-only <ref>`, sorted shallowest-first. It never downloads blobs and works before any worktree exists. On an existing worktree, `Ctrl+S` opens the same picker pre-checked from `git sparse-checkout list`. Confirming with no directories selected runs `git sparse-checkout disable` and restores a full working tree.

## Future optimizations

These are not built yet and will be added as real bottlenecks show up.

**Reftable backend on monorepo clones.** Git 2.45+ supports `--ref-format=reftable` on `git clone`. Instead of storing thousands of remote branches as loose files under `.bare/refs/`, Git stores them in an indexed binary table. That speeds up `git fetch --prune`, `git for-each-ref`, and branch deletion in repos with heavy branch churn, with no extra config.

**Fewer Git subprocesses during worktree annotation.** `AnnotateWorktree` currently spawns around seven `git` commands per worktree on every refresh: `status`, `log`, two `show-ref` calls, two `merge-base` calls, `config` checks, and `sparse-checkout list`. Switching dirty, upstream, pushed, and remote-missing checks to a single `git status --porcelain=v2 --branch` call will cut that process count roughly in half.

**Pre-selecting PR directories in `Ctrl+R`.** Right now checking out a sparse PR means manually searching for the directories that PR touches. `gh pr view <n> --json files` already returns the changed file paths, so `gwn` could pre-check their parent directories in the sparse picker automatically.

**Keeping Spotlight out of monorepo worktrees.** On macOS, `mds_stores` starts indexing every new worktree as soon as files hit disk. Writing an empty `.metadata_never_index` file in the monorepo container directory during `CloneBare` stops that with zero config.

**Warming build and dependency caches.** Once Git checkout is fast, cold `node_modules`, `target/`, or `.venv` directories become the real wait on a fresh worktree. Rather than adding hook config to `config.toml`, a repo-local executable script such as `<repo>/.gwn-post-create` could run APFS copy-on-write clones like `cp -cR ../main/node_modules ./node_modules` or `direnv allow`.

**Narrow fetch refspecs.** If `Ctrl+F` is still slow in a monorepo with thousands of stale remote branches, narrowing `remote.origin.fetch` to the default branch plus a user's branch prefix such as `+refs/heads/<user>/*:refs/remotes/origin/<user>/*` avoids negotiating every branch on the remote. `CheckoutPR` already fetches `pull/<n>/head` directly, so PR reviews keep working.
