package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/augtheo/gwn/internal/config"
	"github.com/augtheo/gwn/internal/scanner"
	"github.com/augtheo/gwn/internal/state"
	"github.com/charmbracelet/lipgloss"
)

func TestRenderHintBoxNeverOverflows(t *testing.T) {
	widths := []int{24, 40, 60, 80, 100, 120, 160}
	modes := []struct {
		name       string
		vim        bool
		mode       mode
		activeView bool
	}{
		{"vim-normal-active", true, modeNormal, true},
		{"vim-normal-all", true, modeNormal, false},
		{"vim-insert-active", true, modeInsert, true},
		{"vim-insert-all", true, modeInsert, false},
		{"vim-visual", true, modeVisual, true},
		{"nonvim-active", false, modeInsert, true},
		{"nonvim-all", false, modeInsert, false},
	}

	for _, tc := range modes {
		for _, w := range widths {
			m := New(&config.Config{VimMode: tc.vim}, &state.State{}, nil)
			m.width = w
			m.height = 30
			m.mode = tc.mode
			m.activeView = tc.activeView

			box := m.renderFooter()
			wantWidth := m.inputWidth() + 2
			for i, line := range strings.Split(box, "\n") {
				got := lipgloss.Width(line)
				if got != wantWidth {
					t.Errorf("%s width=%d line %d: got width %d, want %d\n%s", tc.name, w, i, got, wantWidth, box)
				}
			}
		}
	}
}

func TestViewHeightFitsTerminal(t *testing.T) {
	m := New(&config.Config{VimMode: true}, &state.State{}, nil)
	m.width = 100
	m.height = 24
	m.mode = modeNormal

	out := m.View()
	lines := strings.Count(out, "\n") + 1
	if lines != m.height {
		t.Fatalf("got %d lines, want %d\n%s", lines, m.height, out)
	}
}

func TestSplitHintBoxDivider(t *testing.T) {
	m := New(&config.Config{VimMode: true}, &state.State{}, nil)
	m.mode = modeNormal
	m.activeView = true

	m.width = 100
	wide := m.renderFooter()
	if !strings.Contains(wide, "┬") || !strings.Contains(wide, "global") {
		t.Fatalf("expected split divider and global header at width 100:\n%s", wide)
	}

	m.width = 36
	narrow := m.renderFooter()
	if strings.Contains(narrow, "┬") {
		t.Fatalf("expected single-pane fallback at width 36:\n%s", narrow)
	}
}

func TestErrorBoxStacksAboveHints(t *testing.T) {
	m := New(&config.Config{VimMode: true}, &state.State{}, nil)
	m.width = 80
	m.height = 30
	m.mode = modeNormal
	m.err = errors.New("git clone: Cloning into bare repository '/Users/augustine.theodore@cognitedata.com/projects/augtheo/fjie/.bare'...\nremote: Repository not found.\nfatal: repository 'https://github.com/cij/fjie.git/' not found")

	footer := m.renderFooter()
	errIdx := strings.Index(footer, "error")
	normalIdx := strings.Index(footer, "NORMAL")
	if errIdx < 0 || normalIdx < 0 || errIdx >= normalIdx {
		t.Fatalf("expected error box above NORMAL hint box:\n%s", footer)
	}

	wantWidth := m.inputWidth() + 2
	for i, line := range strings.Split(footer, "\n") {
		if got := lipgloss.Width(line); got != wantWidth {
			t.Errorf("line %d: got width %d, want %d\n%s", i, got, wantWidth, footer)
		}
	}

	out := m.View()
	if lines := strings.Count(out, "\n") + 1; lines != m.height {
		t.Fatalf("got %d lines, want %d", lines, m.height)
	}
}

func TestStatusBoxStacksAboveHints(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*Model)
		want  string
	}{
		{"busy", func(m *Model) { m.busyStatus = "cloning owner/repo..." }, "cloning owner/repo..."},
		{"pr-loading", func(m *Model) { m.pickingPR = true; m.prLoading = true }, "loading PRs..."},
		{"pr-searching", func(m *Model) { m.pickingPR = true; m.prSearching = true }, "searching PRs..."},
		{"branch-loading", func(m *Model) { m.creatingWorktree = true; m.branchLoading = true }, "loading branches..."},
		{"sparse-loading", func(m *Model) { m.pickingSparseDirs = true; m.sparseDirsLoading = true }, "loading directories..."},
		{"importing-review", func(m *Model) { m.importingReview = true }, "importing review..."},
		{"fetching-one", func(m *Model) { m.fetchingPaths["/tmp/gwn"] = true }, "fetching gwn..."},
		{"fetching-many", func(m *Model) { m.fetchingPaths["/tmp/a"] = true; m.fetchingPaths["/tmp/b"] = true }, "fetching 2 repos..."},
	}

	for _, tc := range cases {
		m := New(&config.Config{VimMode: true}, &state.State{}, nil)
		m.width = 80
		m.height = 30
		m.mode = modeNormal
		tc.setup(&m)

		footer := m.renderFooter()
		statusIdx := strings.Index(footer, tc.want)
		hintIdx := strings.LastIndex(footer, "╭")
		if statusIdx < 0 || hintIdx < 0 || statusIdx >= hintIdx {
			t.Errorf("%s: expected status %q above hint box:\n%s", tc.name, tc.want, footer)
		}

		wantWidth := m.inputWidth() + 2
		for i, line := range strings.Split(footer, "\n") {
			if got := lipgloss.Width(line); got != wantWidth {
				t.Errorf("%s line %d: got width %d, want %d\n%s", tc.name, i, got, wantWidth, footer)
			}
		}

		out := m.View()
		if lines := strings.Count(out, "\n") + 1; lines != m.height {
			t.Errorf("%s: got %d lines, want %d", tc.name, lines, m.height)
		}
	}
}

