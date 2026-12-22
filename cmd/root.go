package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/augtheo/gwn/internal/config"
	"github.com/augtheo/gwn/internal/scanner"
	"github.com/augtheo/gwn/internal/state"
	"github.com/augtheo/gwn/internal/tmux"
	"github.com/augtheo/gwn/internal/ui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "gwn",
	Short: "workspace navigator",
	RunE:  runTUI,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// GWN_TRACE=1 prints startup phase timings to stderr; GWN_TRACE=exit also
// runs the background worktree annotation synchronously and exits instead of
// starting the TUI, so startup can be benchmarked headlessly.
var traceMode = os.Getenv("GWN_TRACE")

func trace(start time.Time, phase string) time.Time {
	now := time.Now()
	if traceMode != "" {
		fmt.Fprintf(os.Stderr, "gwn trace: %-12s %8.1fms\n", phase, float64(now.Sub(start).Microseconds())/1000)
	}
	return now
}

func runTUI(cmd *cobra.Command, args []string) error {
	t0 := time.Now()
	t := t0
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	st, err := state.Load()
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}
	t = trace(t, "load")

	agentsCh := make(chan map[string][]scanner.AgentWindow, 1)
	go func() { agentsCh <- ui.ScanAgents() }()

	workspaces := scanner.Scan(cfg.ScanPaths, cfg.ScanDepth)
	t = trace(t, "scan")
	agents := <-agentsCh
	t = trace(t, "tmux")

	if pruneOrphaned(st, agents) {
		_ = st.Save()
	}
	reconcile(workspaces, st, agents)
	t = trace(t, "reconcile")
	sortByMRU(workspaces, st)
	workspaces = moveCurrentFirst(workspaces)
	t = trace(t, "sort")
	trace(t0, "startup")

	if traceMode == "exit" {
		ui.AnnotateAll(workspaces)
		trace(t, "annotate")
		trace(t0, "total")
		return nil
	}

	if cfg.AutoAttachSingle && len(workspaces) == 1 {
		ws := workspaces[0]
		session := tmux.SessionName(cfg.SessionPrefix, ws.Path)
		return tmux.OpenWorkspace(session, ws.Path, cfg.DiffCommand, tmux.StartupAgent{})
	}

	model := ui.New(cfg, st, workspaces)
	p := tea.NewProgram(model, tea.WithAltScreen())
	_, err = p.Run()
	return err
}

// pruneOrphaned reaps state entries whose path no longer exists on disk —
// e.g. a worktree deleted through lazygit or a plain `git worktree remove`,
// which gwn's own UI never sees. Any live tmux session tied to that path is
// killed before the entry is dropped. Reports whether state was changed.
// live is keyed by every live tmux session (see ui.ScanAgents).
func pruneOrphaned(st *state.State, live map[string][]scanner.AgentWindow) bool {
	changed := false
	for path, ws := range st.Workspaces {
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if _, ok := live[ws.TmuxSession]; ws.TmuxSession != "" && ok {
			_ = tmux.KillSession(ws.TmuxSession)
		}
		st.Remove(path)
		changed = true
	}
	return changed
}

// reconcile marks workspaces/worktrees whose recorded tmux session is live
// and attaches its agent windows. Resource usage is filled in by the UI's
// first resource tick rather than here, to keep `ps` off the startup path.
func reconcile(workspaces []scanner.Workspace, st *state.State, live map[string][]scanner.AgentWindow) {
	for i := range workspaces {
		ws := st.Workspaces[workspaces[i].Path]
		if agents, ok := live[ws.TmuxSession]; ws.TmuxSession != "" && ok {
			workspaces[i].HasSession = true
			workspaces[i].TmuxSession = ws.TmuxSession
			workspaces[i].Agents = agents
		}
		for j := range workspaces[i].Worktrees {
			stWs, ok := st.Workspaces[workspaces[i].Worktrees[j].Path]
			if !ok || stWs.TmuxSession == "" {
				continue
			}
			if agents, ok := live[stWs.TmuxSession]; ok {
				workspaces[i].Worktrees[j].HasSession = true
				workspaces[i].Worktrees[j].TmuxSession = stWs.TmuxSession
				workspaces[i].Worktrees[j].Agents = agents
			}
		}
	}
}

// moveCurrentFirst reorders workspaces so the one gwn was launched from (e.g.
// the current tmux session's worktree) is listed first, regardless of MRU
// order. It matches by cwd: first against top-level workspace paths, then —
// for bare-repo layouts where worktrees live in nested subdirectories — the
// parent workspace containing the current worktree.
func moveCurrentFirst(workspaces []scanner.Workspace) []scanner.Workspace {
	cwd, err := os.Getwd()
	if err != nil {
		return workspaces
	}
	cwd = resolveSymlinks(cwd)

	idx := -1
	for i, ws := range workspaces {
		if resolveSymlinks(ws.Path) == cwd {
			idx = i
			break
		}
	}
	if idx == -1 {
		for i, ws := range workspaces {
			for _, wt := range ws.Worktrees {
				if resolveSymlinks(wt.Path) == cwd {
					idx = i
					break
				}
			}
			if idx != -1 {
				break
			}
		}
	}

	if idx <= 0 {
		return workspaces
	}

	reordered := make([]scanner.Workspace, 0, len(workspaces))
	reordered = append(reordered, workspaces[idx])
	reordered = append(reordered, workspaces[:idx]...)
	reordered = append(reordered, workspaces[idx+1:]...)
	return reordered
}

func resolveSymlinks(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func sortByMRU(workspaces []scanner.Workspace, st *state.State) {
	sort.SliceStable(workspaces, func(i, j int) bool {
		wi := st.Workspaces[workspaces[i].Path]
		wj := st.Workspaces[workspaces[j].Path]
		return wi.LastAccessed.After(wj.LastAccessed)
	})
}
