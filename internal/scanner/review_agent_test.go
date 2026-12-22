package scanner

import "testing"

func TestReviewAgent(t *testing.T) {
	name, cmd := ReviewAgent("pr-42", "/nix/store/x/bin/opencode --prompt {prompt}", "review PR #{pr}, it's big")
	if name != "opencode" {
		t.Errorf("name = %q, want opencode", name)
	}
	if want := `/nix/store/x/bin/opencode --prompt 'review PR #42, it'\''s big'`; cmd != want {
		t.Errorf("cmd = %q, want %q", cmd, want)
	}

	if name, cmd := ReviewAgent("feature/x", "opencode --prompt {prompt}", "p"); name != "" || cmd != "" {
		t.Errorf("non-PR branch: got %q %q, want empty", name, cmd)
	}
	if name, cmd := ReviewAgent("pr-1", "", "p"); name != "" || cmd != "" {
		t.Errorf("empty command: got %q %q, want empty", name, cmd)
	}
}