func TestListBoxWrapsItemsCleanly(t *testing.T) {
	ws := []scanner.Workspace{
		{
			Name:       "very-long-workspace-name-for-testing-truncation",
			Path:       "/tmp/very-long-workspace-name-for-testing-truncation",
			Type:       scanner.TypeGitRepo,
			Branch:     "feature/long-branch-name",
			HasSession: true,
			Worktrees: []scanner.WorktreeInfo{
				{
					Path:       "/tmp/very-long-workspace-name-for-testing-truncation/main",
					Branch:     "main",
					HasSession: true,
					Agents: []scanner.AgentWindow{
						{Name: "opencode", Title: "OC | Implement bordered list box"},
					},
				},
			},
		},
	}

	for _, active := range []bool{true, false} {
		for _, w := range []int{60, 100} {
			m := New(&config.Config{VimMode: true}, &state.State{}, ws)
			m.width = w
			m.height = 24
			m.activeView = active
			m.refilter()

			out := m.View()
			lines := strings.Split(out, "\n")
			if len(lines) != m.height {
				t.Fatalf("active=%v width=%d: got %d lines, want %d\n%s", active, w, len(lines), m.height, out)
			}
			wantWidth := m.inputWidth() + 3 // 1-col left margin + 2 border cols
			// Lines 1..end are input box, list box, and footer boxes.
			for i := 1; i < len(lines); i++ {
				if !strings.HasPrefix(lines[i], " ") {
					t.Errorf("active=%v width=%d line %d: expected 1-space left margin\n%s", active, w, i, lines[i])
				}
				if got := lipgloss.Width(lines[i]); got != wantWidth {
					t.Errorf("active=%v width=%d line %d: got width %d, want %d\n%s", active, w, i, got, wantWidth, lines[i])
				}
			}
			if strings.Contains(out, "●") {
				t.Errorf("active=%v width=%d: expected no session dot ● in output\n%s", active, w, out)
			}
		}
	}
}

func TestDeleteConfirmBoxAndVisualPolish(t *testing.T) {
	ws := []scanner.Workspace{
		{
			Name:       "dotfiles",
			Path:       "/tmp/dotfiles",
			Type:       scanner.TypeGitRepo,
			IsBare:     true,
			HasSession: false,
			Worktrees: []scanner.WorktreeInfo{
				{
					Path:       "/tmp/dotfiles/main",
					Branch:     "main",
					HasSession: true,
					Agents: []scanner.AgentWindow{
						{Name: "opencode", Title: "OC | First agent"},
						{Name: "zsh", Title: "zsh"},
					},
				},
			},
		},
	}

	m := New(&config.Config{VimMode: true}, &state.State{}, ws)
	m.width = 100
	m.height = 24
	m.activeView = true
	m.refilter()

	out := m.View()
	if !strings.Contains(out, "1/3") {
		t.Errorf("expected list counter 1/3 in border:\n%s", out)
	}
	if !strings.Contains(out, "▎") {
		t.Errorf("expected left selection accent ▎:\n%s", out)
	}
	if !strings.Contains(out, "├─") || !strings.Contains(out, "└─") {
		t.Errorf("expected tree guides ├─ and └─ for agent sub-rows:\n%s", out)
	}

	set := matchIndexSet([]int{0, 8, 9}, len("dotfiles"))
	if !set[0] || !set[9] || !set[11] {
		t.Errorf("unexpected mapped match indices: %v", set)
	}

	m.confirmingDelete = true
	m.deleteTargets = []deleteTarget{
		{kind: deleteWorktreeKind, label: "feat-1", dirty: true, hasSession: true},
	}
	footer := m.renderFooter()
	if !strings.Contains(footer, "confirm delete") || !strings.Contains(footer, "y/enter") {
		t.Errorf("expected boxed confirm delete above hint box:\n%s", footer)
	}
	wantWidth := m.inputWidth() + 2
	for i, line := range strings.Split(footer, "\n") {
		if got := lipgloss.Width(line); got != wantWidth {
			t.Errorf("delete confirm line %d: got width %d, want %d\n%s", i, got, wantWidth, footer)
		}
	}
}

