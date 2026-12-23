package scanner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
)

type WorkspaceType string

const (
	TypePlain    WorkspaceType = "plain"
	TypeGitRepo  WorkspaceType = "git_repo"
	TypeWorktree WorkspaceType = "worktree"
)

type Workspace struct {
	Path      string
	Name      string
	Type      WorkspaceType
	Branch    string
	Worktrees []WorktreeInfo
	// IsBare is true for the <repo>/.bare container layout, where Path itself
	// holds no working tree — only its Worktrees are actually checked out.
	IsBare     bool
	IsMonorepo bool
	// set after reconcile with state
	TmuxSession string
	HasSession  bool
	MemoryBytes uint64
	CPUPercent  float64
	// ClaudeState is the last known turn state of a Claude Code session
	// running at Path, reported via hooks. Only meaningful when HasSession.
	ClaudeState ClaudeState
	// Agents are the agent tmux windows currently live in this workspace's
	// session (empty unless HasSession). Populated at reconcile time from
	// tmux, not persisted.
	Agents []AgentWindow
}

type WorktreeInfo struct {
	Path        string
	Branch      string
	TmuxSession string
	HasSession  bool
	MemoryBytes uint64
	CPUPercent  float64
	// Dirty is true if the worktree has uncommitted changes (tracked or untracked).
	Dirty bool
	// MergedLocal is true if HEAD is an ancestor of the repo's local main/master branch.
	MergedLocal bool
	// PushedRemote is true if HEAD has reached origin/<branch>.
	PushedRemote bool
	// RemoteMissing is true when refs/remotes/origin/<branch> no longer
	// exists locally — the branch was deleted on the remote (e.g. after a
	// PR was merged and the remote branch was cleaned up). Always false
	// for pr-<n> branches (they never had a remote tracking ref).
	RemoteMissing bool
	// LastCommit is the commit time of HEAD, used as a "last worked on" signal.
	LastCommit time.Time
	// ClaudeState is the last known turn state of a Claude Code session
	// running at Path, reported via hooks. Only meaningful when HasSession.
	ClaudeState ClaudeState
	// SparseDirs lists the cone directories checked out when sparse-checkout
	// is enabled on this worktree; empty means a full checkout.
	SparseDirs []string
	// Agents are the agent tmux windows currently live in this worktree's
	// session (empty unless HasSession). Populated at reconcile time from
	// tmux, not persisted.
	Agents []AgentWindow
}

// AgentSession is one open session/tab inside an agent window (e.g. an
// opencode TUI tab), reported by the agent's status integration.
type AgentSession struct {
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	State  ClaudeState `json:"state"`
	Active bool        `json:"active"`
}

// AgentWindow is one agent tmux window live in a workspace's session — a
// window gwn spawned via the agent picker. Index is its tmux window index
// (the jump target); Name is its window name (the display label and jump
// key); Title is the pane title the agent program set for itself (e.g.
// opencode's "OC | <task>" summary), used as the display label. State is the
// agent's turn state (idle/done/blocked), left empty until a per-window
// status producer exists. Sessions lists open tabs reported by the agent
// integration, and Socket is the local Unix socket path used to focus one.
type AgentWindow struct {
	Session  string
	Index    int
	Name     string
	Title    string
	State    ClaudeState
	Socket   string
	Sessions []AgentSession
}

type BranchInfo struct {
	Name       string
	Remote     bool
	CheckedOut bool
}

// ClaudeState is a Claude Code session's last reported turn state, written by
// hooks (see the "agent" tmux window convention in internal/tmux/session.go)
// to a per-path status file that gwn reads at scan time.
type ClaudeState string

const (
	ClaudeStateNone      ClaudeState = ""
	ClaudeStateRunning   ClaudeState = "running"
	ClaudeStateWaiting   ClaudeState = "waiting"
	ClaudeStateAttention ClaudeState = "attention"
)

// claudeStatusDir mirrors the XDG data dir resolution in internal/state, and
// must match the directory the "gwn-claude-status" hook script writes to.
func claudeStatusDir() string {
	return filepath.Join(gwnDataDir(), "claude-status")
}

// agentStatusDir is where integrations (e.g. the opencode plugin) write
// per-agent-window status files. Each file is named <GWN_AGENT_KEY>.json,
// where the key is tmux.AgentKey(session, window) — the same key gwn injects
// into an agent window's environment when it spawns it.
func agentStatusDir() string {
	return filepath.Join(gwnDataDir(), "agent-status")
}

func gwnDataDir() string {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, _ := os.UserHomeDir()
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "gwn")
}

// AgentStatus is the parsed payload written by an agent integration under
// $XDG_DATA_HOME/gwn/agent-status/<GWN_AGENT_KEY>.json.
type AgentStatus struct {
	State    ClaudeState
	Socket   string
	Sessions []AgentSession
}

func normalizeAgentState(s string) ClaudeState {
	switch ClaudeState(s) {
	case ClaudeStateRunning, ClaudeStateWaiting, ClaudeStateAttention:
		return ClaudeState(s)
	default:
		return ClaudeStateNone
	}
}

