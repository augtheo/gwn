package ui

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/augtheo/gwn/internal/config"
	"github.com/augtheo/gwn/internal/scanner"
	"github.com/augtheo/gwn/internal/state"
	"github.com/augtheo/gwn/internal/tmux"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/sahilm/fuzzy"
)

type errMsg error
type openedMsg struct{}
type sessionReadyMsg struct{ attachCmd *exec.Cmd }
type worktreeCreatedMsg struct {
	repoPath     string
	worktreePath string
	branch       string
	err          error
}
type repoClonedMsg struct {
	repoPath      string
	repoName      string
	defaultBranch string
	err           error
}
type repoFetchedMsg struct {
	repoPath string
	err      error
}
type reviewImportedMsg struct {
	dir string
	err error
}
type branchListMsg struct {
	repoPath string
	branches []scanner.BranchInfo
	err      error
}
type sparseDirsMsg struct {
	repoPath string
	dirs     []string
	selected []string
	err      error
}
type sparseUpdatedMsg struct {
	repoPath     string
	worktreePath string
	dirs         []string
	err          error
}

type sparseTargetKind int

const (
	sparseTargetBranch sparseTargetKind = iota
	sparseTargetFork
	sparseTargetPR
	sparseTargetEdit
)

// bulkDeletedMsg reports the outcome of executeDelete: which repos need
// their worktree list refreshed (worktree-kind targets), and which
// workspace paths no longer exist on disk at all (workspace-kind targets,
// to be dropped from the list rather than rescanned).
type bulkDeletedMsg struct {
	errs             []error
	refreshRepoPaths []string
	removedPaths     []string
}

// pruneReadyMsg carries the deleteTargets that Ctrl+P collected from merged
// worktrees, remote-missing worktrees, and gh-confirmed PR branches.
type pruneReadyMsg struct {
	token   int
	targets []deleteTarget
}

type prListMsg struct {
	repoPath string
	prs      []scanner.PRInfo
	err      error
}
type prSearchMsg struct {
	repoPath string
	query    string
	token    int
	prs      []scanner.PRInfo
	err      error
}
type prRow struct {
	pr     scanner.PRInfo
	direct bool
}
type prCheckedOutMsg struct {
	repoPath     string
	worktreePath string
	sessionName  string
	branch       string
	err          error
	syncErr      error
}
type spinnerTickMsg struct{}
type worktreeStatusMsg struct {
	repoPath     string
	worktreePath string
	status       scanner.WorktreeStatus
}
type resourceUsageMsg struct {
	usage  map[string]tmux.ResourceUsage
	agents map[string][]scanner.AgentWindow
	err    error
}
type resourceOnlyMsg struct {
	usage map[string]tmux.ResourceUsage
	err   error
}

type mode int

const (
	modeNormal mode = iota
	modeInsert
	modeVisual
)

type branchSourceFilter int

const (
	branchSourceAll branchSourceFilter = iota
	branchSourceLocal
	branchSourceOrigin
)

type Model struct {
	cfg      *config.Config
	st       *state.State
	all      []scanner.Workspace
	filtered []listItem
	input    textinput.Model
	cursor   int
	width    int
	height   int
	err      error
	quitting bool
	expanded map[string]bool // path → expanded

	// activeView, toggled by tab, swaps the list to only the workspaces and
	// worktrees that currently have a live tmux session attached — the ones
	// actually being worked on — instead of the full scanned tree.
	activeView bool

	// showResources, toggled by Ctrl+O (default from cfg.ShowResources),
	// shows the per-session memory/CPU column. Usage is only computed while
	// it's on.
	showResources bool

	mode         mode
	pendingG     bool // "g" seen, waiting for a second "g" (gg = go to top)
	pendingD     bool // "d" seen, waiting for a second "d" (dd = delete row)
	pendingCount int  // numeric prefix accumulated so far, e.g. "5" in "5j"
	visualAnchor int  // row index where visual mode ("V") was entered

	creatingWorktree   bool
	createRepoPath     string
	forkingWorktree    bool
	forkBase           scanner.BranchInfo
	branchAll          []scanner.BranchInfo
	branchFiltered     []scanner.BranchInfo
	branchCursor       int
	branchLoading      bool
	branchSource       branchSourceFilter
	sparseCheckout     bool
	pickingSparseDirs  bool
	sparseKind         sparseTargetKind
	sparseBranch       string
	sparsePRNum        int
	sparseEditPath     string
	sparseDirsAll      []string
	sparseDirsFiltered []string
	sparseDirsSelected map[string]bool
	sparseDirsCursor   int
	sparseDirsLoading  bool

	cloningRepo   bool
	cloneMonorepo bool
	busyStatus    string

	confirmingDelete bool
	deleteTargets    []deleteTarget

	fetchingPaths   map[string]bool
	spinnerFrame    int
	importingReview bool

	pickingPR      bool
	prRepoPath     string
	prAll          []scanner.PRInfo
	prFiltered     []prRow
	prCursor       int
	prLoading      bool
	prSearching    bool
	prSearchToken  int
	prLastSearched string
	pruningPRs     int

	// agent picker (active view): choose a configured agent to spawn as a
	// new tmux window in agentTargetSession's session at agentTargetDir.
	pickingAgent       bool
	agentTargetSession string
	agentTargetDir     string
	agentTaken         map[string]bool // window names already in the target session
	agentCursor        int
}

type listItem struct {
	ws         scanner.Workspace
	wtIdx      int   // -1 = the repo itself, >=0 = worktree index
	agentIdx   int   // -1 = not an agent row, >=0 = index into the row's Agents
	sessionIdx int   // -1 = not a session row, >=0 = index into the agent's Sessions
	parentIdx  int   // index in filtered of the parent row
	matchIdx   []int // byte indices in the fuzzy-matched label
}

type deleteKind int

const (
	deleteWorktreeKind deleteKind = iota
	deleteWorkspaceKind
)

// deleteTarget describes one row queued for deletion, whether from a single
// dd/Ctrl+X press or gathered from a visual-mode selection.
type deleteTarget struct {
	kind        deleteKind
	repoPath    string // parent repo path (worktree kind), or the workspace's own path (workspace kind)
	path        string // the worktree path, or the workspace path
	label       string // display label: branch name, or workspace name
	sessionName string
	hasSession  bool
	dirty       bool
	unpushed    bool
	ws          scanner.Workspace // full workspace; only populated/used for workspace kind
}

func New(cfg *config.Config, st *state.State, workspaces []scanner.Workspace) Model {
	ti := textinput.New()
	ti.Placeholder = "search active worktrees..."
	ti.Focus()
	ti.CharLimit = 80
	ti.PromptStyle = lipgloss.NewStyle().Foreground(colBlue)
	ti.TextStyle = lipgloss.NewStyle().Foreground(colText)

	m := Model{
		cfg:           cfg,
		st:            st,
		all:           workspaces,
		input:         ti,
		expanded:      make(map[string]bool),
		mode:          modeInsert,
		fetchingPaths: make(map[string]bool),
		activeView:    true,
		showResources: cfg.ShowResources,
	}
	if cfg.VimMode {
		m.mode = modeNormal
		m.input.Blur()
	}
	m.refilter()
	return m
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{textinput.Blink, resourceUsageCmd(m.showResources)}
	for _, ws := range m.all {
		cmds = append(cmds, annotateWorktreesCmd(ws))
	}
	return tea.Batch(cmds...)
}

// annotateWorktreesCmd kicks off one background git-status lookup per
// worktree in ws (dirty/merged/pushed/last-commit), so the tree can render
// immediately and fill in status as each lookup finishes rather than
// blocking the initial scan on every worktree in every repo.
func annotateWorktreesCmd(ws scanner.Workspace) tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(ws.Worktrees))
	for _, wt := range ws.Worktrees {
		wt := wt
		cmds = append(cmds, func() tea.Msg {
			return worktreeStatusMsg{
				repoPath:     ws.Path,
				worktreePath: wt.Path,
				status:       scanner.AnnotateWorktree(wt.Path, wt.Branch),
			}
		})
	}
	return tea.Batch(cmds...)
}

// AnnotateAll runs every worktree annotation Init would start, blocking until
// all finish. Used by GWN_TRACE=exit to benchmark startup headlessly.
func AnnotateAll(workspaces []scanner.Workspace) {
	cmds := []tea.Cmd{resourceUsageCmd(false)}
	for _, ws := range workspaces {
		cmds = append(cmds, annotateWorktreesCmd(ws))
	}
	runBatch(tea.Batch(cmds...))
}

func runBatch(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []tea.Msg
	)
	for _, c := range batch {
		wg.Add(1)
		go func(c tea.Cmd) {
			defer wg.Done()
			ms := runBatch(c)
			mu.Lock()
			out = append(out, ms...)
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	return out
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		m.err = nil
		if m.pickingSparseDirs {
			if m.cfg.VimMode && m.mode == modeNormal {
				return m.updatePickSparseDirsNormal(msg)
			}
			return m.updatePickSparseDirsInsert(msg)
		}

		if m.forkingWorktree {
			switch msg.String() {
			case "esc", "ctrl+c":
				m.cancelCreateWorktree()
				return m, nil
			case "ctrl+s":
				m.sparseCheckout = !m.sparseCheckout
				return m, nil
			case "enter":
				branch := strings.TrimSpace(m.input.Value())
				if branch == "" {
					return m, nil
				}
				repoPath := m.createRepoPath
				base := m.forkBase
				baseLabel := m.forkBaseLabel()
				if m.sparseCheckout {
					return m, m.beginSparseDirPicker(repoPath, branch, true, base)
				}
				m.cancelCreateWorktree()
				return m, m.startBusy(fmt.Sprintf("creating %s from %s...", branch, baseLabel), m.createWorktreeFrom(repoPath, branch, base, nil))
			default:
				var cmd tea.Cmd
				m.input, cmd = m.input.Update(msg)
				return m, cmd
			}
		}

		if m.creatingWorktree {
			if m.cfg.VimMode && m.mode == modeNormal {
				return m.updatePickBranchNormal(msg)
			}
			return m.updatePickBranchInsert(msg)
		}

		if m.cloningRepo {
			switch msg.String() {
			case "esc", "ctrl+c":
				m.cancelCloneRepo()
				return m, nil
			case "tab":
				m.cloneMonorepo = !m.cloneMonorepo
				return m, nil
			case "enter":
				src := strings.TrimSpace(m.input.Value())
				if src == "" {
					return m, nil
				}
				opts := scanner.CloneOptions{Monorepo: m.cloneMonorepo}
				m.cancelCloneRepo()
				return m, m.startBusy("cloning "+src+"...", m.cloneRepo(src, opts))
			default:
				var cmd tea.Cmd
				m.input, cmd = m.input.Update(msg)
				return m, cmd
			}
		}

		if m.confirmingDelete {
			switch msg.String() {
			case "y", "enter":
				targets := m.deleteTargets
				m.cancelDelete()
				return m, m.startBusy(deleteBusyLabel(targets), m.executeDelete(targets, false))
			case "b":
				if hasDeletableBranch(m.deleteTargets) {
					targets := m.deleteTargets
					m.cancelDelete()
					return m, m.startBusy(deleteBusyLabel(targets), m.executeDelete(targets, true))
				}
				m.cancelDelete()
				return m, nil
			default:
				m.cancelDelete()
				return m, nil
			}
		}

		if m.pickingPR {
			if m.cfg.VimMode && m.mode == modeNormal {
				return m.updatePickPRNormal(msg)
			}
			return m.updatePickPRInsert(msg)
		}

		if m.pickingAgent {
			return m.updatePickAgent(msg)
		}

		// Chords available regardless of mode.
		switch msg.String() {
		case "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "tab":
			m.toggleActiveView()
			return m, nil
		case "ctrl+t":
			return m, m.startCreateWorktree()
		case "ctrl+g":
			m.startCloneRepo()
			return m, nil
		case "ctrl+o":
			return m, m.toggleResources()
		case "ctrl+f":
			if m.mode == modeVisual {
				return m, m.startFetchVisualSelection()
			}
			return m, m.startFetch()
		case "ctrl+y":
			return m, m.startImportReview()
		case "ctrl+x":
			m.startDeleteWorktree()
			return m, nil
		case "ctrl+r":
			return m, m.startPickPR()
		case "ctrl+s":
			return m, m.startEditSparseDirs()
		case "ctrl+a":
			if m.activeView {
				return m, m.startPickAgent()
			}
			return m, nil
		case "ctrl+p":
			if m.mode == modeVisual {
				return m, nil
			}
			return m, m.startPruneMerged()
		}

		if m.cfg.VimMode && m.mode == modeVisual {
			return m.updateVisualMode(msg)
		}
		if m.cfg.VimMode && m.mode == modeNormal {
			return m.updateNormalMode(msg)
		}
		return m.updateInsertMode(msg)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case errMsg:
		m.err = msg
		return m, nil

	case worktreeCreatedMsg:
		m.busyStatus = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		cmd := m.refreshWorkspace(msg.repoPath)
		if msg.worktreePath != "" {
			repoName := filepath.Base(msg.repoPath)
			sessionName := tmux.WorktreeSessionName(m.cfg.SessionPrefix, repoName, msg.branch)
			return m, tea.Batch(cmd, m.openPath(msg.worktreePath, sessionName, msg.branch))
		}
		return m, cmd

	case repoClonedMsg:
		m.busyStatus = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		cmd := m.refreshWorkspace(msg.repoPath)
		m.beginWorktreePrompt(msg.repoPath, msg.repoName, msg.defaultBranch)
		m.branchLoading = true
		m.spinnerFrame = 0
		return m, tea.Batch(cmd, m.loadBranches(msg.repoPath))

	case repoFetchedMsg:
		delete(m.fetchingPaths, msg.repoPath)
		m.err = msg.err
		return m, nil

	case reviewImportedMsg:
		m.importingReview = false
		m.err = msg.err
		return m, nil

	case branchListMsg:
		if !m.creatingWorktree || m.createRepoPath != msg.repoPath {
			return m, nil
		}
		m.branchLoading = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.branchAll = msg.branches
		m.refilterBranches()
		return m, nil

	case sparseDirsMsg:
		if !m.pickingSparseDirs || m.createRepoPath != msg.repoPath {
			return m, nil
		}
		m.sparseDirsLoading = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.sparseDirsAll = msg.dirs
		for _, d := range msg.selected {
			m.sparseDirsSelected[d] = true
		}
		m.refilterSparseDirs()
		return m, nil

	case sparseUpdatedMsg:
		m.busyStatus = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		for i := range m.all {
			if m.all[i].Path != msg.repoPath {
				continue
			}
			for j := range m.all[i].Worktrees {
				if m.all[i].Worktrees[j].Path == msg.worktreePath {
					m.all[i].Worktrees[j].SparseDirs = msg.dirs
					break
				}
			}
			break
		}
		m.refilter()
		return m, nil

	case bulkDeletedMsg:
		m.busyStatus = ""
		m.err = joinErrs(msg.errs)
		for _, p := range msg.removedPaths {
			m.removeWorkspace(p)
		}
		seen := make(map[string]bool)
		var cmds []tea.Cmd
		for _, p := range msg.refreshRepoPaths {
			if seen[p] {
				continue
			}
			seen[p] = true
			cmds = append(cmds, m.refreshWorkspace(p))
		}
		return m, tea.Batch(cmds...)

	case prListMsg:
		if !m.pickingPR || m.prRepoPath != msg.repoPath {
			return m, nil
		}
		m.prLoading = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.prAll = mergePRs(msg.prs, m.prAll)
		if m.prLastSearched == "" || m.prLastSearched != strings.TrimSpace(m.input.Value()) {
			m.refilterPR()
		}
		return m, nil

	case prSearchMsg:
		if !m.pickingPR || m.prRepoPath != msg.repoPath || msg.token != m.prSearchToken {
			return m, nil
		}
		m.prSearching = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.prLastSearched = msg.query
		m.prAll = mergePRs(m.prAll, msg.prs)
		if strings.TrimSpace(m.input.Value()) == msg.query {
			m.prFiltered = prRowsWithDirect(msg.prs, msg.query)
			m.prCursor = 0
		} else {
			m.refilterPR()
		}
		return m, nil

	case prCheckedOutMsg:
		m.busyStatus = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = msg.syncErr
		cmd := m.refreshWorkspace(msg.repoPath)
		return m, tea.Batch(cmd, m.openPath(msg.worktreePath, msg.sessionName, msg.branch))

	case pruneReadyMsg:
		if msg.token != m.pruningPRs {
			return m, nil
		}
		m.pruningPRs = 0
		m.busyStatus = ""
		if len(msg.targets) == 0 {
			return m, nil
		}
		m.confirmingDelete = true
		m.deleteTargets = msg.targets
		return m, nil

	case worktreeStatusMsg:
		m.applyWorktreeStatus(msg)
		return m, nil

	case resourceOnlyMsg:
		if msg.err == nil && m.showResources {
			m.applyResourceUsage(msg.usage)
		}
		return m, nil

	case resourceUsageMsg:
		if msg.err == nil && msg.usage != nil && m.showResources {
			m.applyResourceUsage(msg.usage)
		}
		wasRunning := m.anyAgentRunning()
		m.applyAgents(msg.agents)
		cmds := []tea.Cmd{resourceUsageTick(m.showResources)}
		// Kick the spinner loop when a running agent first appears and no
		// other loader is already driving it, so its spinner animates.
		if !wasRunning && m.anyAgentRunning() && !m.anyLoaderActive() {
			cmds = append(cmds, spinnerTick())
		}
		return m, tea.Batch(cmds...)

	case spinnerTickMsg:
		if !m.anyLoaderActive() && !m.anyAgentRunning() {
			return m, nil
		}
		m.spinnerFrame++
		return m, spinnerTick()

	case openedMsg:
		m.quitting = true
		return m, tea.Quit

	case sessionReadyMsg:
		if msg.attachCmd == nil {
			m.quitting = true
			return m, tea.Quit
		}
		return m, tea.ExecProcess(msg.attachCmd, func(err error) tea.Msg {
			if err != nil {
				return errMsg(err)
			}
			return openedMsg{}
		})
	}

	return m, nil
}

