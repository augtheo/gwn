package scanner

import (
	"encoding/json"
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
