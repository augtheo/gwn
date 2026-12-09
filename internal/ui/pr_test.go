package ui

import (
	"strings"
	"testing"

	"github.com/augtheo/gwn/internal/config"
	"github.com/augtheo/gwn/internal/scanner"
	"github.com/augtheo/gwn/internal/state"
)

func TestPRPickerDirectNumberAndURL(t *testing.T) {
	m := New(&config.Config{}, &state.State{}, nil)
	m.width = 100
	m.height = 30
	m.pickingPR = true
	m.prRepoPath = "/tmp/repo"
	m.prAll = []scanner.PRInfo{
		{Number: 1452, Title: "Fix auth", Author: "alice"},
		{Number: 900, Title: "Add metrics", Author: "bob"},
	}

	// Number not in prAll: direct checkout row pinned first, fuzzy match second.
	m.input.SetValue("452")
	m.refilterPR()
	if len(m.prFiltered) != 2 {
		t.Fatalf("got %d rows, want 2: %+v", len(m.prFiltered), m.prFiltered)
	}
	if !m.prFiltered[0].direct || m.prFiltered[0].pr.Number != 452 {
		t.Fatalf("row 0 = %+v, want direct #452", m.prFiltered[0])
	}
	if m.prFiltered[1].direct || m.prFiltered[1].pr.Number != 1452 {
		t.Fatalf("row 1 = %+v, want loaded #1452", m.prFiltered[1])
	}

	// URL for a PR already in prAll: pinned as real (non-direct) row without duplication.
	m.input.SetValue("https://github.com/org/repo/pull/900/files")
	m.refilterPR()
	if len(m.prFiltered) != 1 || m.prFiltered[0].direct || m.prFiltered[0].pr.Number != 900 {
		t.Fatalf("URL match = %+v, want single non-direct #900", m.prFiltered)
	}

	// Direct checkout works even while initial list is still loading.
	m.prAll = nil
	m.prLoading = true
	m.input.SetValue("#321")
	m.refilterPR()
	if len(m.prFiltered) != 1 || !m.prFiltered[0].direct || m.prFiltered[0].pr.Number != 321 {
		t.Fatalf("loading direct = %+v, want direct #321", m.prFiltered)
	}
	if got := m.renderPRList(); !strings.Contains(got, "Checkout PR #321 directly") {
		t.Fatalf("expected direct checkout row while loading, got %q", got)
	}
}

func TestPRPickerRemoteSearch(t *testing.T) {
	m := New(&config.Config{}, &state.State{}, nil)
	m.width = 100
	m.height = 30
	m.pickingPR = true
	m.prRepoPath = "/tmp/repo"
	m.prAll = []scanner.PRInfo{
		{Number: 100, Title: "Initial PR", Author: "alice"},
	}

	m.input.SetValue("author:bob")
	m.refilterPR()
	if len(m.prFiltered) != 0 {
		t.Fatalf("expected 0 local matches, got %d", len(m.prFiltered))
	}
	if got := m.renderPRList(); !strings.Contains(got, "search GitHub") {
		t.Fatalf("expected GitHub search prompt, got %q", got)
	}

	m.prSearchToken = 1
	m.prSearching = true
	next, _ := m.Update(prSearchMsg{
		repoPath: "/tmp/repo",
		query:    "author:bob",
		token:    1,
		prs: []scanner.PRInfo{
			{Number: 42, Title: "Older PR", Author: "bob"},
			{Number: 100, Title: "Initial PR", Author: "alice"},
		},
	})
	m = next.(Model)

	if m.prSearching {
		t.Fatalf("expected prSearching=false after prSearchMsg")
	}
	if len(m.prFiltered) != 2 || m.prFiltered[0].pr.Number != 42 {
		t.Fatalf("unexpected remote results: %+v", m.prFiltered)
	}
	if len(m.prAll) != 2 {
		t.Fatalf("expected merged prAll len 2 (deduped), got %d", len(m.prAll))
	}

	// Empty remote search result shows "no open PRs matching" instead of prompting again.
	m.input.SetValue("nonexistent")
	m.refilterPR()
	m.prSearchToken = 2
	m.prSearching = true
	next, _ = m.Update(prSearchMsg{
		repoPath: "/tmp/repo",
		query:    "nonexistent",
		token:    2,
		prs:      nil,
	})
	m = next.(Model)
	if got := m.renderPRList(); !strings.Contains(got, "no open PRs matching") {
		t.Fatalf("expected no-match message, got %q", got)
	}
}