// updateInsertMode handles keys while the search box is being typed into —
// either because vim mode is disabled, or vim mode is on and the user
// pressed "i", "a", or "/" to start editing.
func (m Model) updateInsertMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.cfg.VimMode {
			m.mode = modeNormal
			m.input.Blur()
			return m, nil
		}
		if m.input.Value() != "" {
			m.input.SetValue("")
			m.refilter()
			m.cursor = 0
			return m, nil
		}
		m.quitting = true
		return m, tea.Quit
	case "enter":
		return m, m.openSelected()
	case "up", "ctrl+p":
		m.moveCursor(-1)
		return m, nil
	case "down", "ctrl+n", "ctrl+j":
		m.moveCursor(1)
		return m, nil
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.refilter()
		m.cursor = 0
		return m, cmd
	}
}

// updateNormalMode handles keys in vim mode's default, non-editing mode:
// single keys navigate and act instead of typing into the filter.
func (m Model) updateNormalMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Accumulate a numeric prefix, e.g. "5j" moves down 5 items. A leading
	// "0" isn't special-cased (there's no "start of line" here) so it's
	// only absorbed once a count has already started.
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		d := int(key[0] - '0')
		if d != 0 || m.pendingCount > 0 {
			m.pendingCount = m.pendingCount*10 + d
			m.pendingG = false
			m.pendingD = false
			return m, nil
		}
	}

	hadCount := m.pendingCount > 0
	count := m.pendingCount
	if count == 0 {
		count = 1
	}
	m.pendingCount = 0

	if m.pendingD {
		m.pendingD = false
		if key == "d" {
			m.startDeleteSelected()
		}
		return m, nil
	}

	if m.pendingG {
		m.pendingG = false
		if key == "g" {
			m.cursor = clampIndex(count-1, len(m.filtered))
		}
		return m, nil
	}

	switch key {
	case "esc":
		if m.input.Value() != "" {
			m.input.SetValue("")
			m.refilter()
			m.cursor = 0
			return m, nil
		}
		m.quitting = true
		return m, tea.Quit
	case "q":
		m.quitting = true
		return m, tea.Quit
	case "i", "a":
		m.mode = modeInsert
		m.input.CursorEnd()
		return m, m.input.Focus()
	case "/":
		m.input.SetValue("")
		m.refilter()
		m.cursor = 0
		m.mode = modeInsert
		return m, m.input.Focus()
	case "enter":
		return m, m.openSelected()
	case "l":
		if m.expandSelected() {
			return m, nil
		}
		return m, m.openSelected()
	case "j", "down", "ctrl+n", "ctrl+j":
		m.moveCursor(count)
		return m, nil
	case "k", "up", "ctrl+p", "ctrl+k":
		m.moveCursor(-count)
		return m, nil
	case "g":
		m.pendingG = true
		return m, nil
	case "d":
		m.pendingD = true
		return m, nil
	case "V":
		m.mode = modeVisual
		m.visualAnchor = m.cursor
		return m, nil
	case "G":
		if hadCount {
			m.cursor = clampIndex(count-1, len(m.filtered))
		} else if len(m.filtered) > 0 {
			m.cursor = len(m.filtered) - 1
		}
		return m, nil
	case "ctrl+d":
		m.moveCursor(m.halfPage())
		return m, nil
	case "ctrl+u":
		m.moveCursor(-m.halfPage())
		return m, nil
	case "h":
		m.collapseOrJumpToParent()
		return m, nil
	}
	return m, nil
}

// updateVisualMode handles keys while a row range is selected via "V" (vim
// visual-line mode): motions extend the selection, "d" deletes every
// selected row, ctrl+f (handled earlier, as a global chord) fetches every
// selected repo, and esc/V/q leave visual mode without acting.
func (m Model) updateVisualMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.pendingG {
		m.pendingG = false
		if key == "g" {
			m.cursor = clampIndex(0, len(m.filtered))
		}
		return m, nil
	}

	switch key {
	case "esc", "V", "q":
		m.mode = modeNormal
		return m, nil
	case "j", "down", "ctrl+n", "ctrl+j":
		m.moveCursor(1)
		return m, nil
	case "k", "up", "ctrl+p", "ctrl+k":
		m.moveCursor(-1)
		return m, nil
	case "g":
		m.pendingG = true
		return m, nil
	case "G":
		if len(m.filtered) > 0 {
			m.cursor = len(m.filtered) - 1
		}
		return m, nil
	case "ctrl+d":
		m.moveCursor(m.halfPage())
		return m, nil
	case "ctrl+u":
		m.moveCursor(-m.halfPage())
		return m, nil
	case "d":
		m.startDeleteVisualSelection()
		return m, nil
	}
	return m, nil
}

// visualSelectionRange returns the [lo, hi] inclusive row indices currently
// spanned by visual mode, ordered regardless of which end the cursor is on.
func (m Model) visualSelectionRange() (int, int) {
	lo, hi := m.visualAnchor, m.cursor
	if lo > hi {
		lo, hi = hi, lo
	}
	return lo, hi
}

func (m *Model) moveCursor(delta int) {
	if len(m.filtered) == 0 {
		return
	}
	m.cursor += delta
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor > len(m.filtered)-1 {
		m.cursor = len(m.filtered) - 1
	}
}

func clampIndex(i, n int) int {
	if n == 0 {
		return 0
	}
	if i < 0 {
		return 0
	}
	if i > n-1 {
		return n - 1
	}
	return i
}

// collapseOrJumpToParent implements vim tree-navigation "h": collapse the
// selected repo if it's expanded, or jump up to the parent repo if the
// selection is one of its worktrees.
func (m *Model) collapseOrJumpToParent() {
	if m.activeView || m.cursor >= len(m.filtered) {
		return
	}
	item := m.filtered[m.cursor]
	if item.wtIdx >= 0 {
		m.cursor = item.parentIdx
		return
	}
	if item.ws.Type == scanner.TypeGitRepo && m.expanded[item.ws.Path] {
		m.expanded[item.ws.Path] = false
		m.refilter()
		m.selectWorkspace(item.ws.Path)
	}
}

func (m Model) inputWidth() int {
	w := m.width - 4
	if w < 20 {
		w = 20
	}
	return w
}

func (m Model) listTitle() string {
	switch {
	case m.pickingSparseDirs:
		return "sparse directories"
	case m.forkingWorktree:
		return "fork branch"
	case m.creatingWorktree:
		return "branches"
	case m.cloningRepo:
		return "clone repository"
	case m.pickingPR:
		if m.sparseCheckout {
			return "pull requests [sparse]"
		}
		return "pull requests"
	case m.pickingAgent:
		return "launch agent"
	case m.activeView:
		return "active"
	default:
		return "workspaces"
	}
}

func (m Model) listCounter() string {
	switch {
	case m.pickingSparseDirs:
		if len(m.sparseDirsFiltered) > 0 {
			return fmt.Sprintf("%d/%d", m.sparseDirsCursor+1, len(m.sparseDirsFiltered))
		}
	case m.forkingWorktree, m.cloningRepo:
		return ""
	case m.creatingWorktree:
		if len(m.branchFiltered) > 0 {
			return fmt.Sprintf("%d/%d", m.branchCursor+1, len(m.branchFiltered))
		}
	case m.pickingPR:
		if len(m.prFiltered) > 0 {
			return fmt.Sprintf("%d/%d", m.prCursor+1, len(m.prFiltered))
		}
	case m.pickingAgent:
		if len(m.cfg.Agents) > 0 {
			return fmt.Sprintf("%d/%d", m.agentCursor+1, len(m.cfg.Agents))
		}
	default:
		if len(m.filtered) > 0 {
			return fmt.Sprintf("%d/%d", m.cursor+1, len(m.filtered))
		}
	}
	return ""
}

func (m Model) View() string {
	if m.quitting {
		return ""
	}

	var header strings.Builder
	header.WriteString(styleTitle.PaddingBottom(0).Render("gwn") + "  " + m.renderViewTabs() + "\n")

	inputBorder := styleInput
	if m.cfg.VimMode && m.mode == modeNormal {
		inputBorder = inputBorder.BorderForeground(colSurface1)
	}
	header.WriteString(inputBorder.Width(m.inputWidth()).Render(m.input.View()) + "\n")

	footer := m.renderFooter()
	footerLines := strings.Count(footer, "\n") + 1
	bodyHeight := m.listHeightForFooter(footerLines)

	var body strings.Builder
	switch {
	case m.pickingSparseDirs:
		if s := m.renderSparseDirList(); s != "" {
			body.WriteString(s)
		}
	case m.forkingWorktree:
		line := styleHints.Render(" creating new branch from " + m.forkBaseLabel())
		if m.sparseCheckout {
			line += " " + styleSessionActive.Render("[sparse]")
		}
		body.WriteString(line)
	case m.creatingWorktree:
		if s := m.renderBranchList(); s != "" {
			body.WriteString(s)
		}
	case m.cloningRepo:
		body.WriteString(m.renderCloneForm())
	case m.pickingPR:
		if s := m.renderPRList(); s != "" {
			body.WriteString(s)
		}
	case m.pickingAgent:
		body.WriteString(m.renderAgentPicker())
	case m.activeView && len(m.filtered) == 0:
		body.WriteString(styleHints.Render(" no active worktrees — tab: back to all workspaces"))
	default:
		start, end := m.visibleRange(bodyHeight)
		for i := start; i < end && i < len(m.filtered); i++ {
			if i > start {
				body.WriteString("\n")
			}
			body.WriteString(m.renderItem(i))
		}
	}

	listBox := renderListBox(m.listTitle(), m.listCounter(), body.String(), m.inputWidth(), bodyHeight)
	return indentLines(header.String()+listBox+"\n"+footer, " ")
}

func indentLines(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

func renderListBox(title, rightTitle, body string, innerWidth, bodyHeight int) string {
	if innerWidth < 12 {
		innerWidth = 12
	}
	if bodyHeight < 1 {
		bodyHeight = 1
	}

	top := styleHintBorder.Render("╭") +
		renderListBorderTop(title, rightTitle, innerWidth) +
		styleHintBorder.Render("╮")
	bottom := styleHintBorder.Render("╰" + strings.Repeat("─", innerWidth) + "╯")
	leftEdge := styleHintBorder.Render("│")
	rightEdge := styleHintBorder.Render("│")

	var rawLines []string
	if body != "" {
		rawLines = strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	}
	if len(rawLines) > bodyHeight {
		rawLines = rawLines[:bodyHeight]
	}

	clip := lipgloss.NewStyle().MaxWidth(innerWidth)
	lines := make([]string, 0, bodyHeight+2)
	lines = append(lines, top)
	for i := 0; i < bodyHeight; i++ {
		line := ""
		if i < len(rawLines) {
			line = rawLines[i]
			if lipgloss.Width(line) > innerWidth {
				line = clip.Render(line)
			}
		}
		lines = append(lines, leftEdge+padRight(line, innerWidth)+rightEdge)
	}
	lines = append(lines, bottom)
	return strings.Join(lines, "\n")
}

func renderListBorderTop(leftTitle, rightTitle string, width int) string {
	if rightTitle == "" {
		return renderBorderTitle(leftTitle, colSubtext, false, width)
	}
	leftW := 0
	if leftTitle != "" {
		leftW = 3 + lipgloss.Width(leftTitle)
	}
	rightW := 3 + lipgloss.Width(rightTitle)
	fill := width - leftW - rightW
	if fill < 1 {
		return renderBorderTitle(leftTitle, colSubtext, false, width)
	}
	var b strings.Builder
	if leftTitle != "" {
		b.WriteString(styleHintBorder.Render("─ "))
		b.WriteString(lipgloss.NewStyle().Foreground(colSubtext).Render(leftTitle))
		b.WriteString(styleHintBorder.Render(" "))
	}
	b.WriteString(styleHintBorder.Render(strings.Repeat("─", fill)))
	b.WriteString(styleHintBorder.Render(" "))
	b.WriteString(lipgloss.NewStyle().Foreground(colOverlay).Render(rightTitle))
	b.WriteString(styleHintBorder.Render(" ─"))
	return b.String()
}

type keyHint struct {
	key    string
	desc   string
	global bool
}

func (m Model) renderFooter() string {
	var parts []string
	if m.err != nil {
		parts = append(parts, renderErrorBox(m.err.Error(), m.inputWidth()))
	}
	if status := m.activeSpinnerStatus(); status != "" {
		frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
		parts = append(parts, renderStatusBox(frame, status, m.inputWidth()))
	}
	if m.confirmingDelete {
		parts = append(parts, m.renderDeleteConfirm())
	}

	badge, badgeColor, local, global := m.footerHints()
	parts = append(parts, renderHintBox(badge, badgeColor, local, global, m.inputWidth()))
	return strings.Join(parts, "\n")
}

func (m Model) activeSpinnerStatus() string {
	if m.busyStatus != "" {
		return m.busyStatus
	}
	switch {
	case m.pickingPR && m.prSearching:
		return "searching PRs..."
	case m.pickingPR && m.prLoading && len(m.prAll) == 0:
		return "loading PRs..."
	case m.creatingWorktree && m.branchLoading && len(m.branchAll) == 0:
		return "loading branches..."
	case m.pickingSparseDirs && m.sparseDirsLoading && len(m.sparseDirsAll) == 0:
		return "loading directories..."
	case m.importingReview:
		return "importing review..."
	case len(m.fetchingPaths) == 1:
		for p := range m.fetchingPaths {
			return fmt.Sprintf("fetching %s...", filepath.Base(p))
		}
	case len(m.fetchingPaths) > 1:
		return fmt.Sprintf("fetching %d repos...", len(m.fetchingPaths))
	}
	return ""
}

func renderStatusBox(frame, msg string, innerWidth int) string {
	if innerWidth < 12 {
		innerWidth = 12
	}
	contentWidth := innerWidth - 2

	top := styleStatusBorder.Render("╭" + strings.Repeat("─", innerWidth) + "╮")
	bottom := styleStatusBorder.Render("╰" + strings.Repeat("─", innerWidth) + "╯")

	prefixW := lipgloss.Width(frame) + 1
	maxMsg := contentWidth - prefixW
	if maxMsg < 1 {
		maxMsg = 1
	}
	text := truncateString(msg, maxMsg)
	pad := contentWidth - prefixW - lipgloss.Width(text)
	if pad < 0 {
		pad = 0
	}

	body := styleStatusBorder.Render("│") + " " +
		styleSpinner.Render(frame) + " " +
		styleStatusText.Render(text) + strings.Repeat(" ", pad) +
		" " + styleStatusBorder.Render("│")

	return top + "\n" + body + "\n" + bottom
}

func renderErrorBox(msg string, innerWidth int) string {
	if innerWidth < 12 {
		innerWidth = 12
	}
	contentWidth := innerWidth - 2

	title := styleErrorText.Bold(true).Render("error")
	fill := innerWidth - 3 - len("error")
	if fill < 0 {
		fill = 0
	}
	top := styleErrorBorder.Render("╭─ ") + title + styleErrorBorder.Render(" "+strings.Repeat("─", fill)+"╮")
	bottom := styleErrorBorder.Render("╰" + strings.Repeat("─", innerWidth) + "╯")

	wrapped := wrapErrorLines(msg, contentWidth, 6)
	leftEdge := styleErrorBorder.Render("│") + " "
	rightEdge := " " + styleErrorBorder.Render("│")

	lines := make([]string, 0, len(wrapped)+2)
	lines = append(lines, top)
	for _, l := range wrapped {
		lines = append(lines, leftEdge+styleErrorText.Render(padRight(l, contentWidth))+rightEdge)
	}
	lines = append(lines, bottom)
	return strings.Join(lines, "\n")
}

func wrapErrorLines(msg string, width, maxLines int) []string {
	msg = strings.ReplaceAll(msg, "\r\n", "\n")
	msg = strings.ReplaceAll(msg, "\r", "\n")
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return []string{""}
	}

	var out []string
	for _, raw := range strings.Split(msg, "\n") {
		raw = strings.TrimRight(raw, " \t")
		if raw == "" {
			continue
		}
		for lipgloss.Width(raw) > width {
			cut := wrapCutPoint(raw, width)
			out = append(out, strings.TrimRight(raw[:cut], " "))
			raw = strings.TrimLeft(raw[cut:], " ")
		}
		out = append(out, raw)
	}
	if len(out) == 0 {
		return []string{""}
	}
	if maxLines > 0 && len(out) > maxLines {
		out = out[:maxLines]
		out[maxLines-1] = truncateString(out[maxLines-1], width-1) + "…"
		if lipgloss.Width(out[maxLines-1]) > width {
			out[maxLines-1] = truncateString(out[maxLines-1], width)
		}
	}
	return out
}

func wrapCutPoint(s string, maxWidth int) int {
	lastSpace := -1
	w := 0
	for i, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > maxWidth {
			if lastSpace > 0 {
				return lastSpace
			}
			if i == 0 {
				return len(string(r))
			}
			return i
		}
		if r == ' ' {
			lastSpace = i
		}
		w += rw
	}
	return len(s)
}

