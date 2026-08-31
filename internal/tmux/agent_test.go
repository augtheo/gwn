package tmux

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestAgentLifecycle exercises the real tmux wrappers against a scratch
// session: create it the way PrepareOpen does (diff + shell), confirm
// ListWindows sees exactly those two, spawn two agents and confirm naming
// (collision -> "-2") and that ListWindows now reports them.
func TestAgentLifecycle(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	// Use a detached server-independent session name unlikely to collide.
	session := "gwn-test-agentlifecycle"
	_ = KillSession(session)
	t.Cleanup(func() { _ = KillSession(session) })

	dir := t.TempDir()
	if err := NewSession(session, dir); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if err := RenameCurrentWindow(session, "diff"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := NewWindow(session, "shell", dir); err != nil {
		t.Fatalf("new shell window: %v", err)
	}

	windows, err := ListWindows(session)
	if err != nil {
		t.Fatalf("ListWindows: %v", err)
	}
	if len(windows) != 2 {
		t.Fatalf("want 2 windows, got %d: %+v", len(windows), windows)
	}
	names := map[string]bool{}
	for _, w := range windows {
		names[w.Name] = true
	}
	if !names["diff"] || !names["shell"] {
		t.Fatalf("expected diff+shell windows, got %+v", windows)
	}

	taken := map[string]bool{"diff": true, "shell": true}
	first := AgentWindowName("opencode", taken)
	if first != "opencode" {
		t.Fatalf("first agent name = %q, want opencode", first)
	}
	if err := SpawnAgent(session, dir, first, "cat"); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	taken[first] = true

	second := AgentWindowName("opencode", taken)
	if second != "opencode-2" {
		t.Fatalf("second agent name = %q, want opencode-2", second)
	}
	if err := SpawnAgent(session, dir, second, "cat"); err != nil {
		t.Fatalf("SpawnAgent 2: %v", err)
	}

	windows, err = ListWindows(session)
	if err != nil {
		t.Fatalf("ListWindows after spawn: %v", err)
	}
	got := map[string]bool{}
	for _, w := range windows {
		got[w.Name] = true
	}
	for _, want := range []string{"diff", "shell", "opencode", "opencode-2"} {
		if !got[want] {
			t.Fatalf("missing window %q after spawn, have %+v", want, windows)
		}
	}
}

// TestAgentKeyInjection proves the status loop's contract: SpawnAgent injects
// GWN_AGENT_KEY into the agent window's environment, and that value equals
// AgentKey(session, window) — the same key the scanner-side reader builds. It
// writes the env var to a file from inside the spawned window (standing in
// for the opencode plugin) and checks it matches.
func TestAgentKeyInjection(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	session := "gwn-test-agentkey"
	_ = KillSession(session)
	t.Cleanup(func() { _ = KillSession(session) })

	dir := t.TempDir()
	if err := NewSession(session, dir); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if err := RenameCurrentWindow(session, "shell"); err != nil {
		t.Fatalf("rename: %v", err)
	}

	if err := SpawnAgent(session, dir, "opencode", "true"); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	out := filepath.Join(dir, "key.out")
	if err := SendKeysToWindow(session, "opencode",
		"printf '%s' \"$GWN_AGENT_KEY\" > "+out); err != nil {
		t.Fatalf("send-keys: %v", err)
	}

	var data []byte
	for i := 0; i < 40; i++ {
		if b, err := os.ReadFile(out); err == nil && len(b) > 0 {
			data = b
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	want := AgentKey(session, "opencode")
	if string(data) != want {
		t.Fatalf("injected GWN_AGENT_KEY = %q, want %q", string(data), want)
	}
}