// ReadAgentStatus reads the status, IPC socket path, and open sessions an
// integration last wrote for the agent window identified by key
// (tmux.AgentKey(session, window)). Absent, unreadable, or malformed files
// degrade to an empty AgentStatus.
func ReadAgentStatus(key string) AgentStatus {
	file := filepath.Join(agentStatusDir(), key+".json")
	data, err := os.ReadFile(file)
	if err != nil {
		return AgentStatus{}
	}
	var v struct {
		State    string `json:"state"`
		Socket   string `json:"socket"`
		Sessions []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			State  string `json:"state"`
			Active bool   `json:"active"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return AgentStatus{}
	}
	out := AgentStatus{
		State:  normalizeAgentState(v.State),
		Socket: v.Socket,
	}
	for _, s := range v.Sessions {
		if s.ID == "" {
			continue
		}
		out.Sessions = append(out.Sessions, AgentSession{
			ID:     s.ID,
			Title:  s.Title,
			State:  normalizeAgentState(s.State),
			Active: s.Active,
		})
	}
	return out
}

// ReadAgentState reads the status an integration last wrote for the agent
// window identified by key (tmux.AgentKey(session, window)).
func ReadAgentState(key string) ClaudeState {
	return ReadAgentStatus(key).State
}

// FocusAgentSession asks a running agent TUI plugin (listening on socketPath)
// to switch its active tab/route to sessionID. Best-effort with a short timeout
// so a stale or dead socket never blocks jumping to the tmux window.
func FocusAgentSession(socketPath, sessionID string) error {
	if socketPath == "" || sessionID == "" {
		return nil
	}
	conn, err := net.DialTimeout("unix", socketPath, 200*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(300 * time.Millisecond))

	payload, err := json.Marshal(struct {
		Focus string `json:"focus"`
	}{Focus: sessionID})
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return err
	}
	_, _ = bufio.NewReader(conn).ReadString('\n')
	return nil
}

// readClaudeState reads the status file a Claude Code hook last wrote for
// path, if any. Absent, unreadable, or unrecognized files all mean "no
// known state" rather than an error — the hook simply may never have fired.
func readClaudeState(path string) ClaudeState {
	file := filepath.Join(claudeStatusDir(), strings.ReplaceAll(path, "/", "_")+".json")
	data, err := os.ReadFile(file)
	if err != nil {
		return ClaudeStateNone
	}
	var v struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return ClaudeStateNone
	}
	switch ClaudeState(v.State) {
	case ClaudeStateRunning, ClaudeStateWaiting, ClaudeStateAttention:
		return ClaudeState(v.State)
	default:
		return ClaudeStateNone
	}
}

// Rescan re-detects a single workspace at path, refreshing its branch and
// worktree list after an external change (e.g. a newly created worktree).
func Rescan(path string) Workspace {
	return detectWorkspace(path)
}

var worktreePathUnsafe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizePathSegment(s string) string {
	return strings.Trim(worktreePathUnsafe.ReplaceAllString(s, "-"), "-")
}

// bareGitDir returns path's ".bare" subdirectory if it holds a bare git repo,
// used for the <repo>/.bare + <repo>/<branch> worktree layout.
func bareGitDir(path string) (string, bool) {
	dir := filepath.Join(path, ".bare")
	if !isGitDir(dir) {
		return "", false
	}
	return dir, true
}

type WorktreeOptions struct {
	SparsePaths []string
}

func cleanSparsePaths(paths []string) []string {
	var out []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, "/")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// SparseDirs returns the cone directories currently configured for
// worktreePath, or nil if sparse-checkout is not enabled.
func SparseDirs(worktreePath string) []string {
	out, err := exec.Command("git", "-C", worktreePath, "config", "--bool", "--get", "core.sparseCheckout").Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return nil
	}
	return sparseCheckoutList(worktreePath)
}

func sparseCheckoutList(worktreePath string) []string {
	listOut, err := exec.Command("git", "-C", worktreePath, "sparse-checkout", "list").Output()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, line := range strings.Split(strings.TrimSpace(string(listOut)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			dirs = append(dirs, line)
		}
	}
	return dirs
}

// SetSparseDirs updates the sparse-checkout cone directories for an existing
// worktree. Passing an empty slice disables sparse-checkout (restoring a full
// working tree).
func SetSparseDirs(repoPath, worktreePath string, paths []string) error {
	cleaned := cleanSparsePaths(paths)
	if len(cleaned) == 0 {
		if len(SparseDirs(worktreePath)) == 0 {
			return nil
		}
		if out, err := exec.Command("git", "-C", worktreePath, "sparse-checkout", "disable").CombinedOutput(); err != nil {
			return fmt.Errorf("git sparse-checkout disable: %s", cleanGitOutput(out, err))
		}
		return nil
	}

	if err := ensureWorktreeConfig(repoPath); err != nil {
		return err
	}
	if len(SparseDirs(worktreePath)) == 0 {
		if out, err := exec.Command("git", "-C", worktreePath, "sparse-checkout", "init", "--cone", "--sparse-index").CombinedOutput(); err != nil {
			return fmt.Errorf("git sparse-checkout init: %s", cleanGitOutput(out, err))
		}
	}
	setArgs := append([]string{"-C", worktreePath, "sparse-checkout", "set", "--"}, cleaned...)
	if out, err := exec.Command("git", setArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("git sparse-checkout set: %s", cleanGitOutput(out, err))
	}
	return nil
}

func applySparseCheckout(gitDir, dest string, paths []string) error {
	cleanup := func() {
		_ = exec.Command("git", "-C", dest, "fsmonitor--daemon", "stop").Run()
		_ = exec.Command("git", "-C", gitDir, "worktree", "remove", "--force", dest).Run()
	}

	if out, err := exec.Command("git", "-C", dest, "sparse-checkout", "init", "--cone", "--sparse-index").CombinedOutput(); err != nil {
		cleanup()
		return fmt.Errorf("git sparse-checkout init: %s", cleanGitOutput(out, err))
	}
	setArgs := append([]string{"-C", dest, "sparse-checkout", "set", "--"}, paths...)
	if out, err := exec.Command("git", setArgs...).CombinedOutput(); err != nil {
		cleanup()
		return fmt.Errorf("git sparse-checkout set: %s", cleanGitOutput(out, err))
	}
	if out, err := exec.Command("git", "-C", dest, "checkout").CombinedOutput(); err != nil {
		cleanup()
		return fmt.Errorf("git checkout: %s", cleanGitOutput(out, err))
	}
	return nil
}

// AddWorktree creates a new git worktree for branch under repoPath. If branch
// already exists locally, it's checked out as-is. Else if it exists on the
// "origin" remote (already fetched — this never touches the network), a new
// local branch is created tracking it. Otherwise a new branch is created off
// HEAD. If repoPath uses the <repo>/.bare layout, the worktree is nested at
// <repoPath>/<branch>; otherwise it's a sibling directory named
// <repo>-<branch>. It returns the new worktree's path.
//
// If a worktree for branch already exists at the expected destination (e.g. a
// PR reviewed earlier via CheckoutPR), AddWorktree is idempotent and just
// returns its path rather than erroring — this lets callers like Ctrl+R and
// `gwn review` reattach instead of failing on repeat invocations.
func AddWorktree(repoPath, branch string, opts WorktreeOptions) (string, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return "", fmt.Errorf("branch name required")
	}

	gitDir, dest := worktreeGitDirAndDest(repoPath, branch)

	if _, err := os.Stat(dest); err == nil {
		for _, wt := range listWorktrees(gitDir) {
			if wt.Branch == branch && samePath(wt.Path, dest) {
				return dest, nil
			}
		}
		return "", fmt.Errorf("%s already exists", dest)
	}

	sparsePaths := cleanSparsePaths(opts.SparsePaths)
	if len(sparsePaths) > 0 {
		if err := ensureWorktreeConfig(repoPath); err != nil {
			return "", err
		}
	}

	args := []string{"-C", gitDir, "worktree", "add"}
	if len(sparsePaths) > 0 {
		args = append(args, "--no-checkout")
	}
	switch {
	case refExists(gitDir, "refs/heads/"+branch):
		args = append(args, dest, branch)
	case refExists(gitDir, "refs/remotes/origin/"+branch):
		args = append(args, "--track", "-b", branch, dest, "origin/"+branch)
	default:
		args = append(args, "-b", branch, dest)
	}

	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git worktree add: %s", cleanGitOutput(out, err))
	}
	if len(sparsePaths) > 0 {
		if err := applySparseCheckout(gitDir, dest, sparsePaths); err != nil {
			return "", err
		}
	}
	return dest, nil
}

// AddWorktreeFrom creates newBranch as a new local branch starting at baseBranch
// and checks it out in a new worktree. baseRemote selects origin/baseBranch as
// the start point; the new branch itself is local and does not track the base.
func AddWorktreeFrom(repoPath, newBranch, baseBranch string, baseRemote bool, opts WorktreeOptions) (string, error) {
	newBranch = strings.TrimSpace(newBranch)
	baseBranch = strings.TrimSpace(baseBranch)
	if newBranch == "" {
		return "", fmt.Errorf("branch name required")
	}
	if baseBranch == "" {
		return "", fmt.Errorf("base branch required")
	}

	gitDir, dest := worktreeGitDirAndDest(repoPath, newBranch)
	if _, err := os.Stat(dest); err == nil {
		for _, wt := range listWorktrees(gitDir) {
			if wt.Branch == newBranch && samePath(wt.Path, dest) {
				return dest, nil
			}
		}
		return "", fmt.Errorf("%s already exists", dest)
	}

	sparsePaths := cleanSparsePaths(opts.SparsePaths)
	if len(sparsePaths) > 0 {
		if err := ensureWorktreeConfig(repoPath); err != nil {
			return "", err
		}
	}

	baseRef := baseBranch
	if baseRemote {
		baseRef = "origin/" + baseBranch
	}
	args := []string{"-C", gitDir, "worktree", "add"}
	if len(sparsePaths) > 0 {
		args = append(args, "--no-checkout")
	}
	args = append(args, "-b", newBranch, dest, baseRef)
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git worktree add: %s", cleanGitOutput(out, err))
	}
	if len(sparsePaths) > 0 {
		if err := applySparseCheckout(gitDir, dest, sparsePaths); err != nil {
			return "", err
		}
	}
	return dest, nil
}

// ListDirs lists directories in ref directly from the git tree (no checkout or
// blob download, so it works on bare and blobless partial clones). Results are
// ordered shallowest-first, then alphabetically.
func ListDirs(repoPath, ref string) ([]string, error) {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}

	resolved := resolveTreeRef(gitDir, ref)
	out, err := exec.Command("git", "-C", gitDir, "ls-tree", "-z", "-r", "-d", "--name-only", resolved).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %s", resolved, cleanGitOutput(out, err))
	}

	var dirs []string
	for _, raw := range bytes.Split(out, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		dirs = append(dirs, string(raw))
	}
	sort.Slice(dirs, func(i, j int) bool {
		di, dj := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/")
		if di != dj {
			return di < dj
		}
		return dirs[i] < dirs[j]
	})
	return dirs, nil
}

func resolveTreeRef(gitDir, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "HEAD"
	}
	switch {
	case refExists(gitDir, "refs/heads/"+ref):
		return "refs/heads/" + ref
	case refExists(gitDir, "refs/remotes/origin/"+ref):
		return "refs/remotes/origin/" + ref
	case refExists(gitDir, "refs/remotes/"+ref):
		return "refs/remotes/" + ref
	case exec.Command("git", "-C", gitDir, "rev-parse", "--verify", "--quiet", ref+"^{tree}").Run() == nil:
		return ref
	default:
		return "HEAD"
	}
}

func worktreeGitDirAndDest(repoPath, branch string) (gitDir, dest string) {
	gitDir = repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
		dest = filepath.Join(repoPath, sanitizePathSegment(branch))
	} else {
		dest = filepath.Join(filepath.Dir(repoPath), filepath.Base(repoPath)+"-"+sanitizePathSegment(branch))
	}
	return gitDir, dest
}

// ListBranches returns local and already-fetched origin branches that can be
// used as AddWorktree inputs. Remote branches are reported without the
// "origin/" prefix, matching AddWorktree's branch parameter.
func ListBranches(repoPath string) ([]BranchInfo, error) {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}

	local, err := listRefs(gitDir, "refs/heads/")
	if err != nil {
		return nil, err
	}
	remote, err := listRefs(gitDir, "refs/remotes/origin/")
	if err != nil {
		return nil, err
	}

	var branches []BranchInfo
	seen := make(map[string]bool)
	checkedOut := make(map[string]bool)
	for _, wt := range listWorktrees(gitDir) {
		checkedOut[wt.Branch] = true
	}
	for _, name := range local {
		branches = append(branches, BranchInfo{Name: name, CheckedOut: checkedOut[name]})
		seen[name] = true
	}
	for _, name := range remote {
		if name == "HEAD" || seen[name] {
			continue
		}
		branches = append(branches, BranchInfo{Name: name, Remote: true})
	}
	return branches, nil
}

func listRefs(gitDir, prefix string) ([]string, error) {
	out, err := exec.Command("git", "-C", gitDir, "for-each-ref", "--format=%(refname)", prefix).Output()
	if err != nil {
		return nil, fmt.Errorf("git for-each-ref %s: %w", prefix, err)
	}
	var refs []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		refs = append(refs, strings.TrimPrefix(line, prefix))
	}
	return refs, nil
}

// RemoveWorktree removes the worktree at worktreePath from repoPath (its
// .bare dir if bare-structured, otherwise the repo itself). git refuses this
// if the worktree has uncommitted or untracked changes, which surfaces here
// as an error rather than being force-removed.
func RemoveWorktree(repoPath, worktreePath string) error {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}

	_ = exec.Command("git", "-C", worktreePath, "fsmonitor--daemon", "stop").Run()

	out, err := exec.Command("git", "-C", gitDir, "worktree", "remove", worktreePath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git worktree remove: %s", cleanGitOutput(out, err))
	}
	return nil
}

// DeleteBranch force-deletes the local branch ref from repoPath (its .bare dir
// if bare-structured, otherwise the repo itself). Default branches (main,
// master), detached HEAD, and already-absent refs are skipped as no-ops.
func DeleteBranch(repoPath, branch string) error {
	branch = strings.TrimSpace(branch)
	switch branch {
	case "", "main", "master", "HEAD (detached)":
		return nil
	}

	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}
	if !refExists(gitDir, "refs/heads/"+branch) {
		return nil
	}

	out, err := exec.Command("git", "-C", gitDir, "branch", "-D", branch).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git branch -D %s: %s", branch, cleanGitOutput(out, err))
	}
	return nil
}

// RemoveWorkspace deletes an entire workspace from disk: its whole directory,
// not just one linked worktree. For a git repo, any linked worktrees are
// force-removed first (they may live outside ws.Path, e.g. the non-bare
// "<repo>-<branch>" sibling layout, so they'd otherwise be left orphaned
// pointing at a .git that no longer exists); ws.Path itself is then removed
// with the rest (bare container, or the repo's own working tree). Callers
// are expected to have already surfaced any dirty/unpushed worktrees to the
// user for confirmation, since this proceeds regardless.
func RemoveWorkspace(ws Workspace) error {
	gitDir := ws.Path
	if dir, ok := bareGitDir(ws.Path); ok {
		gitDir = dir
	}
	for _, wt := range ws.Worktrees {
		_ = exec.Command("git", "-C", wt.Path, "fsmonitor--daemon", "stop").Run()
		if wt.Path == ws.Path {
			continue // the main worktree is removed along with ws.Path itself
		}
		out, err := exec.Command("git", "-C", gitDir, "worktree", "remove", "--force", wt.Path).CombinedOutput()
		if err != nil {
			return fmt.Errorf("git worktree remove --force %s: %s", wt.Path, cleanGitOutput(out, err))
		}
	}
	if ws.Type == TypeGitRepo {
		_ = exec.Command("git", "-C", gitDir, "maintenance", "unregister").Run()
	}
	if err := os.RemoveAll(ws.Path); err != nil {
		return fmt.Errorf("remove %s: %w", ws.Path, err)
	}
	return nil
}

// samePath reports whether a and b refer to the same location, resolving
// symlinks (e.g. macOS's /tmp -> /private/tmp) when possible so paths built
// independently (git's worktree list output vs. a freshly Join'd dest) still
// compare equal.
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return ra == rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func refExists(gitDir, ref string) bool {
	cmd := exec.Command("git", "-C", gitDir, "show-ref", "--verify", "--quiet", ref)
	return cmd.Run() == nil
}

// Fetch runs `git fetch origin` for repoPath (its .bare dir if bare-structured,
// otherwise the repo itself), updating remote-tracking refs so branches
// pushed elsewhere (CI, dependabot, teammates) become visible to AddWorktree.
func Fetch(repoPath string) error {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}

	out, err := exec.Command("git", "-C", gitDir, "fetch", "--prune", "origin").CombinedOutput()
	if err != nil {
		return fmt.Errorf("git fetch: %s", cleanGitOutput(out, err))
	}
	return nil
}

// PRInfo is a single open pull request, as shown in the Ctrl+R picker.
type PRInfo struct {
	Number int
	Title  string
	Author string
}

// remoteSlug derives "owner/repo" from the origin remote URL, so gh commands
// can target the right repo explicitly rather than relying on gh's own
// cwd-based detection (which is untested against the .bare layout).
func remoteSlug(gitDir string) (string, error) {
	out, err := exec.Command("git", "-C", gitDir, "remote", "get-url", "origin").Output()
	if err != nil {
		return "", fmt.Errorf("git remote get-url origin: %w", err)
	}
	url := strings.TrimSuffix(strings.TrimSpace(string(out)), "/")
	url = strings.TrimSuffix(url, ".git")
	parts := strings.Split(url, "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("can't parse remote url %q", url)
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1], nil
}

var (
	prNumberPattern = regexp.MustCompile(`^#?(\d+)$`)
	prURLPattern    = regexp.MustCompile(`^https?://[^/\s]+/[^/\s]+/[^/\s]+/pull/(\d+)(?:[/?#].*)?$`)
)

// ParsePRNumber extracts a positive PR number from inputs like "123", "#123",
// or a GitHub PR URL. Returns (0, false) for general search queries.
func ParsePRNumber(input string) (int, bool) {
	s := strings.TrimSpace(input)
	if s == "" {
		return 0, false
	}
	var raw string
	if m := prNumberPattern.FindStringSubmatch(s); m != nil {
		raw = m[1]
	} else if m := prURLPattern.FindStringSubmatch(s); m != nil {
		raw = m[1]
	} else {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func prRepoSlug(repoPath string) (string, error) {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}
	return remoteSlug(gitDir)
}

func parsePRList(out []byte) ([]PRInfo, error) {
	var raw []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parse gh pr list output: %w", err)
	}

	prs := make([]PRInfo, len(raw))
	for i, r := range raw {
		prs[i] = PRInfo{Number: r.Number, Title: r.Title, Author: r.Author.Login}
	}
	return prs, nil
}

// ListOpenPRs fetches open pull requests for repoPath's origin remote via the
// gh CLI. Like CloneBare/Fetch, this is an explicit user-triggered network
// call (see AGENTS.md's "no network calls" exceptions).
func ListOpenPRs(repoPath string) ([]PRInfo, error) {
	slug, err := prRepoSlug(repoPath)
	if err != nil {
		return nil, err
	}

	out, err := exec.Command("gh", "pr", "list", "--repo", slug, "--json", "number,title,author", "--limit", "100").Output()
	if err != nil {
		return nil, fmt.Errorf("gh pr list: %w", err)
	}
	return parsePRList(out)
}

// SearchPRs searches open pull requests for repoPath's origin remote on GitHub
// using `gh pr list --search`. Explicit user-triggered network call.
func SearchPRs(repoPath, query string) ([]PRInfo, error) {
	slug, err := prRepoSlug(repoPath)
	if err != nil {
		return nil, err
	}

	out, err := exec.Command("gh", "pr", "list", "--repo", slug, "--search", query, "--json", "number,title,author", "--limit", "50").Output()
	if err != nil {
		return nil, fmt.Errorf("gh pr list --search: %w", err)
	}
	return parsePRList(out)
}

// CheckoutPR makes PR number n available as a worktree and returns its path
// and the "pr-<n>" branch name sessions are named after.
//
// If the PR's worktree directory already exists, it's reused as-is (even if
// its branch was switched since, e.g. by `gh pr checkout`) and synced=true
// is returned so the caller can SyncPR it. Otherwise the PR head is fetched
// into refs/heads/pr-<n> and a fresh worktree is added for it. If pr-<n> is
// checked out in some other worktree, that one is reused.
func CheckoutPR(repoPath string, n int, opts WorktreeOptions) (dest, branch string, existing bool, err error) {
	branch = fmt.Sprintf("pr-%d", n)
	gitDir, dest := worktreeGitDirAndDest(repoPath, branch)

	for _, wt := range listWorktrees(gitDir) {
		if samePath(wt.Path, dest) || wt.Branch == branch {
			return wt.Path, branch, true, nil
		}
	}

	refspec := fmt.Sprintf("pull/%d/head:%s", n, branch)
	out, err := exec.Command("git", "-C", gitDir, "fetch", "origin", refspec, "--force").CombinedOutput()
	if err != nil {
		return "", "", false, fmt.Errorf("git fetch %s: %s", refspec, cleanGitOutput(out, err))
	}
	dest, err = AddWorktree(repoPath, branch, opts)
	return dest, branch, false, err
}

// SyncPR fetches PR n's latest head and fast-forwards the worktree at dest to
// it. It refuses (with an error) rather than clobbering local commits or a
// dirty tree.
func SyncPR(dest string, n int) error {
	refspec := fmt.Sprintf("pull/%d/head", n)
	if out, err := exec.Command("git", "-C", dest, "fetch", "origin", refspec).CombinedOutput(); err != nil {
		return fmt.Errorf("git fetch %s: %s", refspec, cleanGitOutput(out, err))
	}
	if exec.Command("git", "-C", dest, "merge-base", "--is-ancestor", "HEAD", "FETCH_HEAD").Run() != nil {
		return fmt.Errorf("opened existing %s without updating: HEAD has diverged from PR #%d", filepath.Base(dest), n)
	}
	if out, err := exec.Command("git", "-C", dest, "merge", "--ff-only", "FETCH_HEAD").CombinedOutput(); err != nil {
		return fmt.Errorf("opened existing %s without updating: %s", filepath.Base(dest), cleanGitOutput(out, err))
	}
	return nil
}

var PRBranchPattern = regexp.MustCompile(`^pr-(\d+)$`)

// ReviewWindow reports the command the "diff" window should run for branch:
// reviewCmd with "{pr}" substituted for the PR number, derived from the
// "pr-<n>" naming convention CheckoutPR creates. Returns "" for a non-PR
// branch, meaning the caller should fall back to its default diff command.
func ReviewWindow(branch, reviewCmd string) (cmd string) {
	match := PRBranchPattern.FindStringSubmatch(branch)
	if match == nil {
		return ""
	}
	return strings.ReplaceAll(reviewCmd, "{pr}", match[1])
}

func cleanGitOutput(out []byte, err error) string {
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		msg = err.Error()
	}
	return msg
}

