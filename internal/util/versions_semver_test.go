package util

import "testing"

func TestSemverComparePrerelease(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.2.3-rc1", "1.2.0", 1},
		{"1.2.3-rc1", "1.2.3", -1},
		{"v1.2.3", "1.2.3-rc.1", 1},
		{"1.2.3-rc1", "1.2.4", -1},
		{"1.2.3+build-5", "1.2.3", 0},
		{"0.10.0-beta", "0.9.9", 1},
		{"1.2.0-rc.1", "1.2.0-rc.2", -1},
		{"1.2.0-beta.9", "1.2.0-beta.10", -1},
		{"1.2.0-beta.9", "1.2.0-alpha.10+b", 1},
		{"1.2.0-1", "1.2.0-beta", -1},
		{"1.2.0-rc", "1.2.0-rc.1", -1},
	} {
		if got := SemverCompare(&c.a, &c.b); got != c.want {
			t.Errorf("SemverCompare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
