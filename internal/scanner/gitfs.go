package scanner

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	gitconfig "github.com/go-git/go-git/v5/plumbing/format/config"
)

// Spawning a process costs ~20ms on macOS, which dominated startup when the
// scan ran a few git commands per repo. The helpers here read git's on-disk
// admin files directly for the hot scan path and fall back to the git CLI
// when the layout is anything other than the plain cases they understand.

// isGitDir reports whether dir looks like a git directory (bare repo or
// .git dir): it has a HEAD file plus objects/ and refs/ directories.
func isGitDir(dir string) bool {
	if fi, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil || fi.IsDir() {
		return false
	}
	for _, sub := range []string{"objects", "refs"} {
		if fi, err := os.Stat(filepath.Join(dir, sub)); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// adminDir resolves the git directory for path: path itself if it is a git
// dir (bare), or path/.git if that is a directory. ok is false for linked
// worktrees (.git is a file) and anything else, so callers fall back to git.
func adminDir(path string) (string, bool) {
	if isGitDir(path) {
		return path, true
	}
	dotgit := filepath.Join(path, ".git")
	if fi, err := os.Stat(dotgit); err == nil && fi.IsDir() && isGitDir(dotgit) {
		return dotgit, true
	}
	return "", false
}

// readConfigBool reads a boolean key (section.name) from the repo config in
// gitDir. ok is false if the config can't be read or parsed.
func readConfigBool(gitDir, section, name string) (val, ok bool) {
	data, err := os.ReadFile(filepath.Join(gitDir, "config"))
	if err != nil {
		return false, false
	}
	cfg := gitconfig.New()
	if err := gitconfig.NewDecoder(bytes.NewReader(data)).Decode(cfg); err != nil {
		return false, false
	}
	if !cfg.HasSection(section) {
		return false, true
	}
	opts := cfg.Section(section).Options
	if !opts.Has(name) {
		return false, true
	}
	return parseGitBool(opts.Get(name)), true
}

func parseGitBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// readHeadBranch parses a HEAD file: the short branch name for a symbolic
// ref to refs/heads/*, or "HEAD (detached)" for a raw commit id.
func readHeadBranch(headFile string) (string, bool) {
	data, err := os.ReadFile(headFile)
	if err != nil {
		return "", false
	}
	head := strings.TrimSpace(string(data))
	if ref, ok := strings.CutPrefix(head, "ref: "); ok {
		return strings.TrimPrefix(ref, "refs/heads/"), true
	}
	return "HEAD (detached)", true
}

// listWorktreesFS mirrors `git worktree list --porcelain` (minus the bare
// entry) by reading gitDir/worktrees/*/{gitdir,HEAD}. ok is false when
// anything is unexpected, so the caller can fall back to the git CLI.
func listWorktreesFS(repoPath string) ([]WorktreeInfo, bool) {
	gitDir, ok := adminDir(repoPath)
	if !ok {
		return nil, false
	}
	bare := gitDir == repoPath
	if !bare {
		if v, ok := readConfigBool(gitDir, "core", "bare"); !ok || v {
			return nil, false
		}
	}

	var worktrees []WorktreeInfo
	if !bare {
		branch, ok := readHeadBranch(filepath.Join(gitDir, "HEAD"))
		if !ok {
			return nil, false
		}
		worktrees = append(worktrees, WorktreeInfo{Path: repoPath, Branch: branch})
	}

	entries, err := os.ReadDir(filepath.Join(gitDir, "worktrees"))
	if err != nil && !os.IsNotExist(err) {
		return nil, false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		admin := filepath.Join(gitDir, "worktrees", e.Name())
		data, err := os.ReadFile(filepath.Join(admin, "gitdir"))
		if err != nil {
			return nil, false
		}
		dotgit := strings.TrimSpace(string(data))
		if !filepath.IsAbs(dotgit) {
			dotgit = filepath.Join(admin, dotgit)
		}
		branch, ok := readHeadBranch(filepath.Join(admin, "HEAD"))
		if !ok {
			return nil, false
		}
		worktrees = append(worktrees, WorktreeInfo{Path: filepath.Dir(filepath.Clean(dotgit)), Branch: branch})
	}
	return worktrees, true
}
