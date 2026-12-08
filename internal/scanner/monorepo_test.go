package scanner

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

	wtPath, err := AddWorktree(repoPath, "main", WorktreeOptions{})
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

func initMonorepoSource(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "origin")
	files := map[string]string{
		"README.md":                   "# mono\n",
		"services/billing/main.go":    "package main\n",
		"services/auth/main.go":       "package main\n",
		"services/auth/sub/helper.go": "package sub\n",
		"libs/shared/util.go":         "package shared\n",
	}
	if out, err := exec.Command("git", "init", "-b", "main", src).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for rel, content := range files {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	cmds := [][]string{
		{"-C", src, "config", "user.email", "test@example.com"},
		{"-C", src, "config", "user.name", "Test"},
		{"-C", src, "add", "."},
		{"-C", src, "commit", "-m", "init"},
	}
	for _, args := range cmds {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return src
}

func gitWorktreeConfigGet(t *testing.T, dir, key string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "config", "--get", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestSparseCheckoutMonorepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	origin := initMonorepoSource(t)
	scanRoot := t.TempDir()

	repoPath, _, err := CloneBare(scanRoot, "mono", origin, CloneOptions{Monorepo: true})
	if err != nil {
		t.Fatalf("CloneBare: %v", err)
	}

	dirs, err := ListDirs(repoPath, "main")
	if err != nil {
		t.Fatalf("ListDirs: %v", err)
	}
	wantDirs := []string{"libs", "services", "libs/shared", "services/auth", "services/billing", "services/auth/sub"}
	if !reflect.DeepEqual(dirs, wantDirs) {
		t.Fatalf("ListDirs = %v, want %v", dirs, wantDirs)
	}

	sparseWT, err := AddWorktree(repoPath, "main", WorktreeOptions{SparsePaths: []string{"services/billing"}})
	if err != nil {
		t.Fatalf("AddWorktree(sparse): %v", err)
	}
	if _, err := os.Stat(filepath.Join(sparseWT, "README.md")); err != nil {
		t.Errorf("expected root README.md in cone sparse checkout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sparseWT, "services/billing/main.go")); err != nil {
		t.Errorf("expected services/billing/main.go in sparse checkout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sparseWT, "services/auth")); !os.IsNotExist(err) {
		t.Errorf("expected services/auth to be absent in sparse checkout, got err=%v", err)
	}
	for _, kv := range [][2]string{
		{"core.sparseCheckout", "true"},
		{"core.sparseCheckoutCone", "true"},
		{"index.sparse", "true"},
	} {
		if got := gitWorktreeConfigGet(t, sparseWT, kv[0]); got != kv[1] {
			t.Errorf("sparse worktree %s = %q, want %q", kv[0], got, kv[1])
		}
	}
	if out, err := exec.Command("git", "-C", sparseWT, "status", "--porcelain").CombinedOutput(); err != nil {
		t.Fatalf("git status in sparse worktree failed: %v\n%s", err, out)
	}

	// Forked sparse worktree with multiple paths.
	forkWT, err := AddWorktreeFrom(repoPath, "feat-auth", "main", false, WorktreeOptions{
		SparsePaths: []string{"services/auth", "libs/shared"},
	})
	if err != nil {
		t.Fatalf("AddWorktreeFrom(sparse): %v", err)
	}
	if _, err := os.Stat(filepath.Join(forkWT, "services/auth/sub/helper.go")); err != nil {
		t.Errorf("expected services/auth/sub/helper.go: %v", err)
	}
	if _, err := os.Stat(filepath.Join(forkWT, "libs/shared/util.go")); err != nil {
		t.Errorf("expected libs/shared/util.go: %v", err)
	}
	if _, err := os.Stat(filepath.Join(forkWT, "services/billing")); !os.IsNotExist(err) {
		t.Errorf("expected services/billing absent in forkWT, got err=%v", err)
	}

	// A full worktree in the same repo must not inherit sparse checkout.
	fullWT, err := AddWorktreeFrom(repoPath, "full-wt", "main", false, WorktreeOptions{})
	if err != nil {
		t.Fatalf("AddWorktreeFrom(full): %v", err)
	}
	if _, err := os.Stat(filepath.Join(fullWT, "services/billing/main.go")); err != nil {
		t.Errorf("expected services/billing/main.go in full worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fullWT, "services/auth/main.go")); err != nil {
		t.Errorf("expected services/auth/main.go in full worktree: %v", err)
	}
	if got := SparseDirs(fullWT); len(got) != 0 {
		t.Errorf("SparseDirs(fullWT) = %v, want empty", got)
	}
	if got := SparseDirs(sparseWT); !reflect.DeepEqual(got, []string{"services/billing"}) {
		t.Errorf("SparseDirs(sparseWT) = %v, want [services/billing]", got)
	}

	// Expand sparseWT to include libs/shared, then disable sparse completely.
	if err := SetSparseDirs(repoPath, sparseWT, []string{"services/billing", "libs/shared"}); err != nil {
		t.Fatalf("SetSparseDirs(expand): %v", err)
	}
	if _, err := os.Stat(filepath.Join(sparseWT, "libs/shared/util.go")); err != nil {
		t.Errorf("expected libs/shared/util.go after SetSparseDirs: %v", err)
	}
	if got := SparseDirs(sparseWT); !reflect.DeepEqual(got, []string{"libs/shared", "services/billing"}) {
		t.Errorf("SparseDirs after expand = %v, want [libs/shared services/billing]", got)
	}

	if err := SetSparseDirs(repoPath, sparseWT, nil); err != nil {
		t.Fatalf("SetSparseDirs(disable): %v", err)
	}
	if _, err := os.Stat(filepath.Join(sparseWT, "services/auth/main.go")); err != nil {
		t.Errorf("expected services/auth/main.go after disabling sparse: %v", err)
	}
	if got := SparseDirs(sparseWT); len(got) != 0 {
		t.Errorf("SparseDirs after disable = %v, want empty", got)
	}
}

func TestSparseCheckoutStandardBareRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	origin := initMonorepoSource(t)
	scanRoot := t.TempDir()

	// Non-monorepo bare clone (extensions.worktreeConfig not set yet).
	repoPath, _, err := CloneBare(scanRoot, "plain", origin, CloneOptions{})
	if err != nil {
		t.Fatalf("CloneBare: %v", err)
	}

	wtPath, err := AddWorktree(repoPath, "main", WorktreeOptions{SparsePaths: []string{"libs/shared"}})
	if err != nil {
		t.Fatalf("AddWorktree(sparse on standard bare): %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "libs/shared/util.go")); err != nil {
		t.Errorf("expected libs/shared/util.go: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "services")); !os.IsNotExist(err) {
		t.Errorf("expected services absent, got err=%v", err)
	}
	if out, err := exec.Command("git", "-C", wtPath, "status", "--porcelain").CombinedOutput(); err != nil {
		t.Fatalf("git status failed: %v\n%s", err, out)
	}
}

func TestDeleteBranch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	origin := initSourceRepo(t)
	scanRoot := t.TempDir()

	repoPath, _, err := CloneBare(scanRoot, "repo", origin, CloneOptions{})
	if err != nil {
		t.Fatalf("CloneBare: %v", err)
	}

	wtPath, err := AddWorktreeFrom(repoPath, "feat-x", "main", false, WorktreeOptions{})
	if err != nil {
		t.Fatalf("AddWorktreeFrom: %v", err)
	}
	if err := RemoveWorktree(repoPath, wtPath); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	if err := DeleteBranch(repoPath, "feat-x"); err != nil {
		t.Fatalf("DeleteBranch(feat-x): %v", err)
	}

	// Re-creating a worktree with the same branch name must now succeed.
	wtPath2, err := AddWorktreeFrom(repoPath, "feat-x", "main", false, WorktreeOptions{})
	if err != nil {
		t.Fatalf("AddWorktreeFrom(recreate feat-x): %v", err)
	}
	if err := RemoveWorktree(repoPath, wtPath2); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}

	// Default branches and detached HEAD are never deleted.
	bareDir := filepath.Join(repoPath, ".bare")
	for _, protected := range []string{"main", "master", "HEAD (detached)", ""} {
		if err := DeleteBranch(repoPath, protected); err != nil {
			t.Errorf("DeleteBranch(%q): unexpected err %v", protected, err)
		}
	}
	if !refExists(bareDir, "refs/heads/main") {
		t.Errorf("expected refs/heads/main to still exist")
	}
}
