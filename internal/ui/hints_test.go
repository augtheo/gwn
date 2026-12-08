package ui

import (
	"strings"
	"testing"

	"github.com/augtheo/gwn/internal/config"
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