// ResolveCloneSource turns a user-provided clone target into a git clone URL,
// a repo name, and the owner (used to pick which scan_path to clone into —
// see CloneBare). Accepted forms: "owner/repo" (uses defaultHost),
// "host/owner/repo", or a full "git@..."/"https://..." URL. protocol controls
// the URL built for the shorthand forms ("https" or "ssh"); it's ignored for
// forms that already spell out a full URL.
func ResolveCloneSource(input, defaultHost, protocol string) (url string, name string, owner string, err error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", "", fmt.Errorf("repo required")
	}
	if defaultHost == "" {
		defaultHost = "github.com"
	}
	if protocol == "" {
		protocol = "https"
	}

	if strings.Contains(input, "://") || strings.HasPrefix(input, "git@") {
		name, owner = repoNameAndOwnerFromURL(input)
		return input, name, owner, nil
	}

	trimmed := strings.TrimSuffix(strings.TrimSuffix(input, "/"), ".git")
	parts := strings.Split(trimmed, "/")

	var host, repo string
	switch len(parts) {
	case 2:
		host, owner, repo = defaultHost, parts[0], parts[1]
	case 3:
		host, owner, repo = parts[0], parts[1], parts[2]
	default:
		return "", "", "", fmt.Errorf("can't parse %q — expected owner/repo, host/owner/repo, or a full git URL", input)
	}
	if owner == "" || repo == "" {
		return "", "", "", fmt.Errorf("can't parse %q — expected owner/repo, host/owner/repo, or a full git URL", input)
	}

	if protocol == "ssh" {
		return fmt.Sprintf("git@%s:%s/%s.git", host, owner, repo), repo, owner, nil
	}
	return fmt.Sprintf("https://%s/%s/%s.git", host, owner, repo), repo, owner, nil
}