func (m Model) footerHints() (string, lipgloss.Color, []keyHint, []keyHint) {
	switch {
	case m.confirmingDelete:
		hints := []keyHint{{key: "y/enter", desc: "confirm"}}
		if hasDeletableBranch(m.deleteTargets) {
			desc := "confirm + delete branch"
			if len(m.deleteTargets) > 1 {
				desc = "confirm + delete branches"
			}
			hints = append(hints, keyHint{key: "b", desc: desc})
		}
		hints = append(hints, keyHint{key: "any key", desc: "cancel"})
		return "", "", hints, nil
	case m.pickingSparseDirs:
		n := len(m.sparseDirsSelected)
		var action string
		if m.sparseKind == sparseTargetEdit {
			if n == 0 {
				action = "disable sparse"
			} else {
				action = fmt.Sprintf("update sparse (%d)", n)
			}
		} else {
			action = "full checkout"
			if n > 0 {
				action = fmt.Sprintf("sparse checkout (%d)", n)
			}
		}
		escDesc := "back"
		if m.sparseKind == sparseTargetEdit {
			escDesc = "cancel"
		}
		return "", "", []keyHint{
			{key: "space/tab", desc: "toggle"},
			{key: "enter", desc: action},
			{key: "esc", desc: escDesc},
		}, nil
	case m.forkingWorktree:
		return "", "", []keyHint{
			{key: "enter", desc: "fork from " + m.forkBaseLabel()},
			{key: "^s", desc: "sparse [" + m.sparseToggleLabel() + "]"},
			{key: "esc", desc: "cancel"},
		}, nil
	case m.creatingWorktree:
		return "", "", []keyHint{
			{key: "enter", desc: "checkout"},
			{key: "^f", desc: "fork from selected"},
			{key: "^s", desc: "sparse [" + m.sparseToggleLabel() + "]"},
			{key: "tab", desc: m.branchSourceLabel()},
			{key: "esc", desc: "cancel"},
		}, nil
	case m.cloningRepo:
		return "", "", []keyHint{
			{key: "enter", desc: "clone"},
			{key: "tab", desc: "toggle monorepo"},
			{key: "esc", desc: "cancel"},
		}, nil
	case m.pickingPR:
		return "", "", []keyHint{
			{key: "enter", desc: "checkout PR"},
			{key: "^f", desc: "search GitHub"},
			{key: "^s", desc: "sparse [" + m.sparseToggleLabel() + "]"},
			{key: "esc", desc: "cancel"},
		}, nil
	case m.pickingAgent:
		return "", "", []keyHint{
			{key: "enter", desc: "launch agent"},
			{key: "j/k", desc: "move"},
			{key: "esc", desc: "cancel"},
		}, nil
	case m.cfg.VimMode && m.mode == modeVisual:
		return "VISUAL", colMauve, []keyHint{
			{key: "j/k", desc: "extend"},
			{key: "gg/G", desc: "top/bottom"},
			{key: "^d/^u", desc: "half page"},
			{key: "d", desc: "delete selected"},
			{key: "^f", desc: "fetch selected"},
			{key: "esc/V", desc: "cancel"},
		}, nil
	}

	tabDesc := "active view"
	if m.activeView {
		tabDesc = "all view"
	}

	if m.cfg.VimMode && m.mode == modeNormal {
		global := []keyHint{
			{key: "tab", desc: tabDesc, global: true},
			{key: "^g", desc: "clone repo", global: true},
			{key: "^o", desc: "resources", global: true},
			{key: "^p", desc: "prune merged", global: true},
			{key: "q", desc: "quit", global: true},
		}
		if m.activeView {
			return "NORMAL", colBlue, []keyHint{
				{key: "i /", desc: "search"},
				{key: "j/k", desc: "move"},
				{key: "gg/G", desc: "top/bottom"},
				{key: "^d/^u", desc: "half page"},
				{key: "enter/l", desc: "open"},
				{key: "V", desc: "visual"},
				{key: "^t", desc: "new worktree"},
				{key: "^f", desc: "fetch"},
				{key: "dd/^x", desc: "delete"},
				{key: "^r", desc: "review PRs"},
				{key: "^y", desc: "import review"},
				{key: "^s", desc: "sparse dirs"},
				{key: "^a", desc: "launch agent"},
			}, global
		}
		return "NORMAL", colBlue, []keyHint{
			{key: "i /", desc: "search"},
			{key: "j/k", desc: "move"},
			{key: "gg/G", desc: "top/bottom"},
			{key: "^d/^u", desc: "half page"},
			{key: "enter/l", desc: "open/expand"},
			{key: "h", desc: "collapse"},
			{key: "V", desc: "visual"},
			{key: "^t", desc: "new worktree"},
			{key: "^f", desc: "fetch"},
			{key: "dd/^x", desc: "delete"},
			{key: "^r", desc: "review PRs"},
			{key: "^y", desc: "import review"},
			{key: "^s", desc: "sparse dirs"},
		}, global
	}

	if m.cfg.VimMode {
		local := []keyHint{
			{key: "esc", desc: "normal mode"},
			{key: "enter", desc: "open"},
			{key: "↑/↓", desc: "navigate"},
			{key: "^t", desc: "new worktree"},
			{key: "^f", desc: "fetch"},
			{key: "^x", desc: "delete"},
			{key: "^r", desc: "review PRs"},
			{key: "^y", desc: "import review"},
			{key: "^s", desc: "sparse dirs"},
		}
		if m.activeView {
			local = append(local, keyHint{key: "^a", desc: "launch agent"})
		}
		global := []keyHint{
			{key: "tab", desc: tabDesc, global: true},
			{key: "^g", desc: "clone repo", global: true},
			{key: "^o", desc: "resources", global: true},
			{key: "^p", desc: "prune merged", global: true},
		}
		return "INSERT", colGreen, local, global
	}

	local := []keyHint{
		{key: "enter", desc: "open"},
		{key: "↑/↓", desc: "navigate"},
		{key: "^t", desc: "new worktree"},
		{key: "^f", desc: "fetch"},
		{key: "^x", desc: "delete"},
		{key: "^r", desc: "review PRs"},
		{key: "^y", desc: "import review"},
		{key: "^s", desc: "sparse dirs"},
	}
	if m.activeView {
		local = append(local, keyHint{key: "^a", desc: "launch agent"})
	}
	global := []keyHint{
		{key: "tab", desc: tabDesc, global: true},
		{key: "^g", desc: "clone repo", global: true},
		{key: "^o", desc: "resources", global: true},
		{key: "^p", desc: "prune merged", global: true},
		{key: "esc/^c", desc: "quit", global: true},
	}
	return "", "", local, global
}

const (
	hintKeyDescGap = 2
	hintColGap     = 3
)

func renderHintBox(badge string, badgeColor lipgloss.Color, local, global []keyHint, innerWidth int) string {
	if innerWidth < 12 {
		innerWidth = 12
	}

	if len(global) > 0 {
		gKeyW, gDescW := 0, 0
		for _, h := range global {
			if w := lipgloss.Width(h.key); w > gKeyW {
				gKeyW = w
			}
			if w := lipgloss.Width(h.desc); w > gDescW {
				gDescW = w
			}
		}
		rightInnerW := gKeyW + hintKeyDescGap + gDescW + 2
		const globalTitle = "global"
		if minTitleW := lipgloss.Width(globalTitle) + 4; rightInnerW < minTitleW {
			rightInnerW = minTitleW
		}
		leftInnerW := innerWidth - 1 - rightInnerW
		if leftInnerW >= 20 {
			return renderSplitHintBox(badge, badgeColor, globalTitle, local, global, leftInnerW, rightInnerW)
		}
		// Terminal too narrow for a side-by-side split: merge into one box
		// while preserving the global key color.
		combined := make([]keyHint, 0, len(local)+len(global))
		combined = append(combined, local...)
		combined = append(combined, global...)
		local = combined
	}

	contentWidth := innerWidth - 2
	rows := layoutHintGrid(local, contentWidth, 4)

	top := styleHintBorder.Render("╭") + renderBorderTitle(badge, badgeColor, true, innerWidth) + styleHintBorder.Render("╮")
	bottom := styleHintBorder.Render("╰" + strings.Repeat("─", innerWidth) + "╯")
	leftEdge := styleHintBorder.Render("│") + " "
	rightEdge := " " + styleHintBorder.Render("│")

	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, top)
	for _, r := range rows {
		lines = append(lines, leftEdge+r+rightEdge)
	}
	lines = append(lines, bottom)
	return strings.Join(lines, "\n")
}

func renderSplitHintBox(badge string, badgeColor lipgloss.Color, rightTitle string, local, global []keyHint, leftInnerW, rightInnerW int) string {
	leftContentW := leftInnerW - 2
	rightContentW := rightInnerW - 2

	leftRows := layoutHintGrid(local, leftContentW, 3)
	rightRows := layoutHintGrid(global, rightContentW, 1)

	totalRows := len(leftRows)
	if len(rightRows) > totalRows {
		totalRows = len(rightRows)
	}
	leftBlank := strings.Repeat(" ", leftContentW)
	rightBlank := strings.Repeat(" ", rightContentW)

	top := styleHintBorder.Render("╭") +
		renderBorderTitle(badge, badgeColor, true, leftInnerW) +
		styleHintBorder.Render("┬") +
		renderBorderTitle(rightTitle, colMauve, false, rightInnerW) +
		styleHintBorder.Render("╮")
	bottom := styleHintBorder.Render("╰" + strings.Repeat("─", leftInnerW) + "┴" + strings.Repeat("─", rightInnerW) + "╯")

	leftEdge := styleHintBorder.Render("│") + " "
	midEdge := " " + styleHintBorder.Render("│") + " "
	rightEdge := " " + styleHintBorder.Render("│")

	lines := make([]string, 0, totalRows+2)
	lines = append(lines, top)
	for i := 0; i < totalRows; i++ {
		l := leftBlank
		if i < len(leftRows) {
			l = leftRows[i]
		}
		r := rightBlank
		if i < len(rightRows) {
			r = rightRows[i]
		}
		lines = append(lines, leftEdge+l+midEdge+r+rightEdge)
	}
	lines = append(lines, bottom)
	return strings.Join(lines, "\n")
}

func renderBorderTitle(title string, color lipgloss.Color, bold bool, width int) string {
	if title == "" {
		return styleHintBorder.Render(strings.Repeat("─", width))
	}
	s := lipgloss.NewStyle().Foreground(color)
	if bold {
		s = s.Bold(true)
	}
	fill := width - 3 - lipgloss.Width(title)
	if fill < 0 {
		fill = 0
	}
	return styleHintBorder.Render("─ ") + s.Render(title) + styleHintBorder.Render(" "+strings.Repeat("─", fill))
}

func layoutHintGrid(hints []keyHint, contentWidth, maxCols int) []string {
	if len(hints) == 0 {
		return nil
	}
	cols, rows := 1, len(hints)
	var keyW, descW []int

	limit := maxCols
	if len(hints) < limit {
		limit = len(hints)
	}
	for c := limit; c >= 1; c-- {
		r := (len(hints) + c - 1) / c
		if (c-1)*r >= len(hints) {
			continue
		}
		kw := make([]int, c)
		dw := make([]int, c)
		for col := 0; col < c; col++ {
			for row := 0; row < r; row++ {
				idx := col*r + row
				if idx >= len(hints) {
					break
				}
				if w := lipgloss.Width(hints[idx].key); w > kw[col] {
					kw[col] = w
				}
				if w := lipgloss.Width(hints[idx].desc); w > dw[col] {
					dw[col] = w
				}
			}
		}
		total := (c - 1) * hintColGap
		for col := 0; col < c; col++ {
			total += kw[col] + hintKeyDescGap + dw[col]
		}
		if total <= contentWidth || c == 1 {
			cols, rows = c, r
			keyW, descW = kw, dw
			break
		}
	}

	out := make([]string, 0, rows)
	for r := 0; r < rows; r++ {
		var row strings.Builder
		rowWidth := 0
		for c := 0; c < cols; c++ {
			idx := c*rows + r
			if idx >= len(hints) {
				break
			}
			if c > 0 {
				row.WriteString(strings.Repeat(" ", hintColGap))
				rowWidth += hintColGap
			}
			h := hints[idx]
			k := padRight(h.key, keyW[c])
			d := h.desc
			if cols == 1 && keyW[0]+hintKeyDescGap+lipgloss.Width(d) > contentWidth {
				maxDesc := contentWidth - keyW[0] - hintKeyDescGap
				if maxDesc < 1 {
					d = ""
				} else {
					d = truncateString(d, maxDesc)
				}
			} else if c < cols-1 {
				d = padRight(d, descW[c])
			}
			keyStyle := styleHintKey
			if h.global {
				keyStyle = styleHintGlobalKey
			}
			cell := keyStyle.Render(k) + strings.Repeat(" ", hintKeyDescGap) + styleHintDesc.Render(d)
			row.WriteString(cell)
			rowWidth += lipgloss.Width(k) + hintKeyDescGap + lipgloss.Width(d)
		}
		if pad := contentWidth - rowWidth; pad > 0 {
			row.WriteString(strings.Repeat(" ", pad))
		}
		out = append(out, row.String())
	}
	return out
}

