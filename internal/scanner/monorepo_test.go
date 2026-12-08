package scanner

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initSourceRepo(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "origin")
	cmds := [][]string{
		{"init", "-b", "main", src},
		{"-C", src, "config", "user.email", "test@example.com"},
		{"-C", src, "config", "user.name", "Test"},
		{"-C", src, "commit", "--allow-empty", "-m", "init"},
	}
	for _, args := range cmds {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return src
}

func gitConfigGet(t *testing.T, dir, key string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "config", "--local", "--get", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestCloneBareMonorepo(t *testing.T) {
	// Isolate HOME so `git maintenance start` never touches the user's real config.
	t.Setenv("HOME", t.TempDir())

	origin := initSourceRepo(t)
	scanRoot := t.TempDir()

	repoPath, branch, err := CloneBare(scanRoot, "mono", origin, CloneOptions{Monorepo: true})
	if err != nil {
		t.Fatalf("CloneBare(Monorepo: true): %v", err)
	}
	if branch != "main" {
		t.Fatalf("defaultBranch = %q, want %q", branch, "main")
	}

	bareDir := filepath.Join(repoPath, ".bare")
	for _, kv := range monorepoGitConfig {
		if got := gitConfigGet(t, bareDir, kv[0]); got != kv[1] {
			t.Errorf("config %s = %q, want %q", kv[0], got, kv[1])
		}
	}
	if got := gitConfigGet(t, bareDir, "remote.origin.partialclonefilter"); got != "blob:none" {
		t.Errorf("remote.origin.partialclonefilter = %q, want %q", got, "blob:none")
	}

	ws := Rescan(repoPath)
	if !ws.IsBare || !ws.IsMonorepo {
		t.Fatalf("Rescan: IsBare=%v IsMonorepo=%v, want both true", ws.IsBare, ws.IsMonorepo)
	}

	branches, err := ListBranches(repoPath)
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	if len(branches) == 0 || branches[0].Name != "main" {
		t.Fatalf("ListBranches = %+v, want main", branches)
	}

	wtPath, err := AddWorktree(repoPath, "main")
	if err != nil {
		t.Fatalf("AddWorktree: %v", err)
	}
	if out, err := exec.Command("git", "-C", wtPath, "status", "--porcelain").CombinedOutput(); err != nil {
		t.Fatalf("git status in monorepo worktree failed: %v\n%s", err, out)
	}
	if err := RemoveWorktree(repoPath, wtPath); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
}

func TestCloneBareStandard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	origin := initSourceRepo(t)
	scanRoot := t.TempDir()

	repoPath, _, err := CloneBare(scanRoot, "plain", origin, CloneOptions{})
	if err != nil {
		t.Fatalf("CloneBare: %v", err)
	}

	ws := Rescan(repoPath)
	if !ws.IsBare {
		t.Fatalf("Rescan: IsBare=%v, want true", ws.IsBare)
	}
	if ws.IsMonorepo {
		t.Fatalf("Rescan: IsMonorepo=true, want false")
	}
	if got := gitConfigGet(t, filepath.Join(repoPath, ".bare"), "core.fsmonitor"); got != "" {
		t.Errorf("core.fsmonitor = %q, want unset", got)
	}
}