// repoNameAndOwnerFromURL extracts the repo name and owner from a full
// "git@host:owner/repo.git" or "https://host/owner/repo.git" URL.
func repoNameAndOwnerFromURL(url string) (name string, owner string) {
	url = strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git")
	// Split on both '/' and ':' so "git@host:owner/repo" and
	// "https://host/owner/repo" are handled the same way.
	segs := strings.FieldsFunc(url, func(r rune) bool { return r == '/' || r == ':' })
	switch len(segs) {
	case 0:
		return "", ""
	case 1:
		return segs[0], ""
	default:
		return segs[len(segs)-1], segs[len(segs)-2]
	}
}

type CloneOptions struct {
	Monorepo bool
}

var monorepoGitConfig = [][2]string{
	{"core.repositoryformatversion", "1"},
	{"extensions.worktreeConfig", "true"},
	{"feature.manyFiles", "true"},
	{"core.fsmonitor", "true"},
	{"checkout.workers", "0"},
	{"fetch.parallel", "0"},
	{"core.commitGraph", "true"},
	{"fetch.writeCommitGraph", "true"},
	{"gc.writeCommitGraph", "true"},
	{"core.multiPackIndex", "true"},
	{"core.multiPackIndexBitmaps", "true"},
	{"remote.origin.tagOpt", "--no-tags"},
	{"gwn.monorepo", "true"},
}