func padRight(s string, width int) string {
	pad := width - lipgloss.Width(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

// renderViewTabs renders the "active"/"all" tab strip that tab toggles
// between, highlighting whichever one is currently showing — the same idea
// as tmux bolding the current window in its status line.
func (m Model) renderViewTabs() string {
	active, all := styleTabInactive, styleTabInactive
	if m.activeView {
		active = styleTabActive
	} else {
		all = styleTabActive
	}
	return active.Render("active") + " " + all.Render("all")
}

// listHeight returns the number of item rows that fit in the terminal,
// matching the layout accounting used by View.
func (m Model) listHeight() int {
	footerLines := strings.Count(m.renderFooter(), "\n") + 1
	return m.listHeightForFooter(footerLines)
}

func (m Model) listHeightForFooter(footerLines int) int {
	h := m.height - 6 - footerLines
	if h < 1 {
		h = 1
	}
	return h
}

// halfPage returns the vim ctrl+d/ctrl+u scroll distance: half a screen of items.
func (m Model) halfPage() int {
	h := m.listHeight() / 2
	if h < 1 {
		h = 1
	}
	return h
}

func withBg(s lipgloss.Style, bg lipgloss.Color) lipgloss.Style {
	if bg == "" {
		return s
	}
	return s.Background(bg)
}

func bgSpaces(n int, bg lipgloss.Color) string {
	if n <= 0 {
		return ""
	}
	s := strings.Repeat(" ", n)
	if bg == "" {
		return s
	}
	return lipgloss.NewStyle().Background(bg).Render(s)
}

func padLeftBg(s string, width int, bg lipgloss.Color) string {
	pad := width - lipgloss.Width(s)
	if pad <= 0 {
		return s
	}
	return bgSpaces(pad, bg) + s
}

func matchIndexSet(indices []int, slashPos int) map[int]bool {
	if len(indices) == 0 {
		return nil
	}
	set := make(map[int]bool, len(indices))
	for _, idx := range indices {
		if slashPos >= 0 {
			switch {
			case idx == slashPos:
				idx = slashPos + 1
			case idx > slashPos:
				idx += 2
			}
		}
		set[idx] = true
	}
	return set
}

func renderHighlighted(text string, matches map[int]bool, baseStyle, matchStyle lipgloss.Style) string {
	if len(matches) == 0 {
		return baseStyle.Render(text)
	}
	var b strings.Builder
	var run strings.Builder
	inMatch := false
	flush := func() {
		if run.Len() == 0 {
			return
		}
		if inMatch {
			b.WriteString(matchStyle.Render(run.String()))
		} else {
			b.WriteString(baseStyle.Render(run.String()))
		}
		run.Reset()
	}
	for byteIdx, r := range text {
		m := matches[byteIdx]
		if m != inMatch {
			flush()
			inMatch = m
		}
		run.WriteRune(r)
	}
	flush()
	return b.String()
}

func renderFlatWorktreeLabel(label string, slashPos int, matches map[int]bool, repoStyle, sepStyle, branchStyle, matchStyle lipgloss.Style) string {
	var b strings.Builder
	var run strings.Builder
	curKind := -1
	styleFor := func(kind int) lipgloss.Style {
		switch kind {
		case 0:
			return matchStyle
		case 1:
			return repoStyle
		case 2:
			return sepStyle
		default:
			return branchStyle
		}
	}
	flush := func() {
		if run.Len() == 0 {
			return
		}
		b.WriteString(styleFor(curKind).Render(run.String()))
		run.Reset()
	}
	for byteIdx, r := range label {
		kind := 3
		switch {
		case matches[byteIdx]:
			kind = 0
		case byteIdx < slashPos:
			kind = 1
		case byteIdx < slashPos+3:
			kind = 2
		}
		if kind != curKind {
			flush()
			curKind = kind
		}
		run.WriteRune(r)
	}
	flush()
	return b.String()
}

func (m Model) anyVisibleAgentHasState() bool {
	for _, item := range m.filtered {
		if item.agentIdx < 0 {
			continue
		}
		agents := m.agentsFor(item)
		if item.agentIdx >= len(agents) {
			continue
		}
		if item.sessionIdx >= 0 {
			sessions := agents[item.agentIdx].Sessions
			if item.sessionIdx < len(sessions) && sessions[item.sessionIdx].State != "" {
				return true
			}
			continue
		}
		if agents[item.agentIdx].State != "" {
			return true
		}
	}
	return false
}

func (m Model) renderItem(i int) string {
	item := m.filtered[i]
	selected := i == m.cursor
	inVisual := false
	if m.cfg.VimMode && m.mode == modeVisual {
		lo, hi := m.visualSelectionRange()
		inVisual = i >= lo && i <= hi
	}
	ws := item.ws

	var rowBg lipgloss.Color
	accent := " "
	switch {
	case selected:
		rowBg = colSurface
		accent = styleAccentSelected.Render("▎")
	case inVisual:
		rowBg = colSurface1
		accent = styleAccentVisual.Render("▎")
	}

	rowW := m.inputWidth()
	matchStyle := withBg(styleMatch, rowBg)
	treeStyle := withBg(styleTreeGuide, rowBg)
	if selected || inVisual {
		treeStyle = withBg(styleDim, rowBg)
	}

	if item.agentIdx >= 0 {
		agents := m.agentsFor(item)
		if item.agentIdx >= len(agents) {
			return ""
		}
		agent := agents[item.agentIdx]
		baseStyle := withBg(lipgloss.NewStyle().Foreground(colSubtext), rowBg)
		if selected {
			baseStyle = baseStyle.Foreground(colText)
		}

		nameCol := 12
		stateCol := 0
		if m.anyVisibleAgentHasState() {
			stateCol = 10
		}
		rightMargin := 1
		bodyWidth := rowW - nameCol - stateCol - rightMargin

		if item.sessionIdx >= 0 {
			if item.sessionIdx >= len(agent.Sessions) {
				return ""
			}
			sess := agent.Sessions[item.sessionIdx]
			parentBar := "│  "
			if item.agentIdx == len(agents)-1 {
				parentBar = "   "
			}
			guide := "├─ "
			if item.sessionIdx == len(agent.Sessions)-1 {
				guide = "└─ "
			}
			indent := "   "
			renderedIcon := m.renderAgentIcon(sess.State, rowBg)
			prefixW := 1 + len(indent) + lipgloss.Width(parentBar) + lipgloss.Width(guide) + lipgloss.Width(renderedIcon)
			maxTitle := bodyWidth - prefixW
			if maxTitle < 1 {
				maxTitle = 1
			}
			rawTitle := sess.Title
			if rawTitle == "" {
				rawTitle = sess.ID
			}
			title := truncateString(rawTitle, maxTitle)
			usedW := prefixW + lipgloss.Width(title)

			left := accent +
				baseStyle.Render(indent) +
				treeStyle.Render(parentBar+guide) +
				renderedIcon +
				baseStyle.Render(title) +
				bgSpaces(bodyWidth-usedW, rowBg)

			activeLabel := ""
			if sess.Active {
				activeLabel = "active"
			}
			label := withBg(styleDim, rowBg).Render(padLeft(activeLabel, nameCol))
			state := ""
			if stateCol > 0 {
				state = padLeftBg(m.renderAgentState(sess.State, rowBg), stateCol, rowBg)
			}
			return left + label + state + bgSpaces(rightMargin, rowBg)
		}

		guide := "├─ "
		if item.agentIdx == len(agents)-1 {
			guide = "└─ "
		}
		indent := "   "
		renderedIcon := m.renderAgentIcon(agent.State, rowBg)
		prefixW := 1 + len(indent) + lipgloss.Width(guide) + lipgloss.Width(renderedIcon)
		maxTitle := bodyWidth - prefixW
		if maxTitle < 1 {
			maxTitle = 1
		}
		parentPath := ws.Path
		if item.wtIdx >= 0 && item.wtIdx < len(ws.Worktrees) {
			parentPath = ws.Worktrees[item.wtIdx].Path
		}
		title := agentTitle(agent, parentPath, maxTitle)
		usedW := prefixW + lipgloss.Width(title)

		left := accent +
			baseStyle.Render(indent) +
			treeStyle.Render(guide) +
			renderedIcon +
			baseStyle.Render(title) +
			bgSpaces(bodyWidth-usedW, rowBg)

		displayName := truncateString(agentDisplayName(agent.Name), nameCol-1)
		label := withBg(styleAgentName, rowBg).Render(padLeft(" "+displayName, nameCol))
		state := ""
		if stateCol > 0 {
			state = padLeftBg(m.renderAgentState(agent.State, rowBg), stateCol, rowBg)
		}
		return left + label + state + bgSpaces(rightMargin, rowBg)
	}

	if item.wtIdx >= 0 {
		wt := ws.Worktrees[item.wtIdx]
		baseStyle := withBg(lipgloss.NewStyle().Foreground(colSubtext), rowBg)
		if selected {
			baseStyle = baseStyle.Foreground(colText).Bold(true)
		}

		label := wt.Branch
		wtIcon := m.worktreeIcon()
		wtIconStyle := withBg(styleIconGit, rowBg)
		slashPos := -1
		isFlat := m.activeView || item.parentIdx < 0
		if isFlat {
			label = ws.Name + " / " + wt.Branch
			slashPos = len(ws.Name)
			if ws.IsMonorepo {
				wtIcon = m.monorepoIcon()
				wtIconStyle = withBg(styleIconMonorepo, rowBg)
			}
		}

		trailingBlock := m.renderStatusBlock(wt.Dirty, wt.MergedLocal, wt.PushedRemote, wt.LastCommit,
			wt.HasSession, wt.MemoryBytes, wt.CPUPercent, aggregateAgentState(wt.Agents), m.importingReview && selected, rowBg)
		rightMargin := 1
		bodyWidth := rowW - lipgloss.Width(trailingBlock) - rightMargin

		var prefix strings.Builder
		prefixW := 1
		prefix.WriteString(accent)
		if isFlat {
			prefix.WriteString(wtIconStyle.Render(" " + wtIcon))
			prefixW += 1 + lipgloss.Width(wtIcon)
		} else {
			guide := "└─ "
			if i+1 < len(m.filtered) && m.filtered[i+1].wtIdx >= 0 && m.filtered[i+1].parentIdx == item.parentIdx {
				guide = "├─ "
			}
			prefix.WriteString(baseStyle.Render(" "))
			prefix.WriteString(treeStyle.Render(guide))
			prefix.WriteString(wtIconStyle.Render(wtIcon))
			prefixW += 1 + lipgloss.Width(guide) + lipgloss.Width(wtIcon)
		}

		sparseBadge := ""
		sparseBadgeW := 0
		if len(wt.SparseDirs) > 0 {
			badgeText := sparseBadgeText(wt.SparseDirs)
			sparseBadge = withBg(lipgloss.NewStyle().Foreground(colOverlay), rowBg).Render(" " + badgeText)
			sparseBadgeW = 1 + lipgloss.Width(badgeText)
		}

		maxLabel := bodyWidth - prefixW - sparseBadgeW
		if maxLabel < 4 {
			sparseBadge = ""
			sparseBadgeW = 0
			maxLabel = bodyWidth - prefixW
		}
		if maxLabel > 1 && lipgloss.Width(label) > maxLabel {
			label = truncateString(label, maxLabel)
		}
		usedW := prefixW + lipgloss.Width(label) + sparseBadgeW
		var renderedLabel string
		if isFlat {
			repoStyle := withBg(lipgloss.NewStyle().Foreground(colText).Bold(true), rowBg)
			sepStyle := withBg(styleDim, rowBg)
			renderedLabel = renderFlatWorktreeLabel(label, slashPos, matchIndexSet(item.matchIdx, slashPos), repoStyle, sepStyle, baseStyle, matchStyle)
		} else {
			renderedLabel = renderHighlighted(label, matchIndexSet(item.matchIdx, slashPos), baseStyle, matchStyle)
		}

		return prefix.String() + renderedLabel + sparseBadge + bgSpaces(bodyWidth-usedW, rowBg) + trailingBlock + bgSpaces(rightMargin, rowBg)
	}

	baseStyle := withBg(lipgloss.NewStyle().Foreground(colText), rowBg)
	if selected {
		baseStyle = baseStyle.Bold(true)
	}

	icon := m.icon(ws)
	iconStyle := withBg(m.iconStyle(ws), rowBg)
	expandHint := ""
	if !m.activeView && canExpand(ws) {
		if m.expanded[ws.Path] {
			expandHint = " ▾"
		} else {
			expandHint = " ▸"
		}
	}

	branch := ""
	if ws.Branch != "" {
		branch = withBg(styleBranch, rowBg).Render(" " + ws.Branch)
	}
	dirty, mergedLocal, pushedRemote, lastCommit := false, false, false, time.Time{}
	if self, ok := selfWorktree(ws); ok {
		dirty, mergedLocal, pushedRemote, lastCommit = self.Dirty, self.MergedLocal, self.PushedRemote, self.LastCommit
	}
	trailingBlock := m.renderStatusBlock(dirty, mergedLocal, pushedRemote, lastCommit,
		ws.HasSession, ws.MemoryBytes, ws.CPUPercent, aggregateAgentState(ws.Agents), m.fetchingPaths[ws.Path], rowBg)

	rightMargin := 1
	trailing := lipgloss.Width(branch) + lipgloss.Width(trailingBlock) + rightMargin
	bodyWidth := rowW - trailing

	prefixW := 2 + lipgloss.Width(icon) // accent + space + icon
	hintW := lipgloss.Width(expandHint)
	name := ws.Name
	if maxName := bodyWidth - prefixW - hintW; maxName > 1 && lipgloss.Width(name) > maxName {
		name = truncateString(name, maxName)
	}
	usedW := prefixW + lipgloss.Width(name) + hintW
	renderedName := renderHighlighted(name, matchIndexSet(item.matchIdx, -1), baseStyle, matchStyle)

	return accent +
		iconStyle.Render(" "+icon) +
		renderedName +
		baseStyle.Render(expandHint) +
		bgSpaces(bodyWidth-usedW, rowBg) +
		branch +
		trailingBlock +
		bgSpaces(rightMargin, rowBg)
}

// selfWorktree returns the WorktreeInfo for ws's own directory — the
// implicit main worktree of a plain repo, which shares ws.Path — so the
// top-level row can show the same dirty/merged/pushed/age status a linked
// worktree row would. A bare-layout repo has no working tree of its own
// (only its Worktrees do), so it never matches.
func selfWorktree(ws scanner.Workspace) (scanner.WorktreeInfo, bool) {
	if ws.IsBare {
		return scanner.WorktreeInfo{}, false
	}
	for _, wt := range ws.Worktrees {
		if wt.Path == ws.Path {
			return wt, true
		}
	}
	return scanner.WorktreeInfo{}, false
}

// Column widths for the fixed-width status block shared by workspace and
// worktree rows: the dirty/merged/pushed badges, commit age, resource
// usage, session dot, and agent hint each reserve the same number of
// cells on every row, present or not, so they land in the same column
// down the list instead of shifting around based on which fields a given
// row happens to have (contrast the ragged alignment you get without this,
// e.g. "1.8G 12%" vs "929M 13%" starting at different offsets).
const (
	colDirty  = 2
	colMerged = 2
	colPushed = 2
	colAge    = 10
	colUsage  = 10
	colAgent  = 2
)

// renderStatusBlock renders the fixed-width badge/age/usage/agent block
// shared by workspace rows and worktree rows (see column widths above).
// spinning overrides the trailing slot with a busy spinner frame, e.g. while
// a fetch or review import is running against this row.
func (m Model) renderStatusBlock(dirty, mergedLocal, pushedRemote bool, lastCommit time.Time,
	hasSession bool, memoryBytes uint64, cpuPercent float64, agentState scanner.AgentState, spinning bool, rowBg lipgloss.Color) string {
	dirtyCol := ""
	if dirty {
		dirtyCol = withBg(styleDirty, rowBg).Render(" " + iconDirty)
	}
	mergedCol := ""
	if mergedLocal {
		mergedCol = withBg(styleMerged, rowBg).Render(" " + iconMerged)
	}
	pushedCol := ""
	if pushedRemote {
		pushedCol = withBg(stylePushed, rowBg).Render(" " + iconPushed)
	}
	ageCol := ""
	if !lastCommit.IsZero() {
		ageCol = withBg(styleLastCommit, rowBg).Render(" " + humanizeSince(lastCommit))
	}
	agentCol := m.renderAgentHint(hasSession, agentState, rowBg)
	if spinning {
		agentCol = withBg(styleSpinner, rowBg).Render(" " + spinnerFrames[m.spinnerFrame%len(spinnerFrames)])
	}
	return padLeftBg(dirtyCol, colDirty, rowBg) +
		padLeftBg(mergedCol, colMerged, rowBg) +
		padLeftBg(pushedCol, colPushed, rowBg) +
		padLeftBg(ageCol, colAge, rowBg) +
		m.renderUsageCol(hasSession, memoryBytes, cpuPercent, rowBg) +
		padLeftBg(agentCol, colAgent, rowBg)
}

func (m Model) renderUsageCol(hasSession bool, memoryBytes uint64, cpuPercent float64, rowBg lipgloss.Color) string {
	if !m.showResources {
		return ""
	}
	return padLeftBg(m.renderResourceUsage(hasSession, memoryBytes, cpuPercent, rowBg), colUsage, rowBg)
}

func (m Model) renderResourceUsage(hasSession bool, memoryBytes uint64, cpuPercent float64, rowBg lipgloss.Color) string {
	if !hasSession || (memoryBytes == 0 && cpuPercent == 0) {
		return ""
	}
	const (
		memWarn = 1 << 30
		memHigh = 4 << 30
		cpuWarn = 50.0
		cpuHigh = 100.0
	)
	style := styleResource
	switch {
	case memoryBytes >= memHigh || cpuPercent >= cpuHigh:
		style = styleResourceHigh
	case memoryBytes >= memWarn || cpuPercent >= cpuWarn:
		style = styleResourceWarn
	}
	var text string
	switch {
	case cpuPercent < 0.5:
		text = " " + humanizeBytes(memoryBytes)
	case memoryBytes == 0:
		text = fmt.Sprintf(" %.0f%%", cpuPercent)
	default:
		text = fmt.Sprintf(" %s %.0f%%", humanizeBytes(memoryBytes), cpuPercent)
	}
	return withBg(style, rowBg).Render(text)
}

func humanizeBytes(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%dB", bytes)
	}
	value := float64(bytes)
	for _, suffix := range []string{"K", "M", "G", "T"} {
		value /= unit
		if value < unit || suffix == "T" {
			if value >= 10 {
				return fmt.Sprintf("%.0f%s", value, suffix)
			}
			return fmt.Sprintf("%.1f%s", value, suffix)
		}
	}
	return fmt.Sprintf("%dB", bytes)
}

func (m Model) renderAgentIcon(state scanner.AgentState, rowBg lipgloss.Color) string {
	switch state {
	case scanner.AgentStateRunning:
		return withBg(styleAgentWorking, rowBg).Render(spinnerFrames[m.spinnerFrame%len(spinnerFrames)] + " ")
	case scanner.AgentStateAttention:
		return withBg(styleAgentBlocked, rowBg).Render(iconAgentAttention + " ")
	default:
		return withBg(styleAgentIdle, rowBg).Render(m.agentIcon())
	}
}

// renderAgentState renders an agent window's state as a coloured word using
// Herd's vocabulary: "working" (green, actively processing) with a spinner,
// "idle" (grey, done — your turn), "blocked" (red, needs input). Returns ""
// for an unknown state (no producer has written a status file yet).
func (m Model) renderAgentState(state scanner.AgentState, rowBg lipgloss.Color) string {
	switch state {
	case scanner.AgentStateRunning:
		return withBg(styleAgentWorking, rowBg).Render(" " + spinnerFrames[m.spinnerFrame%len(spinnerFrames)] + " working")
	case scanner.AgentStateWaiting:
		return withBg(styleAgentIdle, rowBg).Render(" idle")
	case scanner.AgentStateAttention:
		return withBg(styleAgentBlocked, rowBg).Render(" blocked")
	default:
		return ""
	}
}

// agentDisplayName normalizes Nix wrapper binary names (e.g. ".opencode-wrapp",
// ".claude-wrapped") back to the underlying tool name.
func agentDisplayName(name string) string {
	if strings.HasPrefix(name, ".") {
		if idx := strings.Index(name, "-wrapp"); idx > 1 {
			return name[1:idx]
		}
	}
	return name
}

func isShellName(name string) bool {
	switch strings.ToLower(name) {
	case "zsh", "bash", "fish", "sh", "nu", "nushell":
		return true
	}
	return false
}

func isRedundantPathTitle(title, parentPath string) bool {
	if parentPath == "" {
		return false
	}
	var trimmed string
	switch {
	case strings.HasPrefix(title, ".../"):
		trimmed = strings.TrimPrefix(title, "...")
	case strings.HasPrefix(title, "…/"):
		trimmed = strings.TrimPrefix(title, "…")
	case strings.HasPrefix(title, "~/"):
		trimmed = strings.TrimPrefix(title, "~")
	case strings.HasPrefix(title, "/"):
		trimmed = title
	default:
		return false
	}
	cleanParent := filepath.Clean(parentPath)
	cleanTrimmed := filepath.Clean(trimmed)
	return cleanParent == cleanTrimmed || strings.HasSuffix(cleanParent, cleanTrimmed)
}

// agentTitle returns the text to display as an agent row's main element: the
// title the agent gave its window (opencode writes "OC | <task>"; the "OC |"
// prefix is stripped), truncated to fit max cells, falling back to a clean
// label when the title is uninformative or repeats the parent worktree path.
func agentTitle(agent scanner.AgentWindow, parentPath string, max int) string {
	displayName := agentDisplayName(agent.Name)
	fallback := displayName
	if isShellName(displayName) {
		fallback = "shell"
	}
	title := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(agent.Title), "OC |"))
	if title == "" || strings.EqualFold(title, agent.Name) || strings.EqualFold(title, displayName) ||
		strings.EqualFold(title, "opencode") || strings.EqualFold(title, "OC") ||
		isRedundantPathTitle(title, parentPath) {
		return truncateString(fallback, max)
	}
	return truncateString(title, max)
}

// truncateString shortens s to at most max runes, appending "…" when cut.
func truncateString(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}

// padLeft left-pads s with spaces to at least width cells. If s already fits
// (or exceeds) width, it's returned unchanged.
func padLeft(s string, width int) string {
	pad := width - lipgloss.Width(s)
	if pad <= 0 {
		return s
	}
	return strings.Repeat(" ", pad) + s
}

// aggregateAgentState picks the most urgent state across agents and their
// sessions: attention > running > waiting.
func aggregateAgentState(agents []scanner.AgentWindow) scanner.AgentState {
	rank := func(s scanner.AgentState) int {
		switch s {
		case scanner.AgentStateAttention:
			return 3
		case scanner.AgentStateRunning:
			return 2
		case scanner.AgentStateWaiting:
			return 1
		}
		return 0
	}
	best := scanner.AgentStateNone
	consider := func(s scanner.AgentState) {
		if rank(s) > rank(best) {
			best = s
		}
	}
	for _, a := range agents {
		consider(a.State)
		for _, s := range a.Sessions {
			consider(s.State)
		}
	}
	return best
}

// renderAgentHint renders a small indicator of the most urgent turn state
// among a row's agents (running / waiting on you / needs attention), or ""
// if there's no session or no known state.
func (m Model) renderAgentHint(hasSession bool, state scanner.AgentState, rowBg lipgloss.Color) string {
	if !hasSession {
		return ""
	}
	switch state {
	case scanner.AgentStateRunning:
		return withBg(styleSpinner, rowBg).Render(" " + spinnerFrames[m.spinnerFrame%len(spinnerFrames)])
	case scanner.AgentStateWaiting:
		return withBg(styleAgentHintWaiting, rowBg).Render(" " + iconAgentWaiting)
	case scanner.AgentStateAttention:
		return withBg(styleAgentBlocked, rowBg).Render(" " + iconAgentAttention)
	default:
		return ""
	}
}

