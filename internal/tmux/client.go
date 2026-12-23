package tmux

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type ResourceUsage struct {
	MemoryBytes uint64
	CPUPercent  float64
}

func InsideTmux() bool {
	return os.Getenv("TMUX") != ""
}

func HasSession(name string) bool {
	return exec.Command("tmux", "has-session", "-t", name).Run() == nil
}

func NewSession(name, dir string) error {
	return exec.Command("tmux", "new-session", "-d", "-s", name, "-c", dir).Run()
}

// RenameCurrentWindow renames the current (first) window of a session.
// Avoids index-based targeting which breaks when base-index != 0.
func RenameCurrentWindow(session, newName string) error {
	return exec.Command("tmux", "rename-window", "-t", session, newName).Run()
}

// NewWindow creates a new named window in the session, appended at the end.
// Each entry in env (as "KEY=VALUE") is set in the new window's environment
// via tmux's -e flag, so processes launched in it (e.g. an agent) inherit it.
func NewWindow(session, name, dir string, env ...string) error {
	args := []string{"new-window", "-t", session, "-n", name, "-c", dir}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	return exec.Command("tmux", args...).Run()
}

// DisableAutomaticRename turns off tmux's automatic-rename for a window, so
// programs running inside it (e.g. Claude Code setting the terminal title to
// a chat summary) can't override the name we gave it.
func DisableAutomaticRename(session, window string) error {
	target := session + ":" + window
	return exec.Command("tmux", "set-window-option", "-t", target, "automatic-rename", "off").Run()
}

// SendKeysToWindow sends keys to a window identified by name, not index.
func SendKeysToWindow(session, window, keys string) error {
	target := session + ":" + window
	return exec.Command("tmux", "send-keys", "-t", target, keys, "Enter").Run()
}

// SelectWindow selects a window by name.
func SelectWindow(session, window string) error {
	target := session + ":" + window
	return exec.Command("tmux", "select-window", "-t", target).Run()
}

func SwitchClient(session string) error {
	return exec.Command("tmux", "switch-client", "-t", session).Run()
}

func KillSession(name string) error {
	return exec.Command("tmux", "kill-session", "-t", name).Run()
}

// Window is one tmux window in a session, as reported by ListWindows.
type Window struct {
	Index  int
	Name   string
	Title  string
	Active bool
}

// ListWindows returns the windows of a session in index order. Returns an
// error if the session no longer exists.
//
// Title is the window's pane title (#{pane_title}) — the string the program
// running in the pane set via terminal title escape sequences, independent of
// the window name. Agent programs (opencode, Claude Code) title their window
// with a summary of what they're working on, which is separate from the name
// gwn assigned at spawn (e.g. "opencode-2"); callers use Name for targeting
// and Title for display.
func ListWindows(session string) ([]Window, error) {
	out, err := exec.Command("tmux", "list-windows", "-t", session,
		"-F", "#{window_index}\t#{window_name}\t#{pane_title}\t#{window_active}").Output()
	if err != nil {
		return nil, err
	}
	var windows []Window
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) != 4 {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			continue
		}
		windows = append(windows, Window{
			Index:  idx,
			Name:   parts[1],
			Title:  parts[2],
			Active: strings.TrimSpace(parts[3]) == "1",
		})
	}
	return windows, nil
}

// ListAllWindows returns the windows of every session, keyed by session
// name, from a single tmux call. Every live session has at least one window,
// so the keys are also the full set of live sessions.
func ListAllWindows() (map[string][]Window, error) {
	out, err := exec.Command("tmux", "list-windows", "-a",
		"-F", "#{session_name}\t#{window_index}\t#{window_name}\t#{pane_title}\t#{window_active}").Output()
	if err != nil {
		return nil, err
	}
	all := make(map[string][]Window)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) != 5 {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			continue
		}
		all[parts[0]] = append(all[parts[0]], Window{
			Index:  idx,
			Name:   parts[2],
			Title:  parts[3],
			Active: strings.TrimSpace(parts[4]) == "1",
		})
	}
	return all, nil
}

// JumpToWindow brings the given window of a session to the foreground: it
// switches the client to the session and selects the window by name when
// already inside tmux, or returns an attach command targeting the session
// (after selecting the window) for the caller to run against the terminal.
func JumpToWindow(session, window string) (*exec.Cmd, error) {
	if InsideTmux() {
		if err := SwitchClient(session); err != nil {
			return nil, err
		}
		return nil, SelectWindow(session, window)
	}
	if err := SelectWindow(session, window); err != nil {
		return nil, err
	}
	return AttachSessionCmd(session), nil
}

func AttachSession(session string) error {
	cmd := AttachSessionCmd(session)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// AttachSessionCmd builds an attach-session command without wiring stdio, so
// callers that manage the terminal handoff themselves (e.g. bubbletea's
// ExecProcess) can run it safely.
func AttachSessionCmd(session string) *exec.Cmd {
	return exec.Command("tmux", "attach-session", "-t", session)
}

func ListSessions() ([]string, error) {
	out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return nil, err
	}
	var sessions []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			sessions = append(sessions, line)
		}
	}
	return sessions, nil
}

func SessionResourceUsage() (map[string]ResourceUsage, error) {
	panes, err := exec.Command("tmux", "list-panes", "-a", "-F", "#{session_name}\t#{pane_pid}").Output()
	if err != nil {
		return nil, err
	}
	procs, err := listProcesses()
	if err != nil {
		return nil, err
	}

	children := make(map[int][]int)
	for pid, p := range procs {
		children[p.ppid] = append(children[p.ppid], pid)
	}

	usage := make(map[string]ResourceUsage)
	seen := make(map[string]map[int]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(panes)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		session := parts[0]
		pid, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			continue
		}
		if seen[session] == nil {
			seen[session] = make(map[int]bool)
		}
		addProcessTree(session, pid, procs, children, seen[session], usage)
	}
	return usage, nil
}

type processInfo struct {
	ppid int
	rss  uint64
	cpu  float64
}

func listProcesses() (map[int]processInfo, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,rss=,pcpu=").Output()
	if err != nil {
		return nil, err
	}
	procs := make(map[int]processInfo)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		rssKB, err := strconv.ParseUint(fields[2], 10, 64)
		if err != nil {
			continue
		}
		cpu, err := strconv.ParseFloat(fields[3], 64)
		if err != nil {
			continue
		}
		procs[pid] = processInfo{ppid: ppid, rss: rssKB * 1024, cpu: cpu}
	}
	return procs, nil
}

func addProcessTree(session string, root int, procs map[int]processInfo, children map[int][]int, seen map[int]bool, usage map[string]ResourceUsage) {
	stack := []int{root}
	for len(stack) > 0 {
		pid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[pid] {
			continue
		}
		seen[pid] = true

		if p, ok := procs[pid]; ok {
			u := usage[session]
			u.MemoryBytes += p.rss
			u.CPUPercent += p.cpu
			usage[session] = u
		}
		stack = append(stack, children[pid]...)
	}
}