// ensureWorktreeConfig enables extensions.worktreeConfig=true so per-worktree
// settings (like sparse-checkout) don't collide across linked worktrees. For
// bare repos it moves core.bare=true into the bare dir's own config.worktree
// per git-worktree(1), otherwise core.bare leaks into every linked worktree.
func ensureWorktreeConfig(repoPath string) error {
	gitDir := repoPath
	isBare := false
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
		isBare = true
	}

	for _, kv := range [][2]string{
		{"core.repositoryformatversion", "1"},
		{"extensions.worktreeConfig", "true"},
	} {
		if out, err := exec.Command("git", "-C", gitDir, "config", kv[0], kv[1]).CombinedOutput(); err != nil {
			return fmt.Errorf("git config %s: %s", kv[0], cleanGitOutput(out, err))
		}
	}

	if isBare {
		_ = exec.Command("git", "-C", gitDir, "config", "--unset", "core.bare").Run()
		if out, err := exec.Command("git", "-C", gitDir, "config", "--worktree", "core.bare", "true").CombinedOutput(); err != nil {
			return fmt.Errorf("git config --worktree core.bare: %s", cleanGitOutput(out, err))
		}
	}
	return nil
}

// OptimizeMonorepo writes repo-level performance git config (fsmonitor,
// manyFiles, commitGraph, parallel checkout, worktreeConfig) and marks the
// repo with gwn.monorepo=true. Background git maintenance is started on a
// best-effort basis.
func OptimizeMonorepo(repoPath string) error {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}

	for _, kv := range monorepoGitConfig {
		if out, err := exec.Command("git", "-C", gitDir, "config", kv[0], kv[1]).CombinedOutput(); err != nil {
			return fmt.Errorf("git config %s: %s", kv[0], cleanGitOutput(out, err))
		}
	}

	if err := ensureWorktreeConfig(repoPath); err != nil {
		return err
	}

	// Best-effort: scheduler backends (launchd/systemd/cron) may be unavailable
	// in minimal or sandboxed environments.
	_ = exec.Command("git", "-C", gitDir, "maintenance", "start").Run()
	return nil
}

