package util

import "testing"

func TestParseSemverPartsPrereleaseSuffix(t *testing.T) {
	cases := map[string][]int{
		"1.2.3":        {1, 2, 3},
		"v1.2.3":       {1, 2, 3},
		"1.2.3-rc1":    {1, 2, 3},
		"1.2.3-rc.1":   {1, 2, 3},
		"1.2.3+build5": {1, 2, 3},
		"0.10.0-beta":  {0, 10, 0},
	}
	for in, want := range cases {
		got := parseSemverParts(in)
		if len(got) != len(want) {
			t.Fatalf("parseSemverParts(%q) = %v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("parseSemverParts(%q) = %v, want %v", in, got, want)
			}
		}
	}
	a, b := "1.2.3-rc1", "1.2.0"
	if SemverCompare(&a, &b) <= 0 {
		t.Errorf("SemverCompare(1.2.3-rc1, 1.2.0) = %d, want > 0", SemverCompare(&a, &b))
	}
}