func TestResourceColumnToggle(t *testing.T) {
	ws := []scanner.Workspace{{
		Name: "gwn", Path: "/tmp/gwn", Type: scanner.TypeGitRepo,
		HasSession: true, TmuxSession: "gwn", MemoryBytes: 300 << 20, CPUPercent: 12,
	}}
	m := New(&config.Config{VimMode: true}, &state.State{}, ws)
	m.width = 100
	m.height = 24
	m.refilter()

	row := m.renderItem(0)
	if strings.Contains(row, "12%") {
		t.Errorf("expected usage hidden by default:\n%s", row)
	}
	if cmd := m.toggleResources(); cmd == nil || !m.showResources {
		t.Fatalf("expected toggle on to fetch usage")
	}
	shown := m.renderItem(0)
	if !strings.Contains(shown, "12%") {
		t.Errorf("expected usage shown after toggle:\n%s", shown)
	}
	if lipgloss.Width(row) != lipgloss.Width(shown) {
		t.Errorf("row width changed: %d vs %d", lipgloss.Width(row), lipgloss.Width(shown))
	}
	if cmd := m.toggleResources(); cmd != nil || m.showResources {
		t.Errorf("expected toggle off with no fetch")
	}
}

func TestAgentDisplayNameAndTitle(t *testing.T) {
	if got := agentDisplayName(".opencode-wrapp"); got != "opencode" {
		t.Errorf("got %q, want %q", got, "opencode")
	}
	if got := agentDisplayName(".claude-wrapped"); got != "claude" {
		t.Errorf("got %q, want %q", got, "claude")
	}
	if got := agentDisplayName("zsh"); got != "zsh" {
		t.Errorf("got %q, want %q", got, "zsh")
	}

	parent := "/Users/test/projects/augtheo/gwn/main"
	cases := []struct {
		name  string
		agent scanner.AgentWindow
		want  string
	}{
		{"oc-title", scanner.AgentWindow{Name: ".opencode-wrapp", Title: "OC | Fix layout"}, "Fix layout"},
		{"oc-fallback", scanner.AgentWindow{Name: ".opencode-wrapp", Title: "OC"}, "opencode"},
		{"redundant-shell-path", scanner.AgentWindow{Name: "zsh", Title: ".../augtheo/gwn/main"}, "shell"},
		{"subdir-shell-path", scanner.AgentWindow{Name: "zsh", Title: ".../gwn/main/internal/ui"}, ".../gwn/main/internal/ui"},
	}
	for _, tc := range cases {
		if got := agentTitle(tc.agent, parent, 40); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAgentRowAlignmentAndDynamicStateColumn(t *testing.T) {
	ws := []scanner.Workspace{
		{
			Name:   "gwn",
			Path:   "/tmp/augtheo/gwn",
			Type:   scanner.TypeGitRepo,
			IsBare: true,
			Worktrees: []scanner.WorktreeInfo{
				{
					Path:       "/tmp/augtheo/gwn/main",
					Branch:     "main",
					HasSession: true,
					Agents: []scanner.AgentWindow{
						{Name: ".opencode-wrapp", Title: "OC | Task one"},
						{Name: "very-long-agent-name-that-exceeds-col", Title: "Task two"},
						{Name: "zsh", Title: ".../augtheo/gwn/main"},
					},
				},
			},
		},
	}

	m := New(&config.Config{VimMode: true}, &state.State{}, ws)
	m.width = 90
	m.height = 24
	m.activeView = true
	m.refilter()

	wantRowW := m.inputWidth()
	for i := range m.filtered {
		row := m.renderItem(i)
		if got := lipgloss.Width(row); got != wantRowW {
			t.Errorf("row %d (no state): got width %d, want %d\n%s", i, got, wantRowW, row)
		}
	}
	if row1 := m.renderItem(1); strings.Contains(row1, ".opencode-wrapp") || !strings.Contains(row1, "opencode") {
		t.Errorf("expected normalized opencode label, got:\n%s", row1)
	}
	if row3 := m.renderItem(3); strings.Contains(row3, ".../augtheo/gwn/main") || !strings.Contains(row3, "shell") {
		t.Errorf("expected shell fallback for redundant cwd title, got:\n%s", row3)
	}

	ws[0].Worktrees[0].Agents[0].State = scanner.ClaudeStateRunning
	m.all = ws
	m.refilter()
	for i := range m.filtered {
		row := m.renderItem(i)
		if got := lipgloss.Width(row); got != wantRowW {
			t.Errorf("row %d (with state): got width %d, want %d\n%s", i, got, wantRowW, row)
		}
	}
}