func isMonorepo(gitDir string) bool {
	if dir, ok := adminDir(gitDir); ok {
		if v, ok := readConfigBool(dir, "gwn", "monorepo"); ok {
			return v
		}
	}
	out, err := exec.Command("git", "-C", gitDir, "config", "--bool", "--get", "gwn.monorepo").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// CloneBare clones url as a bare repo into <scanRoot>/<name>/.bare and fixes
// up the origin fetch refspec so `git fetch` behaves normally afterward
// (plain `git clone --bare` doesn't wire this up). It returns the new repo's
// container path and the remote's default branch.
func CloneBare(scanRoot, name, url string, opts CloneOptions) (repoPath string, defaultBranch string, err error) {
	repoPath = filepath.Join(scanRoot, name)
	bareDir := filepath.Join(repoPath, ".bare")
	if _, err := os.Stat(repoPath); err == nil {
		return "", "", fmt.Errorf("%s already exists", repoPath)
	}

	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		return "", "", fmt.Errorf("mkdir %s: %w", repoPath, err)
	}

	cloneArgs := []string{"clone", "--bare"}
	if opts.Monorepo {
		cloneArgs = append(cloneArgs, "--filter=blob:none")
	}
	cloneArgs = append(cloneArgs, url, bareDir)
	if out, err := exec.Command("git", cloneArgs...).CombinedOutput(); err != nil {
		os.RemoveAll(repoPath)
		return "", "", fmt.Errorf("git clone: %s", cleanGitOutput(out, err))
	}

	refspec := "+refs/heads/*:refs/remotes/origin/*"
	if out, err := exec.Command("git", "-C", bareDir, "config", "remote.origin.fetch", refspec).CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("git config remote.origin.fetch: %s", cleanGitOutput(out, err))
	}
	if opts.Monorepo {
		if err := OptimizeMonorepo(repoPath); err != nil {
			return "", "", err
		}
	}
	if err := seedOriginRefs(bareDir); err != nil {
		return "", "", err
	}

	branch := bareHeadBranch(bareDir)
	if branch == "" {
		branch = "main"
	}

	return repoPath, branch, nil
}