// renderDeleteConfirm renders the confirmation prompt for m.deleteTargets: a
// single-line summary for one target, or a listed breakdown (flagging dirty
// or unpushed targets) when several are queued from a visual selection.
func (m Model) renderDeleteConfirm() string {
	innerWidth := m.inputWidth()
	if innerWidth < 12 {
		innerWidth = 12
	}
	contentWidth := innerWidth - 2

	var rows []string
	if len(m.deleteTargets) == 1 {
		t := m.deleteTargets[0]
		what := "worktree "
		if t.kind == deleteWorkspaceKind {
			what = "workspace "
		}
		rows = append(rows, "delete "+what+t.label+deleteTargetNote(t)+"?")
	} else {
		rows = append(rows, fmt.Sprintf("delete %d selected:", len(m.deleteTargets)))
		const maxShown = 6
		for i, t := range m.deleteTargets {
			if i >= maxShown {
				rows = append(rows, fmt.Sprintf("  … and %d more", len(m.deleteTargets)-maxShown))
				break
			}
			kind := "worktree"
			if t.kind == deleteWorkspaceKind {
				kind = "workspace"
			}
			rows = append(rows, "  • "+kind+" "+t.label+deleteTargetNote(t))
		}
	}

	const label = "confirm delete"
	title := styleErrorText.Bold(true).Render(label)
	fill := innerWidth - 3 - len(label)
	if fill < 0 {
		fill = 0
	}
	top := styleErrorBorder.Render("╭─ ") + title + styleErrorBorder.Render(" "+strings.Repeat("─", fill)+"╮")
	bottom := styleErrorBorder.Render("╰" + strings.Repeat("─", innerWidth) + "╯")
	leftEdge := styleErrorBorder.Render("│") + " "
	rightEdge := " " + styleErrorBorder.Render("│")

	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, top)
	for _, r := range rows {
		text := truncateString(r, contentWidth)
		lines = append(lines, leftEdge+styleErrorText.Render(padRight(text, contentWidth))+rightEdge)
	}
	lines = append(lines, bottom)
	return strings.Join(lines, "\n")
}

func hasDeletableBranch(targets []deleteTarget) bool {
	for _, t := range targets {
		if t.kind != deleteWorktreeKind {
			continue
		}
		switch t.label {
		case "", "main", "master", "HEAD (detached)":
			continue
		default:
			return true
		}
	}
	return false
}

// deleteTargetNote renders the inline warnings shown next to a queued
// delete target: dirty/unpushed state, and whether a tmux session will also
// be killed.
func deleteTargetNote(t deleteTarget) string {
	note := ""
	if t.dirty {
		note += " [dirty]"
	}
	if t.unpushed {
		note += " [unpushed]"
	}
	if t.hasSession {
		note += " +session"
	}
	return note
}

