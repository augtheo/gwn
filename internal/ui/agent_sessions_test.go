package ui

import (
	"strings"
	"testing"

	"github.com/augtheo/gwn/internal/config"
	"github.com/augtheo/gwn/internal/scanner"
	"github.com/augtheo/gwn/internal/state"
	"github.com/charmbracelet/lipgloss"
)

func TestActiveViewThreeLevelAgentTree(t *testing.T) {
	workspaces := []scanner.Workspace{
		{
			Path:        "/tmp/repo",
			Name:        "repo",
			Type:        scanner.TypeGitRepo,
			HasSession:  true,
			TmuxSession: "gwn-repo",
			Agents: []scanner.AgentWindow{
				{
					Session: "gwn-repo",
					Index:   3,
					Name:    "opencode",
					State:   scanner.ClaudeStateWaiting,
					Socket:  "/tmp/gwn-test.sock",
					Sessions: []scanner.AgentSession{
						{ID: "ses_1", Title: "Fix auth", State: scanner.ClaudeStateRunning, Active: true},
						{ID: "ses_2", Title: "Refactor UI", State: scanner.ClaudeStateWaiting, Active: false},
					},
				},
				{
					Session: "gwn-repo",
					Index:   4,
					Name:    "claude",
				},
			},
		},
	}

	m := New(&config.Config{}, &state.State{}, workspaces)
	m.width = 100
	m.height = 30
	m.activeView = true
	m.refilter()

	// Expect: repo, opencode, ses_1, ses_2, claude
	if len(m.filtered) != 5 {
		t.Fatalf("len(filtered) = %d, want 5", len(m.filtered))
	}
	if m.filtered[0].agentIdx != -1 || m.filtered[0].sessionIdx != -1 {
		t.Fatalf("row 0 should be workspace: %+v", m.filtered[0])
	}
	if m.filtered[1].agentIdx != 0 || m.filtered[1].sessionIdx != -1 {
		t.Fatalf("row 1 should be opencode agent: %+v", m.filtered[1])
	}
	if m.filtered[2].agentIdx != 0 || m.filtered[2].sessionIdx != 0 || m.filtered[2].parentIdx != 1 {
		t.Fatalf("row 2 should be ses_1: %+v", m.filtered[2])
	}
	if m.filtered[3].agentIdx != 0 || m.filtered[3].sessionIdx != 1 || m.filtered[3].parentIdx != 1 {
		t.Fatalf("row 3 should be ses_2: %+v", m.filtered[3])
	}
	if m.filtered[4].agentIdx != 1 || m.filtered[4].sessionIdx != -1 {
		t.Fatalf("row 4 should be claude agent: %+v", m.filtered[4])
	}

	if !m.anyAgentRunning() {
		t.Fatalf("anyAgentRunning() = false, want true (ses_1 is running)")
	}

	// Render every row and verify width matches inputWidth and session titles appear.
	wantW := m.inputWidth()
	for i := range m.filtered {
		m.cursor = i
		row := m.renderItem(i)
		if gotW := lipgloss.Width(row); gotW != wantW {
			t.Errorf("row %d width = %d, want %d: %q", i, gotW, wantW, row)
		}
	}
	if !strings.Contains(m.renderItem(2), "Fix auth") {
		t.Errorf("row 2 missing session title: %q", m.renderItem(2))
	}
	if !strings.Contains(m.renderItem(3), "Refactor UI") {
		t.Errorf("row 3 missing session title: %q", m.renderItem(3))
	}
}