// seedOriginRefs creates refs/remotes/origin/* locally from the freshly cloned
// refs/heads/* so callers see remote-tracking refs immediately without a second
// network fetch after `git clone --bare`.
func seedOriginRefs(bareDir string) error {
	out, err := exec.Command("git", "-C", bareDir, "for-each-ref",
		"--format=create refs/remotes/origin/%(refname:lstrip=2) %(objectname)",
		"refs/heads/").Output()
	if err != nil {
		return fmt.Errorf("git for-each-ref: %w", err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil
	}
	cmd := exec.Command("git", "-C", bareDir, "update-ref", "--stdin")
	cmd.Stdin = bytes.NewReader(out)
	if res, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git update-ref: %s", cleanGitOutput(res, err))
	}
	return nil
}

func bareHeadBranch(bareDir string) string {
	out, err := exec.Command("git", "-C", bareDir, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func detectWorkspace(path string) Workspace {
	ws := Workspace{
		Path:        path,
		Name:        filepath.Base(path),
		Type:        TypePlain,
		ClaudeState: readClaudeState(path),
	}

	if bareDir, ok := bareGitDir(path); ok {
		ws.Type = TypeGitRepo
		ws.IsBare = true
		ws.IsMonorepo = isMonorepo(bareDir)
		ws.Worktrees = listWorktrees(bareDir)
		return ws
	}

	repo, err := git.PlainOpen(path)
	if err != nil {
		// Try detecting if it's inside a worktree by walking up
		return ws
	}

	ws.Type = TypeGitRepo
	ws.IsMonorepo = isMonorepo(path)

	// Get current branch
	if head, err := repo.Head(); err == nil {
		if head.Name().IsBranch() {
			ws.Branch = head.Name().Short()
		} else {
			ws.Branch = head.Hash().String()[:7]
		}
	}

	// Use git CLI for worktree listing (more reliable than go-git for linked worktrees)
	ws.Worktrees = listWorktrees(path)

	return ws
}

func listWorktrees(repoPath string) []WorktreeInfo {
	if wts, ok := listWorktreesFS(repoPath); ok {
		return wts
	}
	return listWorktreesGit(repoPath)
}

func listWorktreesGit(repoPath string) []WorktreeInfo {
	cmd := exec.Command("git", "-C", repoPath, "worktree", "list", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	var worktrees []WorktreeInfo
	var current WorktreeInfo
	var currentIsBare bool

	flush := func() {
		// The "bare" entry is the .bare admin directory itself, not a real
		// worktree — git worktree list always includes it for bare repos.
		if current.Path != "" && !currentIsBare {
			worktrees = append(worktrees, current)
		}
	}

	for _, line := range strings.Split(string(bytes.TrimSpace(out)), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			current = WorktreeInfo{Path: strings.TrimPrefix(line, "worktree ")}
			currentIsBare = false
		case strings.HasPrefix(line, "branch "):
			ref := strings.TrimPrefix(line, "branch ")
			current.Branch = strings.TrimPrefix(ref, "refs/heads/")
		case line == "detached":
			current.Branch = "HEAD (detached)"
		case line == "bare":
			currentIsBare = true
		case line == "":
			// blank line separates entries
		}
	}
	flush()

	return worktrees
}

// WorktreeStatus holds the status fields that require a handful of git
// subprocess calls to compute (dirty, merged, pushed, last commit, Claude
// turn state). Split out from listWorktrees so callers can fetch this
// lazily, in the background, instead of blocking the initial scan on every
// worktree in every repo.
type WorktreeStatus struct {
	Dirty         bool
	MergedLocal   bool
	PushedRemote  bool
	RemoteMissing bool
	LastCommit    time.Time
	ClaudeState   ClaudeState
	SparseDirs    []string
}

// AnnotateWorktree computes path's status fields against its own directory —
// this works for linked worktrees too, since git resolves refs against the
// shared repo regardless of which worktree's directory the command runs from.
func AnnotateWorktree(path, branch string) WorktreeStatus {
	annotateSem <- struct{}{}
	defer func() { <-annotateSem }()
	if s, ok := annotateWorktreeBatched(path, branch); ok {
		return s
	}
	return annotateWorktreeLegacy(path, branch)
}

// annotateSem caps concurrent annotations. The UI starts one per worktree at
// launch; unbounded, that's hundreds of simultaneous git processes fighting
// the TUI for CPU.
var annotateSem = make(chan struct{}, max(4, runtime.NumCPU()))

// annotateWorktreeBatched computes the same status as annotateWorktreeLegacy
// with three git processes instead of ~10: status, one for-each-ref
// (ref existence, %(ahead-behind:HEAD) for the ancestry checks, and commit
// date), and one config lookup. ok is false if git doesn't support
// %(ahead-behind) (< 2.41) or anything else fails.
func annotateWorktreeBatched(path, branch string) (WorktreeStatus, bool) {
	s := WorktreeStatus{
		Dirty:       hasUncommittedChanges(path),
		ClaudeState: readClaudeState(path),
	}
	named := branch != "" && branch != "HEAD (detached)"

	refs := []string{"refs/heads/main", "refs/heads/master"}
	if named {
		refs = append(refs, "refs/remotes/origin/"+branch, "refs/heads/"+branch)
	}
	args := append([]string{"-C", path, "for-each-ref",
		"--format=%(refname)%00%(ahead-behind:HEAD)%00%(committerdate:iso-strict)"}, refs...)
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return s, false
	}
	// behind[ref] = commits in HEAD that ref lacks; 0 means HEAD is an
	// ancestor of ref (what merge-base --is-ancestor HEAD ref checks).
	behind := make(map[string]string)
	dates := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(line, "\x00")
		if len(parts) != 3 {
			continue
		}
		ab := strings.Fields(parts[1])
		if len(ab) != 2 {
			return s, false
		}
		behind[parts[0]] = ab[1]
		dates[parts[0]] = parts[2]
	}

	for _, main := range []string{"refs/heads/main", "refs/heads/master"} {
		if b, ok := behind[main]; ok {
			s.MergedLocal = b == "0"
			break
		}
	}
	remoteRef := "refs/remotes/origin/" + branch
	_, remoteExists := behind[remoteRef]
	if named {
		s.PushedRemote = remoteExists && behind[remoteRef] == "0"
	}

	if d, ok := dates["refs/heads/"+branch]; named && ok {
		if t, err := time.Parse(time.RFC3339, d); err == nil {
			s.LastCommit = t
		}
	} else {
		s.LastCommit = lastCommitTime(path)
	}

	upstreamKey := "branch." + branch + ".remote"
	pattern := `^(core\.sparsecheckout|` + regexp.QuoteMeta(upstreamKey) + `)$`
	out, err = exec.Command("git", "-C", path, "config", "-z", "--get-regexp", pattern).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return s, false
		}
	}
	var sparse, hasUpstream bool
	for _, entry := range strings.Split(string(out), "\x00") {
		key, val, hasVal := strings.Cut(entry, "\n")
		switch key {
		case "core.sparsecheckout":
			sparse = !hasVal || parseGitBool(val)
		case upstreamKey:
			hasUpstream = strings.TrimSpace(val) != ""
		}
	}
	if branch != "" && !PRBranchPattern.MatchString(branch) && hasUpstream {
		s.RemoteMissing = !remoteExists
	}
	if sparse {
		s.SparseDirs = sparseCheckoutList(path)
	}
	return s, true
}

