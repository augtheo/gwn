package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]`)

// SessionName derives a tmux session name from a directory path.
func SessionName(prefix, path string) string {
	return sanitize(prefix, filepath.Base(path))
}

// WorktreeSessionName derives a session name for a specific worktree branch.
func WorktreeSessionName(prefix, repoName, branch string) string {
	return sanitize(prefix, repoName+"-"+branch)
}

func sanitize(prefix, s string) string {
	name := nonAlnum.ReplaceAllString(s, "-")
	name = strings.Trim(name, "-")
	if len(name) > 50 {
		name = name[:50]
	}
	if prefix != "" {
		return prefix + "-" + name
	}
	return name
}

// OpenWorkspace sets up (or reattaches) a tmux session and blocks until the
// attached client detaches. Only safe to call when nothing else is reading
// os.Stdin — for callers running inside a bubbletea Program, use PrepareOpen
// instead and run the returned command via tea.ExecProcess.
func OpenWorkspace(session, dir, diffCmd string) error {
	cmd, err := PrepareOpen(session, dir, diffCmd)
	if err != nil {
		return err
	}
	if cmd == nil {
		return nil
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// PrepareOpen creates/configures the tmux session and windows, then returns
// an attach-session command for the caller to run against the controlling
// terminal. It returns a nil command when no attach is needed, i.e. the
// target session was already reached via switch-client from inside tmux.
//
// A freshly created session gets exactly two windows: "diff" (window 1,
// running diffCmd — cfg.ReviewCommand for a PR worktree, cfg.DiffCommand
// otherwise) and "shell" (window 2, left at an interactive shell, and
// selected on open). Agents are no longer auto-launched here; they're
// spawned on demand as their own windows via SpawnAgent.
//
// Setup here never touches stdio, so it's safe to call while another process
// (like a bubbletea Program) is reading os.Stdin. Only the returned attach
// command needs exclusive access to the terminal.
func PrepareOpen(session, dir, diffCmd string) (*exec.Cmd, error) {
	if HasSession(session) {
		if InsideTmux() {
			return nil, SwitchClient(session)
		}
		return AttachSessionCmd(session), nil
	}

	if err := NewSession(session, dir); err != nil {
		return nil, fmt.Errorf("new-session: %w", err)
	}
	// Rename by targeting the session (not session:index) — works regardless of base-index.
	if err := RenameCurrentWindow(session, "diff"); err != nil {
		return nil, err
	}
	if err := NewWindow(session, "shell", dir); err != nil {
		return nil, err
	}
	if err := SelectWindow(session, "shell"); err != nil {
		return nil, err
	}

	if InsideTmux() {
		// Switch client first so the session inherits the real terminal size,
		// then start programs — they launch at the correct dimensions.
		if err := SwitchClient(session); err != nil {
			return nil, err
		}
		return nil, SendKeysToWindow(session, "diff", diffCmd)
	}

	// Outside tmux: send keys before attaching (attach blocks; programs will
	// receive SIGWINCH and redraw once the terminal resizes on attach).
	if err := SendKeysToWindow(session, "diff", diffCmd); err != nil {
		return nil, err
	}
	return AttachSessionCmd(session), nil
}

// AgentWindowName picks the tmux window name for a new agent window: the
// bare agent name, or "<name>-N" if a window by that name (or an earlier
// numbered sibling) already exists in the session — so launching a second
// opencode gives "opencode-2", a third "opencode-3", and so on. taken is the
// set of window names already present (from ListWindows).
func AgentWindowName(base string, taken map[string]bool) string {
	if !taken[base] {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if !taken[candidate] {
			return candidate
		}
	}
}

// SpawnAgent creates a new window named windowName in session, running
// command in dir, and selects it. It leaves automatic-rename off so a
// program that sets the terminal title (e.g. Claude Code's chat summary)
// can't overwrite the name gwn relies on to detect the window as an agent.
//
// The window's environment gets GWN_AGENT_KEY=AgentKey(session,windowName),
// which an integration (e.g. the opencode plugin) reads to write per-window
// status files gwn can later match back to this exact agent row.
func SpawnAgent(session, dir, windowName, command string) error {
	key := "GWN_AGENT_KEY=" + AgentKey(session, windowName)
	if err := NewWindow(session, windowName, dir, key); err != nil {
		return fmt.Errorf("new-window: %w", err)
	}
	if err := DisableAutomaticRename(session, windowName); err != nil {
		return err
	}
	if err := SendKeysToWindow(session, windowName, command); err != nil {
		return err
	}
	return SelectWindow(session, windowName)
}

// AgentKey is the stable identifier for an agent window, shared between the
// gwn spawner (which injects it as GWN_AGENT_KEY) and the status reader
// (which builds the same key from a scanned window). Session and window
// names are already sanitized to [a-zA-Z0-9-], so "__" can't collide with
// characters inside either part.
func AgentKey(session, window string) string {
	return session + "__" + window
}
