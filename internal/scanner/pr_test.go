package scanner

import "testing"

func TestParsePRNumber(t *testing.T) {
	cases := []struct {
		input string
		want  int
		ok    bool
	}{
		{"123", 123, true},
		{"#123", 123, true},
		{"  #456  ", 456, true},
		{"https://github.com/org/repo/pull/789", 789, true},
		{"https://github.com/org/repo/pull/789/files", 789, true},
		{"https://github.com/org/repo/pull/789/commits?w=1#diff", 789, true},
		{"0", 0, false},
		{"#0", 0, false},
		{"-1", 0, false},
		{"", 0, false},
		{"fix 123", 0, false},
		{"author:alice", 0, false},
		{"https://github.com/org/repo/issues/123", 0, false},
	}

	for _, tc := range cases {
		got, ok := ParsePRNumber(tc.input)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParsePRNumber(%q) = (%d, %v), want (%d, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}