func annotateWorktreeLegacy(path, branch string) WorktreeStatus {
	return WorktreeStatus{
		Dirty:         hasUncommittedChanges(path),
		LastCommit:    lastCommitTime(path),
		MergedLocal:   isMergedToLocalMain(path),
		PushedRemote:  isPushedToRemote(path, branch),
		RemoteMissing: remoteBranchMissing(path, branch),
		ClaudeState:   readClaudeState(path),
		SparseDirs:    SparseDirs(path),
	}
}

func hasUncommittedChanges(path string) bool {
	out, err := exec.Command("git", "-C", path, "status", "--porcelain").Output()
	if err != nil {
		return false
	}
	return len(bytes.TrimSpace(out)) > 0
}

func lastCommitTime(path string) time.Time {
	out, err := exec.Command("git", "-C", path, "log", "-1", "--format=%cI").Output()
	if err != nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(out)))
	if err != nil {
		return time.Time{}
	}
	return t
}

// localMainBranch returns whichever of "main"/"master" exists locally, so
// isMergedToLocalMain has something to compare HEAD against.
func localMainBranch(path string) string {
	for _, name := range []string{"main", "master"} {
		if refExists(path, "refs/heads/"+name) {
			return name
		}
	}
	return ""
}

func isMergedToLocalMain(path string) bool {
	main := localMainBranch(path)
	if main == "" {
		return false
	}
	return exec.Command("git", "-C", path, "merge-base", "--is-ancestor", "HEAD", main).Run() == nil
}

func isPushedToRemote(path, branch string) bool {
	if branch == "" || branch == "HEAD (detached)" {
		return false
	}
	remoteRef := "refs/remotes/origin/" + branch
	if !refExists(path, remoteRef) {
		return false
	}
	return exec.Command("git", "-C", path, "merge-base", "--is-ancestor", "HEAD", remoteRef).Run() == nil
}

// remoteBranchMissing reports whether refs/remotes/origin/<branch> is
// absent from the local ref database while the branch was at some point
// pushed to a remote (has a configured upstream). If the remote ref is
// gone, the branch was deleted on the remote — typically because its PR
// was merged and the remote cleanup policy deleted the branch. Branches
// that were never pushed (no upstream remote) are never flagged, avoiding
// false positives for purely local branches. pr-<n> branches are also
// skipped since they are handled separately via the gh CLI.
func remoteBranchMissing(path, branch string) bool {
	if branch == "" || PRBranchPattern.MatchString(branch) {
		return false
	}
	if !hasUpstreamRemote(path, branch) {
		return false
	}
	return !refExists(path, "refs/remotes/origin/"+branch)
}

// hasUpstreamRemote reports whether branch has a configured remote
// upstream (i.e. it was at some point pushed with -u or --set-upstream).
// git -C <path> config branch.<name>.remote succeeds and is non-empty.
func hasUpstreamRemote(path, branch string) bool {
	out, err := exec.Command("git", "-C", path, "config", "branch."+branch+".remote").Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

// PRMerged checks whether GitHub PR number n (in repoPath's origin remote)
// has been merged, by calling gh pr view. This is an explicit network call
// (like ListOpenPRs) — only invoked when the user triggers Ctrl+P.
func PRMerged(repoPath string, n int) bool {
	gitDir := repoPath
	if dir, ok := bareGitDir(repoPath); ok {
		gitDir = dir
	}
	slug, err := remoteSlug(gitDir)
	if err != nil {
		return false
	}
	out, err := exec.Command("gh", "pr", "view", fmt.Sprintf("%d", n), "--repo", slug, "--json", "state").Output()
	if err != nil {
		return false
	}
	var r struct {
		State string `json:"state"`
	}
	if json.Unmarshal(out, &r) != nil {
		return false
	}
	return r.State == "MERGED"
}
