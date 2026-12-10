package scanner

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// TestReadAgentState confirms the reader round-trips a status file written
// under the shared key scheme (tmux.AgentKey), and that unknown/missing
// files degrade to ClaudeStateNone rather than erroring.
func TestReadAgentState(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)

	key := "mysess__opencode-2"
	statusDir := filepath.Join(dir, "gwn", "agent-status")
	if err := os.MkdirAll(statusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"state": "attention", "updated": 123})
	if err := os.WriteFile(filepath.Join(statusDir, key+".json"), body, 0o644); err != nil {
		t.Fatal(err)
	}

	if got := ReadAgentState(key); got != ClaudeStateAttention {
		t.Fatalf("ReadAgentState(%q) = %q, want attention", key, got)
	}
	if got := ReadAgentState("nope__missing"); got != ClaudeStateNone {
		t.Fatalf("missing key = %q, want none", got)
	}

	// An unrecognized state string is treated as no known state.
	bad, _ := json.Marshal(map[string]any{"state": "bogus"})
	_ = os.WriteFile(filepath.Join(statusDir, "s__bad.json"), bad, 0o644)
	if got := ReadAgentState("s__bad"); got != ClaudeStateNone {
		t.Fatalf("bogus state = %q, want none", got)
	}
}

func TestReadAgentStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)

	key := "mysess__opencode"
	statusDir := filepath.Join(dir, "gwn", "agent-status")
	if err := os.MkdirAll(statusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"state":  "running",
		"socket": "/tmp/gwn-abc.sock",
		"sessions": []map[string]any{
			{"id": "ses_1", "title": "Fix auth", "state": "running", "active": true},
			{"id": "ses_2", "title": "Refactor", "state": "bogus", "active": false},
			{"id": "", "title": "Ignored"},
		},
	})
	if err := os.WriteFile(filepath.Join(statusDir, key+".json"), body, 0o644); err != nil {
		t.Fatal(err)
	}

	got := ReadAgentStatus(key)
	if got.State != ClaudeStateRunning {
		t.Fatalf("State = %q, want running", got.State)
	}
	if got.Socket != "/tmp/gwn-abc.sock" {
		t.Fatalf("Socket = %q, want /tmp/gwn-abc.sock", got.Socket)
	}
	if len(got.Sessions) != 2 {
		t.Fatalf("len(Sessions) = %d, want 2", len(got.Sessions))
	}
	if got.Sessions[0] != (AgentSession{ID: "ses_1", Title: "Fix auth", State: ClaudeStateRunning, Active: true}) {
		t.Fatalf("Sessions[0] = %+v", got.Sessions[0])
	}
	if got.Sessions[1] != (AgentSession{ID: "ses_2", Title: "Refactor", State: ClaudeStateNone, Active: false}) {
		t.Fatalf("Sessions[1] = %+v", got.Sessions[1])
	}
}

func TestFocusAgentSession(t *testing.T) {
	sock := filepath.Join(os.TempDir(), "gwn-test-focus.sock")
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ln.Close()
		_ = os.Remove(sock)
	}()

	gotCh := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		var req struct {
			Focus string `json:"focus"`
		}
		_ = json.Unmarshal([]byte(line), &req)
		gotCh <- req.Focus
		_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
	}()

	if err := FocusAgentSession(sock, "ses_target"); err != nil {
		t.Fatalf("FocusAgentSession error: %v", err)
	}
	if got := <-gotCh; got != "ses_target" {
		t.Fatalf("received focus = %q, want ses_target", got)
	}
}
