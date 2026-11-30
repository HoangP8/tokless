package util

import "testing"

func TestBunOnlyUnixDecision(t *testing.T) {
	cases := []struct {
		win  bool
		bun  string
		want bool
	}{{false, "/b/bun", true}, {false, "", false}, {true, "/b/bun", false}, {true, "", false}}
	for _, c := range cases {
		if got := bunOnlyUnix(c.win, c.bun); got != c.want {
			t.Errorf("bunOnlyUnix(%v,%q) = %v, want %v", c.win, c.bun, got, c.want)
		}
	}
}