// renderPRList renders the Ctrl+R PR picker in place of the workspace list.
func (m Model) renderPRList() string {
	if m.prLoading && len(m.prAll) == 0 && len(m.prFiltered) == 0 {
		return ""
	}
	if len(m.prFiltered) == 0 {
		if m.prSearching {
			return ""
		}
		query := strings.TrimSpace(m.input.Value())
		if query != "" {
			if m.prLastSearched == query {
				return styleHints.Render(fmt.Sprintf(" no open PRs matching %q", query))
			}
			return styleHints.Render(fmt.Sprintf(" no local matches - enter or ^f to search GitHub for %q", query))
		}
		return styleHints.Render(" no open PRs")
	}

	height := m.listHeight()
	start, end := 0, len(m.prFiltered)
	if end > height {
		start = m.prCursor - height/2
		if start < 0 {
			start = 0
		}
		end = start + height
		if end > len(m.prFiltered) {
			end = len(m.prFiltered)
			start = end - height
			if start < 0 {
				start = 0
			}
		}
	}

	var b strings.Builder
	for i := start; i < end; i++ {
		row := m.prFiltered[i]
		var body, suffix string
		if row.direct {
			body = fmt.Sprintf(" #%-6d Checkout PR #%d directly", row.pr.Number, row.pr.Number)
		} else {
			body = fmt.Sprintf(" #%-6d %s", row.pr.Number, row.pr.Title)
			suffix = styleBranch.Render(" @" + row.pr.Author)
		}
		if i == m.prCursor {
			b.WriteString(styleSelected.Render(body) + suffix + "\n")
		} else {
			b.WriteString(styleNormal.Render(body) + suffix + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (m Model) renderBranchList() string {
	if m.branchLoading && len(m.branchAll) == 0 {
		return ""
	}
	if len(m.branchFiltered) == 0 {
		query := strings.TrimSpace(m.input.Value())
		if query != "" {
			return styleHints.Render(" no matching branch - enter creates " + query)
		}
		return styleHints.Render(" no branches found - type a new branch name")
	}

	height := m.listHeight() - 1
	if height < 1 {
		height = 1
	}
	start, end := 0, len(m.branchFiltered)
	if end > height {
		start = m.branchCursor - height/2
		if start < 0 {
			start = 0
		}
		end = start + height
		if end > len(m.branchFiltered) {
			end = len(m.branchFiltered)
			start = end - height
			if start < 0 {
				start = 0
			}
		}
	}

	var b strings.Builder
	header := styleHints.Render(" branches: " + m.branchSourceLabel())
	if m.sparseCheckout {
		header += " " + styleSessionActive.Render("[sparse]")
	}
	b.WriteString(header + "\n")
	for i := start; i < end; i++ {
		branch := m.branchFiltered[i]
		body := " " + branch.Name
		kind := styleBranch.Render(" local")
		if branch.Remote {
			kind = styleBranch.Render(" origin")
		} else if branch.CheckedOut {
			kind = styleBranch.Render(" checked out")
		}
		if i == m.branchCursor {
			b.WriteString(styleSelected.Render(body) + kind + "\n")
		} else {
			b.WriteString(styleNormal.Render(body) + kind + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (m Model) branchSourceLabel() string {
	switch m.branchSource {
	case branchSourceLocal:
		return "local"
	case branchSourceOrigin:
		return "origin"
	default:
		return "all"
	}
}

// humanizeSince renders t as a short relative age, e.g. "2h ago", "3d ago".
func humanizeSince(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/(24*30)))
	default:
		return fmt.Sprintf("%dy ago", int(d.Hours()/(24*365)))
	}
}

func (m Model) icon(ws scanner.Workspace) string {
	if ws.Type != scanner.TypeGitRepo {
		if !m.cfg.NerdFontIcons {
			return "dir "
		}
		return iconDir + "  "
	}
	if ws.IsMonorepo {
		return m.monorepoIcon()
	}
	if ws.IsBare {
		if !m.cfg.NerdFontIcons {
			return "bare "
		}
		return iconWorktree + "  "
	}
	if !m.cfg.NerdFontIcons {
		return "git "
	}
	return iconGit + "  "
}

func (m Model) iconStyle(ws scanner.Workspace) lipgloss.Style {
	if ws.Type != scanner.TypeGitRepo {
		return styleIconDir
	}
	if ws.IsMonorepo {
		return styleIconMonorepo
	}
	return styleIconGit
}

func (m Model) monorepoIcon() string {
	if !m.cfg.NerdFontIcons {
		return "mono "
	}
	return iconMonorepo + "  "
}

// worktreeIcon returns the icon prefix for a linked worktree row (a checked
// out branch nested under a repo), distinct from icon()'s top-level
// repo/dir/bare-container icon.
func (m Model) worktreeIcon() string {
	if !m.cfg.NerdFontIcons {
		return "wt "
	}
	return iconWorktree + "  "
}

// agentIcon returns the icon prefix for an agent window sub-row.
func (m Model) agentIcon() string {
	if !m.cfg.NerdFontIcons {
		return "* "
	}
	return iconAgent + " "
}

// toggleActiveView flips between the full workspace tree and the flattened
// list of workspaces/worktrees that currently have a live tmux session, so a
// second tab press always returns to the exact view just left.
func (m *Model) toggleActiveView() {
	m.activeView = !m.activeView
	if m.activeView {
		m.input.Placeholder = "search active worktrees..."
	} else {
		m.input.Placeholder = "search workspaces..."
	}
	m.cursor = 0
	m.refilter()
}

// expandSelected implements vim tree-navigation "l": if the selected row is a
// collapsed, expandable repo, reveal its worktrees instead of opening it.
// Returns true if it expanded, so the caller skips the open action. The
// active view is already flat, so it never expands — "l" just opens.
func (m *Model) expandSelected() bool {
	if m.activeView || m.cursor >= len(m.filtered) {
		return false
	}
	item := m.filtered[m.cursor]
	if item.wtIdx >= 0 || !canExpand(item.ws) || m.expanded[item.ws.Path] {
		return false
	}
	m.expanded[item.ws.Path] = true
	m.refilter()
	return true
}

// canExpand reports whether ws's top-level row has worktree children worth
// revealing. A bare-layout repo (ws.Path itself has no working tree) can
// expand with even a single worktree; a plain repo's Worktrees list already
// includes itself as the first entry, so it only expands past that.
func canExpand(ws scanner.Workspace) bool {
	if ws.Type != scanner.TypeGitRepo {
		return false
	}
	if ws.IsBare {
		return len(ws.Worktrees) >= 1
	}
	return len(ws.Worktrees) > 1
}

func (m *Model) startCreateWorktree() tea.Cmd {
	if m.cursor >= len(m.filtered) {
		return nil
	}
	item := m.filtered[m.cursor]
	if item.ws.Type != scanner.TypeGitRepo {
		return nil
	}
	m.beginWorktreePrompt(item.ws.Path, item.ws.Name, "")
	m.branchLoading = true
	m.spinnerFrame = 0
	return m.loadBranches(item.ws.Path)
}

// beginWorktreePrompt switches the search box into branch-entry mode for
// repoPath, optionally pre-filling a suggested branch (e.g. a remote's
// default branch right after cloning).
func (m *Model) beginWorktreePrompt(repoPath, repoName, prefill string) {
	m.creatingWorktree = true
	m.forkingWorktree = false
	m.pickingSparseDirs = false
	m.sparseCheckout = false
	m.sparseKind = sparseTargetBranch
	m.sparseBranch = ""
	m.sparsePRNum = 0
	m.sparseEditPath = ""
	m.sparseDirsAll = nil
	m.sparseDirsFiltered = nil
	m.sparseDirsSelected = nil
	m.sparseDirsCursor = 0
	m.sparseDirsLoading = false
	m.createRepoPath = repoPath
	m.forkBase = scanner.BranchInfo{}
	m.err = nil
	m.branchAll = nil
	m.branchFiltered = nil
	m.branchCursor = 0
	m.branchLoading = false
	m.branchSource = branchSourceAll
	m.input.SetValue(prefill)
	m.input.CursorEnd()
	m.input.Placeholder = "filter branches for " + repoName + "..."
	m.restoreFocusForMode()
}

func (m *Model) cancelCreateWorktree() {
	m.creatingWorktree = false
	m.forkingWorktree = false
	m.pickingSparseDirs = false
	m.sparseCheckout = false
	m.sparseKind = sparseTargetBranch
	m.sparseBranch = ""
	m.sparsePRNum = 0
	m.sparseEditPath = ""
	m.sparseDirsAll = nil
	m.sparseDirsFiltered = nil
	m.sparseDirsSelected = nil
	m.sparseDirsCursor = 0
	m.sparseDirsLoading = false
	m.createRepoPath = ""
	m.forkBase = scanner.BranchInfo{}
	m.branchAll = nil
	m.branchFiltered = nil
	m.branchCursor = 0
	m.branchLoading = false
	m.branchSource = branchSourceAll
	m.input.SetValue("")
	m.input.Placeholder = m.searchPlaceholder()
	m.restoreFocusForMode()
}

func (m Model) searchPlaceholder() string {
	if m.activeView {
		return "search active worktrees..."
	}
	return "search workspaces..."
}

// restoreFocusForMode re-applies vim mode's focus invariant (input focused
// only in insert mode) after leaving a modal prompt like worktree creation.
func (m *Model) restoreFocusForMode() {
	if m.cfg.VimMode && m.mode == modeNormal {
		m.input.Blur()
	} else {
		m.input.Focus()
	}
}

func (m Model) createWorktree(repoPath, branch string, sparsePaths []string) tea.Cmd {
	return func() tea.Msg {
		wtPath, err := scanner.AddWorktree(repoPath, branch, scanner.WorktreeOptions{SparsePaths: sparsePaths})
		return worktreeCreatedMsg{repoPath: repoPath, worktreePath: wtPath, branch: branch, err: err}
	}
}

func (m Model) createWorktreeFrom(repoPath, branch string, base scanner.BranchInfo, sparsePaths []string) tea.Cmd {
	return func() tea.Msg {
		wtPath, err := scanner.AddWorktreeFrom(repoPath, branch, base.Name, base.Remote, scanner.WorktreeOptions{SparsePaths: sparsePaths})
		return worktreeCreatedMsg{repoPath: repoPath, worktreePath: wtPath, branch: branch, err: err}
	}
}

func (m Model) loadBranches(repoPath string) tea.Cmd {
	load := func() tea.Msg {
		branches, err := scanner.ListBranches(repoPath)
		return branchListMsg{repoPath: repoPath, branches: branches, err: err}
	}
	return tea.Batch(load, spinnerTick())
}

func (m Model) loadSparseDirs(repoPath, ref, worktreePath string) tea.Cmd {
	load := func() tea.Msg {
		dirs, err := scanner.ListDirs(repoPath, ref)
		var selected []string
		if err == nil && worktreePath != "" {
			selected = scanner.SparseDirs(worktreePath)
		}
		return sparseDirsMsg{repoPath: repoPath, dirs: dirs, selected: selected, err: err}
	}
	return tea.Batch(load, spinnerTick())
}

func (m Model) applySparseDirs(repoPath, worktreePath string, paths []string) tea.Cmd {
	return func() tea.Msg {
		if err := scanner.SetSparseDirs(repoPath, worktreePath, paths); err != nil {
			return sparseUpdatedMsg{repoPath: repoPath, worktreePath: worktreePath, err: err}
		}
		return sparseUpdatedMsg{
			repoPath:     repoPath,
			worktreePath: worktreePath,
			dirs:         scanner.SparseDirs(worktreePath),
		}
	}
}

func (m *Model) beginSparseDirPicker(repoPath, branch string, isFork bool, forkBase scanner.BranchInfo) tea.Cmd {
	m.creatingWorktree = false
	m.forkingWorktree = false
	m.pickingPR = false
	m.pickingSparseDirs = true
	m.createRepoPath = repoPath
	m.sparseBranch = branch
	m.sparseKind = sparseTargetBranch
	if isFork {
		m.sparseKind = sparseTargetFork
	}
	m.sparsePRNum = 0
	m.sparseEditPath = ""
	m.forkBase = forkBase
	m.sparseDirsAll = nil
	m.sparseDirsFiltered = nil
	m.sparseDirsSelected = make(map[string]bool)
	m.sparseDirsCursor = 0
	m.sparseDirsLoading = true
	m.spinnerFrame = 0
	m.err = nil
	m.input.SetValue("")
	m.input.Placeholder = "filter directories for sparse checkout..."
	m.restoreFocusForMode()

	ref := branch
	if isFork {
		ref = forkBase.Name
		if forkBase.Remote {
			ref = "origin/" + forkBase.Name
		}
	}
	return m.loadSparseDirs(repoPath, ref, "")
}

func (m *Model) beginSparseDirPickerPR(repoPath string, prNum int) tea.Cmd {
	m.pickingPR = false
	m.pickingSparseDirs = true
	m.createRepoPath = repoPath
	m.sparseKind = sparseTargetPR
	m.sparsePRNum = prNum
	m.sparseBranch = fmt.Sprintf("PR #%d", prNum)
	m.sparseEditPath = ""
	m.sparseDirsAll = nil
	m.sparseDirsFiltered = nil
	m.sparseDirsSelected = make(map[string]bool)
	m.sparseDirsCursor = 0
	m.sparseDirsLoading = true
	m.spinnerFrame = 0
	m.err = nil
	m.input.SetValue("")
	m.input.Placeholder = "filter directories for sparse checkout..."
	m.restoreFocusForMode()

	return m.loadSparseDirs(repoPath, "", "")
}

func (m *Model) startEditSparseDirs() tea.Cmd {
	if m.cursor >= len(m.filtered) {
		return nil
	}
	item := m.filtered[m.cursor]
	if item.wtIdx < 0 || item.agentIdx >= 0 {
		return nil
	}
	wt := item.ws.Worktrees[item.wtIdx]
	m.pickingSparseDirs = true
	m.createRepoPath = item.ws.Path
	m.sparseKind = sparseTargetEdit
	m.sparseBranch = wt.Branch
	m.sparseEditPath = wt.Path
	m.sparsePRNum = 0
	m.sparseDirsAll = nil
	m.sparseDirsFiltered = nil
	m.sparseDirsSelected = make(map[string]bool, len(wt.SparseDirs))
	for _, d := range wt.SparseDirs {
		m.sparseDirsSelected[d] = true
	}
	m.sparseDirsCursor = 0
	m.sparseDirsLoading = true
	m.spinnerFrame = 0
	m.err = nil
	m.input.SetValue("")
	m.input.Placeholder = "filter directories for " + wt.Branch + "..."
	m.restoreFocusForMode()

	return m.loadSparseDirs(item.ws.Path, wt.Branch, wt.Path)
}

func (m *Model) backFromSparseDirPicker() tea.Cmd {
	kind := m.sparseKind
	m.pickingSparseDirs = false
	m.sparseDirsAll = nil
	m.sparseDirsFiltered = nil
	m.sparseDirsSelected = nil
	m.sparseDirsCursor = 0
	m.sparseDirsLoading = false
	m.err = nil

	switch kind {
	case sparseTargetBranch:
		m.creatingWorktree = true
		m.input.SetValue("")
		m.input.Placeholder = "filter branches for " + filepath.Base(m.createRepoPath) + "..."
		m.refilterBranches()
		m.restoreFocusForMode()
		return nil
	case sparseTargetFork:
		m.forkingWorktree = true
		m.mode = modeInsert
		m.input.SetValue(m.sparseBranch)
		m.input.CursorEnd()
		m.input.Placeholder = "new branch from " + m.forkBaseLabel() + "..."
		return m.input.Focus()
	case sparseTargetPR:
		m.pickingPR = true
		m.input.SetValue("")
		m.input.Placeholder = "filter PRs for " + filepath.Base(m.prRepoPath) + "..."
		m.refilterPR()
		m.restoreFocusForMode()
		return nil
	default:
		m.cancelCreateWorktree()
		return nil
	}
}

func sparseBadgeText(dirs []string) string {
	if len(dirs) == 1 {
		d := dirs[0]
		if len(d) > 24 {
			d = "…" + d[len(d)-23:]
		}
		return "[" + d + "]"
	}
	return fmt.Sprintf("[%d dirs]", len(dirs))
}

func (m Model) sparseToggleLabel() string {
	if m.sparseCheckout {
		return "on"
	}
	return "off"
}

func (m Model) updatePickSparseDirsNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		m.cancelCreateWorktree()
		m.cancelPickPR()
		return m, nil
	case "esc", "q":
		return m, m.backFromSparseDirPicker()
	case "i", "a":
		m.mode = modeInsert
		m.input.CursorEnd()
		return m, m.input.Focus()
	case "/":
		m.input.SetValue("")
		m.refilterSparseDirs()
		m.mode = modeInsert
		return m, m.input.Focus()
	case " ", "tab":
		m.toggleSparseDirSelection()
		return m, nil
	case "enter":
		return m.confirmPickSparseDirs()
	case "j", "down", "ctrl+j":
		m.moveSparseDirCursor(1)
		return m, nil
	case "k", "up", "ctrl+p", "ctrl+k":
		m.moveSparseDirCursor(-1)
		return m, nil
	}
	return m, nil
}

func (m Model) updatePickSparseDirsInsert(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.cfg.VimMode {
			m.mode = modeNormal
			m.input.Blur()
			return m, nil
		}
		return m, m.backFromSparseDirPicker()
	case "ctrl+c":
		m.cancelCreateWorktree()
		m.cancelPickPR()
		return m, nil
	case " ", "tab":
		m.toggleSparseDirSelection()
		return m, nil
	case "enter":
		return m.confirmPickSparseDirs()
	case "up", "ctrl+p":
		m.moveSparseDirCursor(-1)
		return m, nil
	case "down", "ctrl+n", "ctrl+j":
		m.moveSparseDirCursor(1)
		return m, nil
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.refilterSparseDirs()
		return m, cmd
	}
}

func (m *Model) toggleSparseDirSelection() {
	if len(m.sparseDirsFiltered) == 0 || m.sparseDirsCursor >= len(m.sparseDirsFiltered) {
		return
	}
	dir := m.sparseDirsFiltered[m.sparseDirsCursor]
	if m.sparseDirsSelected[dir] {
		delete(m.sparseDirsSelected, dir)
	} else {
		m.sparseDirsSelected[dir] = true
	}
}

func (m *Model) moveSparseDirCursor(delta int) {
	if len(m.sparseDirsFiltered) == 0 {
		return
	}
	m.sparseDirsCursor += delta
	if m.sparseDirsCursor < 0 {
		m.sparseDirsCursor = 0
	}
	if m.sparseDirsCursor > len(m.sparseDirsFiltered)-1 {
		m.sparseDirsCursor = len(m.sparseDirsFiltered) - 1
	}
}

func (m *Model) refilterSparseDirs() {
	query := strings.TrimSpace(m.input.Value())
	if query == "" {
		m.sparseDirsFiltered = m.sparseDirsAll
		if m.sparseDirsCursor >= len(m.sparseDirsFiltered) {
			m.sparseDirsCursor = 0
		}
		return
	}
	matches := fuzzy.Find(query, m.sparseDirsAll)
	filtered := make([]string, 0, len(matches))
	for _, match := range matches {
		filtered = append(filtered, m.sparseDirsAll[match.Index])
	}
	m.sparseDirsFiltered = filtered
	if m.sparseDirsCursor >= len(m.sparseDirsFiltered) {
		m.sparseDirsCursor = 0
	}
}

func (m Model) selectedSparseDirs() []string {
	dirs := make([]string, 0, len(m.sparseDirsSelected))
	for dir := range m.sparseDirsSelected {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs
}

func (m Model) confirmPickSparseDirs() (tea.Model, tea.Cmd) {
	repoPath := m.createRepoPath
	branch := m.sparseBranch
	kind := m.sparseKind
	prNum := m.sparsePRNum
	editPath := m.sparseEditPath
	base := m.forkBase
	baseLabel := m.forkBaseLabel()
	paths := m.selectedSparseDirs()
	m.cancelCreateWorktree()
	m.cancelPickPR()

	switch kind {
	case sparseTargetFork:
		return m, m.startBusy(fmt.Sprintf("creating %s from %s...", branch, baseLabel), m.createWorktreeFrom(repoPath, branch, base, paths))
	case sparseTargetPR:
		return m, m.startBusy(fmt.Sprintf("checking out PR #%d...", prNum), m.checkoutPR(repoPath, prNum, paths))
	case sparseTargetEdit:
		return m, m.startBusy(fmt.Sprintf("updating sparse dirs for %s...", branch), m.applySparseDirs(repoPath, editPath, paths))
	default:
		return m, m.startBusy(fmt.Sprintf("creating worktree %s...", branch), m.createWorktree(repoPath, branch, paths))
	}
}

func (m Model) renderSparseDirList() string {
	if m.sparseDirsLoading && len(m.sparseDirsAll) == 0 {
		return ""
	}
	if len(m.sparseDirsFiltered) == 0 {
		if len(m.sparseDirsAll) == 0 {
			return styleHints.Render(" no directories found — enter for full checkout")
		}
		return styleHints.Render(" no matching directories")
	}

	height := m.listHeight() - 1
	if height < 1 {
		height = 1
	}
	start, end := 0, len(m.sparseDirsFiltered)
	if end > height {
		start = m.sparseDirsCursor - height/2
		if start < 0 {
			start = 0
		}
		end = start + height
		if end > len(m.sparseDirsFiltered) {
			end = len(m.sparseDirsFiltered)
			start = end - height
			if start < 0 {
				start = 0
			}
		}
	}

	var b strings.Builder
	selected := m.selectedSparseDirs()
	header := fmt.Sprintf(" sparse dirs for %s: ", m.sparseBranch)
	if len(selected) == 0 {
		if m.sparseKind == sparseTargetEdit {
			header += "none (enter = disable sparse)"
		} else {
			header += "none (enter = full checkout)"
		}
	} else {
		summary := strings.Join(selected, ", ")
		if len(summary) > 60 {
			summary = summary[:57] + "..."
		}
		header += fmt.Sprintf("%d selected (%s)", len(selected), summary)
	}
	b.WriteString(styleHints.Render(header) + "\n")

	for i := start; i < end; i++ {
		dir := m.sparseDirsFiltered[i]
		box := styleDim.Render("[ ]")
		if m.sparseDirsSelected[dir] {
			box = styleSessionActive.Render("[x]")
		}
		if i == m.sparseDirsCursor {
			b.WriteString(" " + box + styleSelected.Render(" "+dir) + "\n")
		} else {
			b.WriteString(" " + box + styleNormal.Render(" "+dir) + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (m Model) updatePickBranchNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c", "q":
		m.cancelCreateWorktree()
		return m, nil
	case "i", "a":
		m.mode = modeInsert
		m.input.CursorEnd()
		return m, m.input.Focus()
	case "/":
		m.input.SetValue("")
		m.refilterBranches()
		m.mode = modeInsert
		return m, m.input.Focus()
	case "enter":
		return m.confirmPickBranch()
	case "ctrl+f":
		return m, m.startForkSelectedBranch()
	case "ctrl+s":
		m.sparseCheckout = !m.sparseCheckout
		return m, nil
	case "tab":
		m.toggleBranchSource()
		return m, nil
	case "j", "down", "ctrl+j":
		m.moveBranchCursor(1)
		return m, nil
	case "k", "up", "ctrl+p", "ctrl+k":
		m.moveBranchCursor(-1)
		return m, nil
	}
	return m, nil
}

func (m Model) updatePickBranchInsert(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.cfg.VimMode {
			m.mode = modeNormal
			m.input.Blur()
			return m, nil
		}
		m.cancelCreateWorktree()
		return m, nil
	case "ctrl+c":
		m.cancelCreateWorktree()
		return m, nil
	case "enter":
		return m.confirmPickBranch()
	case "ctrl+f":
		return m, m.startForkSelectedBranch()
	case "ctrl+s":
		m.sparseCheckout = !m.sparseCheckout
		return m, nil
	case "tab":
		m.toggleBranchSource()
		return m, nil
	case "up", "ctrl+p":
		m.moveBranchCursor(-1)
		return m, nil
	case "down", "ctrl+n", "ctrl+j":
		m.moveBranchCursor(1)
		return m, nil
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.refilterBranches()
		return m, cmd
	}
}

func (m Model) confirmPickBranch() (tea.Model, tea.Cmd) {
	branch := strings.TrimSpace(m.input.Value())
	if len(m.branchFiltered) > 0 {
		selected := m.branchFiltered[m.branchCursor]
		if selected.CheckedOut {
			m.err = fmt.Errorf("%s is already checked out; use ctrl+f to fork from it", selected.Name)
			return m, nil
		}
		branch = selected.Name
	}
	if branch == "" {
		return m, nil
	}
	repoPath := m.createRepoPath
	if m.sparseCheckout {
		return m, m.beginSparseDirPicker(repoPath, branch, false, scanner.BranchInfo{})
	}
	m.cancelCreateWorktree()
	return m, m.startBusy(fmt.Sprintf("creating worktree %s...", branch), m.createWorktree(repoPath, branch, nil))
}

func (m *Model) startBusy(label string, cmd tea.Cmd) tea.Cmd {
	m.busyStatus = label
	m.spinnerFrame = 0
	return tea.Batch(cmd, spinnerTick())
}

func (m Model) anyLoaderActive() bool {
	return len(m.fetchingPaths) > 0 || m.prLoading || m.prSearching || m.branchLoading ||
		m.sparseDirsLoading || m.importingReview || m.busyStatus != ""
}

func deleteBusyLabel(targets []deleteTarget) string {
	if len(targets) == 1 {
		return "deleting " + targets[0].label + "..."
	}
	return fmt.Sprintf("deleting %d items...", len(targets))
}

func (m *Model) startForkSelectedBranch() tea.Cmd {
	if len(m.branchFiltered) == 0 {
		return nil
	}
	base := m.branchFiltered[m.branchCursor]
	prefill := m.cfg.BranchPrefixFor(m.createRepoPath)
	if prefill != "" {
		prefill += "/"
	}
	m.forkBase = base
	m.forkingWorktree = true
	m.creatingWorktree = false
	m.mode = modeInsert
	m.err = nil
	m.input.SetValue(prefill)
	m.input.CursorEnd()
	m.input.Placeholder = "new branch from " + m.forkBaseLabel() + "..."
	return m.input.Focus()
}

func (m Model) forkBaseLabel() string {
	if m.forkBase.Remote {
		return "origin/" + m.forkBase.Name
	}
	return m.forkBase.Name
}

func (m *Model) moveBranchCursor(delta int) {
	if len(m.branchFiltered) == 0 {
		return
	}
	m.branchCursor += delta
	if m.branchCursor < 0 {
		m.branchCursor = 0
	}
	if m.branchCursor > len(m.branchFiltered)-1 {
		m.branchCursor = len(m.branchFiltered) - 1
	}
}

func (m *Model) toggleBranchSource() {
	m.branchSource = (m.branchSource + 1) % 3
	m.branchCursor = 0
	m.refilterBranches()
}

func (m *Model) refilterBranches() {
	query := m.input.Value()
	candidates := m.branchSourceFiltered()
	if query == "" {
		m.branchFiltered = candidates
		if m.branchCursor >= len(m.branchFiltered) {
			m.branchCursor = 0
		}
		return
	}

	labels := make([]string, len(candidates))
	for i, branch := range candidates {
		prefix := "local"
		if branch.Remote {
			prefix = "origin"
		}
		labels[i] = prefix + " " + branch.Name
	}
	matches := fuzzy.Find(query, labels)
	filtered := make([]scanner.BranchInfo, 0, len(matches))
	for _, match := range matches {
		filtered = append(filtered, candidates[match.Index])
	}
	m.branchFiltered = filtered
	if m.branchCursor >= len(m.branchFiltered) {
		m.branchCursor = 0
	}
}

func (m Model) branchSourceFiltered() []scanner.BranchInfo {
	if m.branchSource == branchSourceAll {
		return m.branchAll
	}
	filtered := make([]scanner.BranchInfo, 0, len(m.branchAll))
	for _, branch := range m.branchAll {
		if m.branchSource == branchSourceLocal && !branch.Remote {
			filtered = append(filtered, branch)
		}
		if m.branchSource == branchSourceOrigin && branch.Remote {
			filtered = append(filtered, branch)
		}
	}
	return filtered
}

// startDeleteWorktree arms the delete confirmation for the selected worktree
// (Ctrl+X). Only linked worktrees (wtIdx >= 0) qualify — the main
// worktree/bare container row is never deletable this way; use "dd" (via
// startDeleteWorkspace) to delete a whole workspace.
func (m *Model) startDeleteWorktree() {
	if m.cursor >= len(m.filtered) {
		return
	}
	item := m.filtered[m.cursor]
	if item.wtIdx < 0 {
		return
	}
	m.confirmingDelete = true
	m.deleteTargets = []deleteTarget{worktreeDeleteTarget(item.ws, item.wtIdx)}
}

// startDeleteWorkspace arms the delete confirmation for the selected row's
// entire workspace directory (all worktrees + git history, or a plain
// directory). Repo rows only (wtIdx == -1).
func (m *Model) startDeleteWorkspace() {
	if m.cursor >= len(m.filtered) {
		return
	}
	item := m.filtered[m.cursor]
	if item.wtIdx >= 0 {
		return
	}
	m.confirmingDelete = true
	m.deleteTargets = []deleteTarget{workspaceDeleteTarget(item.ws)}
}

// startDeleteSelected implements vim "dd": delete whatever's on the current
// row — a linked worktree, or the whole workspace if the row is a repo.
func (m *Model) startDeleteSelected() {
	if m.cursor >= len(m.filtered) {
		return
	}
	if m.filtered[m.cursor].wtIdx >= 0 {
		m.startDeleteWorktree()
		return
	}
	m.startDeleteWorkspace()
}

// startDeleteVisualSelection arms the delete confirmation for every row
// spanned by visual mode, then returns to normal mode.
func (m *Model) startDeleteVisualSelection() {
	targets := m.deleteTargetsForVisualSelection()
	m.mode = modeNormal
	if len(targets) == 0 {
		return
	}
	m.confirmingDelete = true
	m.deleteTargets = targets
}

// deleteTargetsForVisualSelection builds one deleteTarget per row in the
// visual selection, deduplicated so that a repo row selected alongside its
// own worktree rows only produces a single whole-workspace target (deleting
// the workspace already removes its worktrees).
func (m Model) deleteTargetsForVisualSelection() []deleteTarget {
	lo, hi := m.visualSelectionRange()

	workspaceSelected := make(map[string]bool)
	for i := lo; i <= hi && i < len(m.filtered); i++ {
		item := m.filtered[i]
		if item.wtIdx < 0 {
			workspaceSelected[item.ws.Path] = true
		}
	}

	var targets []deleteTarget
	seenWorkspace := make(map[string]bool)
	for i := lo; i <= hi && i < len(m.filtered); i++ {
		item := m.filtered[i]
		if item.wtIdx < 0 {
			if seenWorkspace[item.ws.Path] {
				continue
			}
			seenWorkspace[item.ws.Path] = true
			targets = append(targets, workspaceDeleteTarget(item.ws))
			continue
		}
		if workspaceSelected[item.ws.Path] {
			continue // parent workspace target already covers this worktree
		}
		targets = append(targets, worktreeDeleteTarget(item.ws, item.wtIdx))
	}
	return targets
}

func worktreeDeleteTarget(ws scanner.Workspace, wtIdx int) deleteTarget {
	wt := ws.Worktrees[wtIdx]
	return deleteTarget{
		kind:        deleteWorktreeKind,
		repoPath:    ws.Path,
		path:        wt.Path,
		label:       wt.Branch,
		sessionName: wt.TmuxSession,
		hasSession:  wt.HasSession,
		dirty:       wt.Dirty,
		unpushed:    !wt.PushedRemote,
	}
}

func workspaceDeleteTarget(ws scanner.Workspace) deleteTarget {
	t := deleteTarget{
		kind:        deleteWorkspaceKind,
		repoPath:    ws.Path,
		path:        ws.Path,
		label:       ws.Name,
		sessionName: ws.TmuxSession,
		hasSession:  ws.HasSession,
		ws:          ws,
	}
	for _, wt := range ws.Worktrees {
		if wt.Dirty {
			t.dirty = true
		}
		if !wt.PushedRemote {
			t.unpushed = true
		}
	}
	return t
}

func (m *Model) cancelDelete() {
	m.confirmingDelete = false
	m.deleteTargets = nil
}

// executeDelete carries out every target, killing tmux sessions and pruning
// state as it goes, then reports which repos need their worktree list
// refreshed (worktree-kind targets) and which workspace paths no longer
// exist on disk at all (workspace-kind targets).
func (m Model) executeDelete(targets []deleteTarget, deleteBranches bool) tea.Cmd {
	st := m.st
	return func() tea.Msg {
		var msg bulkDeletedMsg
		for _, t := range targets {
			switch t.kind {
			case deleteWorktreeKind:
				if err := scanner.RemoveWorktree(t.repoPath, t.path); err != nil {
					msg.errs = append(msg.errs, err)
					continue
				}
				if deleteBranches {
					if err := scanner.DeleteBranch(t.repoPath, t.label); err != nil {
						msg.errs = append(msg.errs, err)
					}
				}
				if t.hasSession {
					_ = tmux.KillSession(t.sessionName)
				}
				st.Remove(t.path)
				msg.refreshRepoPaths = append(msg.refreshRepoPaths, t.repoPath)

			case deleteWorkspaceKind:
				if err := scanner.RemoveWorkspace(t.ws); err != nil {
					msg.errs = append(msg.errs, err)
					continue
				}
				for _, wt := range t.ws.Worktrees {
					if wt.HasSession {
						_ = tmux.KillSession(wt.TmuxSession)
					}
					st.Remove(wt.Path)
				}
				if t.hasSession {
					_ = tmux.KillSession(t.sessionName)
				}
				st.Remove(t.path)
				msg.removedPaths = append(msg.removedPaths, t.path)
			}
		}
		_ = st.Save()
		return msg
	}
}

func joinErrs(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Error()
	}
	return fmt.Errorf("%s", strings.Join(msgs, "; "))
}

// removeWorkspace drops path from the workspace list entirely, for use after
// its whole directory has been deleted from disk (as opposed to
// refreshWorkspace, which rescans a workspace that still exists).
func (m *Model) removeWorkspace(path string) {
	for i := range m.all {
		if m.all[i].Path == path {
			m.all = append(m.all[:i], m.all[i+1:]...)
			break
		}
	}
	delete(m.expanded, path)
	m.refilter()
}

func (m *Model) startCloneRepo() {
	m.cloningRepo = true
	m.cloneMonorepo = false
	m.input.SetValue("")
	m.input.Placeholder = "clone repo (owner/repo or git URL)..."
	m.input.Focus()
}

func (m *Model) cancelCloneRepo() {
	m.cloningRepo = false
	m.cloneMonorepo = false
	m.input.SetValue("")
	m.input.Placeholder = "search workspaces..."
	m.restoreFocusForMode()
}

func (m Model) renderCloneForm() string {
	box := styleDim.Render("[ ]")
	label := styleDim.Render("Monorepo optimizations")
	if m.cloneMonorepo {
		box = styleSessionActive.Render("[x]")
		label = styleNormal.PaddingLeft(0).Render("Monorepo optimizations")
	}
	return " " + box + " " + label + styleDim.Render("  (blobless, fsmonitor, manyFiles, commitGraph, parallel checkout, maintenance)")
}

func (m Model) cloneRepo(src string, opts scanner.CloneOptions) tea.Cmd {
	scanPaths := m.cfg.ScanPaths
	defaultHost := m.cfg.DefaultGitHost
	protocol := m.cfg.CloneProtocol

	return func() tea.Msg {
		if len(scanPaths) == 0 {
			return repoClonedMsg{err: fmt.Errorf("no scan_paths configured")}
		}
		url, name, owner, err := scanner.ResolveCloneSource(src, defaultHost, protocol)
		if err != nil {
			return repoClonedMsg{err: err}
		}
		scanRoot := scanPaths[0]
		for _, p := range scanPaths {
			if strings.EqualFold(filepath.Base(p), owner) {
				scanRoot = p
				break
			}
		}
		repoPath, branch, err := scanner.CloneBare(scanRoot, name, url, opts)
		if err != nil {
			return repoClonedMsg{err: err}
		}
		return repoClonedMsg{repoPath: repoPath, repoName: name, defaultBranch: branch}
	}
}

// startFetch runs `git fetch origin` for the selected repo in the background,
// so new remote branches (bots, teammates, CI) become available to Ctrl+T.
func (m *Model) startFetch() tea.Cmd {
	if m.cursor >= len(m.filtered) {
		return nil
	}
	item := m.filtered[m.cursor]
	if item.ws.Type != scanner.TypeGitRepo {
		return nil
	}
	return m.startFetchMany([]string{item.ws.Path})
}

// startFetchVisualSelection fetches every repo spanned by visual mode, then
// returns to normal mode.
func (m *Model) startFetchVisualSelection() tea.Cmd {
	paths := m.fetchPathsForVisualSelection()
	m.mode = modeNormal
	return m.startFetchMany(paths)
}

// fetchPathsForVisualSelection returns the deduplicated repo paths among the
// rows spanned by visual mode (worktree rows resolve to their parent repo).
func (m Model) fetchPathsForVisualSelection() []string {
	lo, hi := m.visualSelectionRange()
	seen := make(map[string]bool)
	var paths []string
	for i := lo; i <= hi && i < len(m.filtered); i++ {
		item := m.filtered[i]
		if item.ws.Type != scanner.TypeGitRepo || seen[item.ws.Path] {
			continue
		}
		seen[item.ws.Path] = true
		paths = append(paths, item.ws.Path)
	}
	return paths
}

// startFetchMany runs `git fetch origin` for each of paths concurrently in
// the background, skipping any already in flight.
func (m *Model) startFetchMany(paths []string) tea.Cmd {
	var cmds []tea.Cmd
	for _, p := range paths {
		if m.fetchingPaths[p] {
			continue
		}
		m.fetchingPaths[p] = true
		repoPath := p
		cmds = append(cmds, func() tea.Msg {
			return repoFetchedMsg{repoPath: repoPath, err: scanner.Fetch(repoPath)}
		})
	}
	if len(cmds) == 0 {
		return nil
	}
	m.spinnerFrame = 0
	cmds = append(cmds, spinnerTick())
	return tea.Batch(cmds...)
}

func (m *Model) startImportReview() tea.Cmd {
	if m.cursor >= len(m.filtered) || m.importingReview {
		return nil
	}
	item := m.filtered[m.cursor]
	if item.wtIdx < 0 {
		m.err = fmt.Errorf("select a PR worktree to import review comments")
		return nil
	}
	wt := item.ws.Worktrees[item.wtIdx]
	cmdline := scanner.ReviewWindow(wt.Branch, m.cfg.ReviewImportCommand)
	if cmdline == "" {
		m.err = fmt.Errorf("%s is not a PR worktree", wt.Branch)
		return nil
	}
	m.err = nil
	m.importingReview = true
	m.spinnerFrame = 0
	dir := wt.Path
	return tea.Batch(func() tea.Msg {
		cmd := exec.Command("sh", "-c", cmdline)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return reviewImportedMsg{dir: dir, err: fmt.Errorf("import review comments: %s", msg)}
		}
		return reviewImportedMsg{dir: dir}
	}, spinnerTick())
}

func spinnerTick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func resourceUsageTick(withUsage bool) tea.Cmd {
	return tea.Tick(5*time.Second, func(time.Time) tea.Msg {
		return resourceUsageCmd(withUsage)()
	})
}

// resourceUsageCmd refreshes agent windows, plus per-session memory/CPU
// (a `ps` walk) only when withUsage is set, i.e. the column is shown.
func resourceUsageCmd(withUsage bool) tea.Cmd {
	return func() tea.Msg {
		msg := resourceUsageMsg{agents: ScanAgents()}
		if withUsage {
			msg.usage, msg.err = tmux.SessionResourceUsage()
		}
		return msg
	}
}

// toggleResources implements Ctrl+O: show/hide the memory/CPU column. When
// turned on, fetch usage immediately rather than waiting for the next tick.
func (m *Model) toggleResources() tea.Cmd {
	m.showResources = !m.showResources
	if !m.showResources {
		return nil
	}
	return func() tea.Msg {
		usage, err := tmux.SessionResourceUsage()
		return resourceOnlyMsg{usage: usage, err: err}
	}
}

// ScanAgents lists the agent windows (with current status) of every live
// tmux session, keyed by session name. Called on the resource tick so the
// active view's agent rows appear/disappear and update their idle/working/
// blocked state while gwn is open, and by cmd/root.go at startup. Every
// window other than the fixed diff/shell windows is an agent.
//
// Every live session has a key (nil value if it has no agents), so callers
// can also use the result as the set of live sessions.
func ScanAgents() map[string][]scanner.AgentWindow {
	all, err := tmux.ListAllWindows()
	if err != nil {
		return nil
	}
	out := make(map[string][]scanner.AgentWindow, len(all))
	for session, windows := range all {
		var agents []scanner.AgentWindow
		for _, w := range windows {
			if w.Name == "diff" || w.Name == "shell" {
				continue
			}
			st := scanner.ReadAgentStatus(tmux.AgentKey(session, w.Name))
			agents = append(agents, scanner.AgentWindow{
				Session:  session,
				Index:    w.Index,
				Name:     w.Name,
				Title:    w.Title,
				State:    st.State,
				Socket:   st.Socket,
				Sessions: st.Sessions,
			})
		}
		out[session] = agents
	}
	return out
}

// startPruneMerged implements Ctrl+P: it collects every worktree that can
// be safely cleaned up — those whose HEAD is merged to local main/master
// (MergedLocal), those whose remote-tracking ref has disappeared after a
// prune (RemoteMissing), and PR-created worktrees (pr-<n>) whose GitHub
// PR is in "MERGED" state (checked via gh pr view). The combined list is
// shown in the existing delete confirmation dialog, reusing all of its
// infrastructure (dirty/unpushed warnings, tmux session kill, state removal).
func (m *Model) startPruneMerged() tea.Cmd {
	type prTarget struct {
		ws  scanner.Workspace
		idx int
		prN int
	}

	var immediate []deleteTarget
	var prs []prTarget

	for _, ws := range m.all {
		for j, wt := range ws.Worktrees {
			if wt.MergedLocal || wt.RemoteMissing {
				immediate = append(immediate, worktreeDeleteTarget(ws, j))
			}
			if m := scanner.PRBranchPattern.FindStringSubmatch(wt.Branch); m != nil && !wt.MergedLocal && !wt.RemoteMissing {
				n, err := strconv.Atoi(m[1])
				if err != nil {
					continue
				}
				prs = append(prs, prTarget{ws: ws, idx: j, prN: n})
			}
		}
	}

	if len(prs) == 0 {
		if len(immediate) == 0 {
			return nil
		}
		m.confirmingDelete = true
		m.deleteTargets = immediate
		return nil
	}

	m.pruningPRs++
	token := m.pruningPRs

	return m.startBusy("checking merged PRs...", func() tea.Msg {
		var all []deleteTarget
		all = append(all, immediate...)
		for _, pr := range prs {
			if scanner.PRMerged(pr.ws.Path, pr.prN) {
				all = append(all, worktreeDeleteTarget(pr.ws, pr.idx))
			}
		}
		return pruneReadyMsg{token: token, targets: all}
	})
}

// refreshWorkspace re-detects the workspace at path (branch + worktree list)
// after an external change, preserving known tmux session state, then
// expands it so the change is immediately visible. If path isn't already
// known (e.g. a freshly cloned repo), it's appended. The returned tea.Cmd
// re-fetches status (dirty/merged/pushed/last-commit) for the rescanned
// worktrees, since Rescan itself only returns the cheap structural info.
func (m *Model) refreshWorkspace(path string) tea.Cmd {
	for i := range m.all {
		if m.all[i].Path != path {
			continue
		}
		old := m.all[i]
		fresh := scanner.Rescan(path)
		fresh.HasSession = old.HasSession
		fresh.TmuxSession = old.TmuxSession
		fresh.MemoryBytes = old.MemoryBytes
		fresh.CPUPercent = old.CPUPercent
		for j := range fresh.Worktrees {
			for _, ow := range old.Worktrees {
				if ow.Path == fresh.Worktrees[j].Path {
					fresh.Worktrees[j].HasSession = ow.HasSession
					fresh.Worktrees[j].TmuxSession = ow.TmuxSession
					fresh.Worktrees[j].MemoryBytes = ow.MemoryBytes
					fresh.Worktrees[j].CPUPercent = ow.CPUPercent
					break
				}
			}
		}
		m.all[i] = fresh
		m.expanded[path] = true
		m.refilter()
		m.selectWorkspace(path)
		return annotateWorktreesCmd(fresh)
	}

	fresh := scanner.Rescan(path)
	m.all = append(m.all, fresh)
	m.expanded[path] = true
	m.refilter()
	m.selectWorkspace(path)
	return annotateWorktreesCmd(fresh)
}

// applyWorktreeStatus patches in a background-fetched status result for a
// single worktree, then refilters so the change (and any icons it affects)
// is picked up by the next render.
func (m *Model) applyWorktreeStatus(msg worktreeStatusMsg) {
	for i := range m.all {
		if m.all[i].Path != msg.repoPath {
			continue
		}
		for j := range m.all[i].Worktrees {
			if m.all[i].Worktrees[j].Path != msg.worktreePath {
				continue
			}
			wt := &m.all[i].Worktrees[j]
			wt.Dirty = msg.status.Dirty
			wt.MergedLocal = msg.status.MergedLocal
			wt.PushedRemote = msg.status.PushedRemote
			wt.RemoteMissing = msg.status.RemoteMissing
			wt.LastCommit = msg.status.LastCommit
			wt.SparseDirs = msg.status.SparseDirs
			break
		}
		break
	}
	m.refilter()
}

func (m *Model) applyResourceUsage(usage map[string]tmux.ResourceUsage) {
	for i := range m.all {
		if m.all[i].HasSession {
			u := usage[m.all[i].TmuxSession]
			m.all[i].MemoryBytes = u.MemoryBytes
			m.all[i].CPUPercent = u.CPUPercent
		}
		for j := range m.all[i].Worktrees {
			if !m.all[i].Worktrees[j].HasSession {
				continue
			}
			u := usage[m.all[i].Worktrees[j].TmuxSession]
			m.all[i].Worktrees[j].MemoryBytes = u.MemoryBytes
			m.all[i].Worktrees[j].CPUPercent = u.CPUPercent
		}
	}
	m.refilter()
}

// applyAgents refreshes each session's agent windows (and their status) from
// a periodic tmux scan, so the active view's agent rows track reality while
// gwn is open. A nil map (scan failed) leaves the existing rows untouched.
func (m *Model) applyAgents(agents map[string][]scanner.AgentWindow) {
	if agents == nil {
		return
	}
	for i := range m.all {
		if m.all[i].HasSession {
			m.all[i].Agents = agents[m.all[i].TmuxSession]
		}
		for j := range m.all[i].Worktrees {
			if m.all[i].Worktrees[j].HasSession {
				m.all[i].Worktrees[j].Agents = agents[m.all[i].Worktrees[j].TmuxSession]
			}
		}
	}
	m.refilter()
}

// anyAgentRunning reports whether any live session has an agent window in
// the "running" state, so the spinner loop keeps animating those rows.
func (m Model) anyAgentRunning() bool {
	hasRunning := func(agents []scanner.AgentWindow) bool {
		for _, a := range agents {
			if a.State == scanner.AgentStateRunning {
				return true
			}
			for _, s := range a.Sessions {
				if s.State == scanner.AgentStateRunning {
					return true
				}
			}
		}
		return false
	}
	for i := range m.all {
		if hasRunning(m.all[i].Agents) {
			return true
		}
		for j := range m.all[i].Worktrees {
			if hasRunning(m.all[i].Worktrees[j].Agents) {
				return true
			}
		}
	}
	return false
}

// selectWorkspace moves the cursor to the top-level entry for path, if present.
func (m *Model) selectWorkspace(path string) {
	for i, item := range m.filtered {
		if item.wtIdx == -1 && item.ws.Path == path {
			m.cursor = i
			return
		}
	}
}

func (m *Model) refilter() {
	if m.activeView {
		m.filtered = m.buildActiveFiltered()
	} else {
		m.filtered = m.buildTreeFiltered()
	}
	if m.cursor >= len(m.filtered) && len(m.filtered) > 0 {
		m.cursor = len(m.filtered) - 1
	}
}

// buildTreeFiltered builds the workspace list. With no query, it shows the
// normal expandable tree of workspaces (worktrees revealed via m.expanded).
// With a query, it flattens to one row per workspace and per worktree —
// same shape as the active view — and fuzzy filters over "repo" or
// "repo/branch", so you can jump directly to a branch by name.
func (m *Model) buildTreeFiltered() []listItem {
	query := m.input.Value()

	if query == "" {
		var final []listItem
		for _, ws := range m.all {
			parentIdx := len(final)
			final = append(final, listItem{ws: ws, wtIdx: -1, agentIdx: -1, sessionIdx: -1})
			if ws.Type == scanner.TypeGitRepo && m.expanded[ws.Path] {
				for j := range ws.Worktrees {
					final = append(final, listItem{ws: ws, wtIdx: j, agentIdx: -1, sessionIdx: -1, parentIdx: parentIdx})
				}
			}
		}
		return final
	}

	var items []listItem
	var labels []string
	for _, ws := range m.all {
		items = append(items, listItem{ws: ws, wtIdx: -1, agentIdx: -1, sessionIdx: -1, parentIdx: -1})
		labels = append(labels, ws.Name)
		for j, wt := range ws.Worktrees {
			// A plain (non-bare) repo's main worktree shares ws.Path and is
			// already covered by the workspace row above.
			if wt.Path == ws.Path {
				continue
			}
			items = append(items, listItem{ws: ws, wtIdx: j, agentIdx: -1, sessionIdx: -1, parentIdx: -1})
			labels = append(labels, ws.Name+"/"+wt.Branch)
		}
	}
	matches := fuzzy.Find(query, labels)
	filtered := make([]listItem, 0, len(matches))
	for _, match := range matches {
		item := items[match.Index]
		item.matchIdx = match.MatchedIndexes
		filtered = append(filtered, item)
	}
	return filtered
}

// buildActiveFiltered builds the flattened "active view" list: one row per
// workspace or worktree that currently has a live tmux session, in the same
// order as m.all (already MRU-sorted at scan time), fuzzy filtered by the
// search box over "repo" or "repo/branch". Each surviving session row is
// immediately followed by an indented, jumpable row for every agent tmux
// window live in that session.
func (m *Model) buildActiveFiltered() []listItem {
	type parent struct {
		item  listItem
		label string
	}
	var parents []parent

	for _, ws := range m.all {
		if ws.HasSession {
			parents = append(parents, parent{
				item:  listItem{ws: ws, wtIdx: -1, agentIdx: -1, sessionIdx: -1, parentIdx: -1},
				label: ws.Name,
			})
		}
		for j, wt := range ws.Worktrees {
			// A plain (non-bare) repo's main worktree shares ws.Path and was
			// already covered by the workspace-level row above.
			if wt.Path == ws.Path || !wt.HasSession {
				continue
			}
			parents = append(parents, parent{
				item:  listItem{ws: ws, wtIdx: j, agentIdx: -1, sessionIdx: -1, parentIdx: -1},
				label: ws.Name + "/" + wt.Branch,
			})
		}
	}

	// A query filters the session rows; each surviving session still shows
	// all of its agent rows (agents aren't searched independently).
	query := m.input.Value()
	if query != "" {
		labels := make([]string, len(parents))
		for i, p := range parents {
			labels[i] = p.label
		}
		matches := fuzzy.Find(query, labels)
		kept := make([]parent, 0, len(matches))
		for _, match := range matches {
			p := parents[match.Index]
			p.item.matchIdx = match.MatchedIndexes
			kept = append(kept, p)
		}
		parents = kept
	}

	var final []listItem
	for _, p := range parents {
		parentIdx := len(final)
		final = append(final, p.item)
		for k, ag := range m.agentsFor(p.item) {
			agentRowIdx := len(final)
			final = append(final, listItem{
				ws:         p.item.ws,
				wtIdx:      p.item.wtIdx,
				agentIdx:   k,
				sessionIdx: -1,
				parentIdx:  parentIdx,
			})
			for s := range ag.Sessions {
				final = append(final, listItem{
					ws:         p.item.ws,
					wtIdx:      p.item.wtIdx,
					agentIdx:   k,
					sessionIdx: s,
					parentIdx:  agentRowIdx,
				})
			}
		}
	}
	return final
}

// agentsFor returns the agent windows attached to the session behind item —
// the worktree's Agents for a worktree row, otherwise the workspace's.
func (m Model) agentsFor(item listItem) []scanner.AgentWindow {
	if item.wtIdx >= 0 {
		return item.ws.Worktrees[item.wtIdx].Agents
	}
	return item.ws.Agents
}

func (m *Model) visibleRange(height int) (int, int) {
	total := len(m.filtered)
	if total <= height {
		return 0, total
	}
	start := m.cursor - height/2
	if start < 0 {
		start = 0
	}
	end := start + height
	if end > total {
		end = total
		start = end - height
		if start < 0 {
			start = 0
		}
	}
	return start, end
}

func (m Model) openSelected() tea.Cmd {
	if m.cursor >= len(m.filtered) {
		return nil
	}
	item := m.filtered[m.cursor]

	// An agent (or session sub-row) jumps straight to that agent's tmux window,
	// and when a specific session tab is selected, asks the TUI plugin to focus
	// that tab first.
	if item.agentIdx >= 0 {
		agents := m.agentsFor(item)
		if item.agentIdx >= len(agents) {
			return nil
		}
		agent := agents[item.agentIdx]
		sessionID := ""
		if item.sessionIdx >= 0 && item.sessionIdx < len(agent.Sessions) {
			sessionID = agent.Sessions[item.sessionIdx].ID
		}
		return m.jumpToAgent(agent, sessionID)
	}

	if item.wtIdx < 0 && item.ws.IsBare {
		// The bare container itself has no working tree to open — only its
		// worktrees (revealed by expanding) are checkoutable.
		return nil
	}

	var dir, branch string
	if item.wtIdx >= 0 {
		wt := item.ws.Worktrees[item.wtIdx]
		dir = wt.Path
		branch = wt.Branch
	} else {
		dir = item.ws.Path
		branch = item.ws.Branch
	}

	var sessionName string
	if item.wtIdx >= 0 && branch != "" {
		sessionName = tmux.WorktreeSessionName(m.cfg.SessionPrefix, item.ws.Name, branch)
	} else {
		sessionName = tmux.SessionName(m.cfg.SessionPrefix, dir)
	}

	return m.openPath(dir, sessionName, branch)
}

// openPath prepares and opens a tmux session for dir/sessionName. The "diff"
// window runs cfg.ReviewCommand (substituted for that PR number) if branch
// matches the "pr-<n>" convention CheckoutPR creates, else cfg.DiffCommand.
// A fresh PR session also gets a review agent window (cfg.ReviewAgentCommand).
func (m Model) openPath(dir, sessionName, branch string) tea.Cmd {
	diffCmd := scanner.ReviewWindow(branch, m.cfg.ReviewCommand)
	if diffCmd == "" {
		diffCmd = m.cfg.DiffCommand
	}
	agentName, agentCmd := scanner.ReviewAgent(branch, m.cfg.ReviewAgentCommand, m.cfg.ReviewPrompt)
	agent := tmux.StartupAgent{Name: agentName, Command: agentCmd}

	st := m.st

	return func() tea.Msg {
		attachCmd, err := tmux.PrepareOpen(sessionName, dir, diffCmd, agent)
		if err != nil {
			return errMsg(err)
		}
		st.Touch(dir, sessionName)
		_ = st.Save()
		return sessionReadyMsg{attachCmd: attachCmd}
	}
}

// jumpToAgent brings the agent's tmux window to the foreground and exits gwn,
// dropping the user into that specific agent (opencode/claude/...) window.
// When sessionID is non-empty and the agent reports an IPC socket, it asks the
// agent TUI to focus that specific session tab first.
func (m Model) jumpToAgent(agent scanner.AgentWindow, sessionID string) tea.Cmd {
	return func() tea.Msg {
		if sessionID != "" && agent.Socket != "" {
			_ = scanner.FocusAgentSession(agent.Socket, sessionID)
		}
		attachCmd, err := tmux.JumpToWindow(agent.Session, agent.Name)
		if err != nil {
			return errMsg(err)
		}
		return sessionReadyMsg{attachCmd: attachCmd}
	}
}

// startPickAgent opens the agent picker for the selected active-view row,
// targeting that row's live session. Returns nil for a row without a live
// session (there'd be nowhere to spawn the window). An agent row targets its
// parent session, so pressing the key on an agent works too.
func (m *Model) startPickAgent() tea.Cmd {
	if len(m.cfg.Agents) == 0 || m.cursor >= len(m.filtered) {
		return nil
	}
	item := m.filtered[m.cursor]

	var session, dir string
	if item.wtIdx >= 0 {
		wt := item.ws.Worktrees[item.wtIdx]
		if !wt.HasSession {
			return nil
		}
		session, dir = wt.TmuxSession, wt.Path
	} else {
		if !item.ws.HasSession {
			return nil
		}
		session, dir = item.ws.TmuxSession, item.ws.Path
	}

	taken := make(map[string]bool)
	for _, a := range m.agentsFor(item) {
		taken[a.Name] = true
	}
	taken["diff"] = true
	taken["shell"] = true

	m.pickingAgent = true
	m.agentTargetSession = session
	m.agentTargetDir = dir
	m.agentTaken = taken
	m.agentCursor = 0
	return nil
}

func (m *Model) cancelPickAgent() {
	m.pickingAgent = false
	m.agentTargetSession = ""
	m.agentTargetDir = ""
	m.agentTaken = nil
	m.agentCursor = 0
}

func (m *Model) moveAgentCursor(delta int) {
	if len(m.cfg.Agents) == 0 {
		return
	}
	m.agentCursor += delta
	if m.agentCursor < 0 {
		m.agentCursor = 0
	}
	if m.agentCursor > len(m.cfg.Agents)-1 {
		m.agentCursor = len(m.cfg.Agents) - 1
	}
}

// updatePickAgent handles keys while the agent picker is open. Enter spawns
// the highlighted agent as a new window in the target session and jumps to
// it; j/k (and arrows) move; esc/q cancel.
func (m Model) updatePickAgent(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c", "q":
		m.cancelPickAgent()
		return m, nil
	case "enter", "l":
		if m.agentCursor >= len(m.cfg.Agents) {
			return m, nil
		}
		agent := m.cfg.Agents[m.agentCursor]
		session := m.agentTargetSession
		dir := m.agentTargetDir
		windowName := tmux.AgentWindowName(agent.Name, m.agentTaken)
		m.cancelPickAgent()
		return m, m.spawnAgent(session, dir, windowName, agent.Command)
	case "j", "down", "ctrl+n", "ctrl+j":
		m.moveAgentCursor(1)
		return m, nil
	case "k", "up", "ctrl+p", "ctrl+k":
		m.moveAgentCursor(-1)
		return m, nil
	}
	return m, nil
}

// spawnAgent creates the agent window and jumps to it, exiting gwn. It does
// not persist anything: the window now exists in tmux, so the next scan
// discovers it as an agent row on its own.
func (m Model) spawnAgent(session, dir, windowName, command string) tea.Cmd {
	return func() tea.Msg {
		if err := tmux.SpawnAgent(session, dir, windowName, command); err != nil {
			return errMsg(err)
		}
		attachCmd, err := tmux.JumpToWindow(session, windowName)
		if err != nil {
			return errMsg(err)
		}
		return sessionReadyMsg{attachCmd: attachCmd}
	}
}

// renderAgentPicker renders the agent picker in place of the workspace list.
func (m Model) renderAgentPicker() string {
	var b strings.Builder
	b.WriteString(styleHints.Render(" launch agent in "+m.agentTargetSession) + "\n")
	for i, agent := range m.cfg.Agents {
		body := " " + agent.Name
		cmd := styleBranch.Render(" " + agent.Command)
		if i == m.agentCursor {
			b.WriteString(styleSelected.Render(body) + cmd + "\n")
		} else {
			b.WriteString(styleNormal.Render(body) + cmd + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// startPickPR opens the Ctrl+R PR picker for the selected bare-repo row,
// kicking off an async gh pr list load. Returns nil if the selection is not
// a bare repo container row.
func (m *Model) startPickPR() tea.Cmd {
	if m.cursor >= len(m.filtered) {
		return nil
	}
	item := m.filtered[m.cursor]
	if item.wtIdx != -1 || !item.ws.IsBare {
		return nil
	}

	m.pickingPR = true
	m.sparseCheckout = false
	m.prRepoPath = item.ws.Path
	m.prAll = nil
	m.prFiltered = nil
	m.prCursor = 0
	m.prLoading = true
	m.prSearching = false
	m.prSearchToken++
	m.prLastSearched = ""
	m.spinnerFrame = 0
	m.input.SetValue("")
	m.input.Placeholder = "filter PRs or #number for " + item.ws.Name + "..."
	m.restoreFocusForMode()

	return m.loadPRs(item.ws.Path)
}

func (m *Model) cancelPickPR() {
	m.pickingPR = false
	m.sparseCheckout = false
	m.prRepoPath = ""
	m.prAll = nil
	m.prFiltered = nil
	m.prLoading = false
	m.prSearching = false
	m.prSearchToken++
	m.prLastSearched = ""
	m.input.SetValue("")
	m.input.Placeholder = m.searchPlaceholder()
	m.restoreFocusForMode()
}

// updatePickPRNormal handles keys in the PR picker while in vim Normal
// mode: single keys navigate and act, matching the main list's convention.
func (m Model) updatePickPRNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c", "q":
		m.cancelPickPR()
		return m, nil
	case "i", "a":
		m.mode = modeInsert
		m.input.CursorEnd()
		return m, m.input.Focus()
	case "/":
		m.input.SetValue("")
		m.prLastSearched = ""
		m.refilterPR()
		m.mode = modeInsert
		return m, m.input.Focus()
	case "ctrl+f":
		return m, m.triggerPRSearch()
	case "ctrl+s":
		m.sparseCheckout = !m.sparseCheckout
		return m, nil
	case "enter":
		return m.confirmPickPR()
	case "j", "down", "ctrl+n", "ctrl+j":
		m.movePRCursor(1)
		return m, nil
	case "k", "up", "ctrl+p", "ctrl+k":
		m.movePRCursor(-1)
		return m, nil
	}
	return m, nil
}

// updatePickPRInsert handles keys in the PR picker while typing filters —
// either because vim mode is disabled, or the user pressed "i"/"a"/"/".
func (m Model) updatePickPRInsert(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.cfg.VimMode {
			m.mode = modeNormal
			m.input.Blur()
			return m, nil
		}
		m.cancelPickPR()
		return m, nil
	case "ctrl+c":
		m.cancelPickPR()
		return m, nil
	case "ctrl+f":
		return m, m.triggerPRSearch()
	case "ctrl+s":
		m.sparseCheckout = !m.sparseCheckout
		return m, nil
	case "enter":
		return m.confirmPickPR()
	case "up", "ctrl+p":
		m.movePRCursor(-1)
		return m, nil
	case "down", "ctrl+n", "ctrl+j":
		m.movePRCursor(1)
		return m, nil
	default:
		prev := m.input.Value()
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if m.input.Value() != prev {
			m.prLastSearched = ""
			m.refilterPR()
		}
		return m, cmd
	}
}

// confirmPickPR checks out the highlighted PR (closing the picker first), or
// triggers a remote GitHub search when the query has no local matches.
func (m Model) confirmPickPR() (tea.Model, tea.Cmd) {
	if len(m.prFiltered) == 0 {
		if strings.TrimSpace(m.input.Value()) != "" && !m.prSearching {
			return m, m.triggerPRSearch()
		}
		return m, nil
	}
	if m.prCursor >= len(m.prFiltered) {
		return m, nil
	}
	pr := m.prFiltered[m.prCursor].pr
	repoPath := m.prRepoPath
	if m.sparseCheckout {
		return m, m.beginSparseDirPickerPR(repoPath, pr.Number)
	}
	m.cancelPickPR()
	return m, m.startBusy(fmt.Sprintf("checking out PR #%d...", pr.Number), m.checkoutPR(repoPath, pr.Number, nil))
}

func (m *Model) triggerPRSearch() tea.Cmd {
	query := strings.TrimSpace(m.input.Value())
	if query == "" {
		return nil
	}
	m.prSearchToken++
	token := m.prSearchToken
	repoPath := m.prRepoPath
	m.prSearching = true
	m.spinnerFrame = 0
	search := func() tea.Msg {
		prs, err := scanner.SearchPRs(repoPath, query)
		return prSearchMsg{repoPath: repoPath, query: query, token: token, prs: prs, err: err}
	}
	return tea.Batch(search, spinnerTick())
}

func (m Model) loadPRs(repoPath string) tea.Cmd {
	load := func() tea.Msg {
		prs, err := scanner.ListOpenPRs(repoPath)
		return prListMsg{repoPath: repoPath, prs: prs, err: err}
	}
	return tea.Batch(load, spinnerTick())
}

func (m *Model) movePRCursor(delta int) {
	if len(m.prFiltered) == 0 {
		return
	}
	m.prCursor += delta
	if m.prCursor < 0 {
		m.prCursor = 0
	}
	if m.prCursor > len(m.prFiltered)-1 {
		m.prCursor = len(m.prFiltered) - 1
	}
}

// refilterPR rebuilds prFiltered from prAll using the shared search input as
// a fuzzy filter over "#<number> <title> <author>". If the input parses as a
// PR number or PR URL, that PR is pinned first (or offered as a direct
// checkout row if it isn't in prAll).
func (m *Model) refilterPR() {
	query := strings.TrimSpace(m.input.Value())
	if query == "" {
		rows := make([]prRow, len(m.prAll))
		for i, pr := range m.prAll {
			rows[i] = prRow{pr: pr}
		}
		m.prFiltered = rows
		if m.prCursor >= len(m.prFiltered) {
			m.prCursor = 0
		}
		return
	}

	directNum, isDirect := scanner.ParsePRNumber(query)
	fuzzyQuery := query
	if isDirect {
		fuzzyQuery = strconv.Itoa(directNum)
	}

	labels := make([]string, len(m.prAll))
	for i, pr := range m.prAll {
		labels[i] = fmt.Sprintf("#%d %s %s", pr.Number, pr.Title, pr.Author)
	}
	matches := fuzzy.Find(fuzzyQuery, labels)
	matched := make([]scanner.PRInfo, 0, len(matches))
	for _, match := range matches {
		matched = append(matched, m.prAll[match.Index])
	}

	if isDirect {
		m.prFiltered = prRowsWithDirect(matched, query)
	} else {
		rows := make([]prRow, len(matched))
		for i, pr := range matched {
			rows[i] = prRow{pr: pr}
		}
		m.prFiltered = rows
	}
	if m.prCursor >= len(m.prFiltered) {
		m.prCursor = 0
	}
}

func prRowsWithDirect(prs []scanner.PRInfo, query string) []prRow {
	directNum, isDirect := scanner.ParsePRNumber(query)
	if !isDirect {
		rows := make([]prRow, len(prs))
		for i, pr := range prs {
			rows[i] = prRow{pr: pr}
		}
		return rows
	}

	rows := make([]prRow, 0, len(prs)+1)
	found := false
	for _, pr := range prs {
		if pr.Number == directNum {
			rows = append(rows, prRow{pr: pr})
			found = true
			break
		}
	}
	if !found {
		rows = append(rows, prRow{pr: scanner.PRInfo{Number: directNum}, direct: true})
	}
	for _, pr := range prs {
		if pr.Number == directNum {
			continue
		}
		rows = append(rows, prRow{pr: pr})
	}
	return rows
}

func mergePRs(primary, extra []scanner.PRInfo) []scanner.PRInfo {
	if len(extra) == 0 {
		return primary
	}
	seen := make(map[int]bool, len(primary))
	out := make([]scanner.PRInfo, 0, len(primary)+len(extra))
	for _, pr := range primary {
		if !seen[pr.Number] {
			seen[pr.Number] = true
			out = append(out, pr)
		}
	}
	for _, pr := range extra {
		if !seen[pr.Number] {
			seen[pr.Number] = true
			out = append(out, pr)
		}
	}
	return out
}

// checkoutPR fetches PR n for repoPath and creates a worktree for it, then
// reports the session name to open (WorktreeSessionName needs the repo name,
// computed here rather than threaded through the message).
func (m Model) checkoutPR(repoPath string, n int, sparsePaths []string) tea.Cmd {
	repoName := filepath.Base(repoPath)
	sessionPrefix := m.cfg.SessionPrefix

	return func() tea.Msg {
		dest, branch, existing, err := scanner.CheckoutPR(repoPath, n, scanner.WorktreeOptions{SparsePaths: sparsePaths})
		if err != nil {
			return prCheckedOutMsg{repoPath: repoPath, err: err}
		}
		var syncErr error
		if existing {
			syncErr = scanner.SyncPR(dest, n)
		}
		sessionName := tmux.WorktreeSessionName(sessionPrefix, repoName, branch)
		return prCheckedOutMsg{repoPath: repoPath, worktreePath: dest, sessionName: sessionName, branch: branch, syncErr: syncErr}
	}
}
