package commands

import "testing"

func stubDoctorFixes(t *testing.T) (calls *[]string) {
	t.Helper()
	var got []string
	origProxy, origIndex := doctorFixStartProxy, doctorFixBuildIndex
	doctorFixStartProxy = func() { got = append(got, "proxy") }
	doctorFixBuildIndex = func() { got = append(got, "index") }
	t.Cleanup(func() { doctorFixStartProxy, doctorFixBuildIndex = origProxy, origIndex })
	return &got
}

func TestDoctorApplyFixesNonInteractiveAppliesWithoutConfirm(t *testing.T) {
	calls := stubDoctorFixes(t)
	confirmCalls := 0
	confirm := func(string, bool) bool { confirmCalls++; return false }
	started, built := doctorApplyFixes(true, false, confirm, true, true)
	if !started || !built {
		t.Fatalf("non-interactive --fix: started=%v built=%v, want both applied", started, built)
	}
	if confirmCalls != 0 {
		t.Fatalf("non-interactive --fix asked for confirmation %d times", confirmCalls)
	}
	if len(*calls) != 2 {
		t.Fatalf("fix actions = %v, want proxy+index", *calls)
	}
}

func TestDoctorApplyFixesInteractiveRespectsConfirm(t *testing.T) {
	calls := stubDoctorFixes(t)
	no := func(string, bool) bool { return false }
	if started, built := doctorApplyFixes(true, true, no, true, true); started || built || len(*calls) != 0 {
		t.Fatal("interactive --fix applied a repair the user declined")
	}
	yes := func(string, bool) bool { return true }
	if started, built := doctorApplyFixes(true, true, yes, true, false); !started || built {
		t.Fatal("interactive --fix did not apply the confirmed repair only")
	}
}

func TestDoctorApplyFixesDisabledDoesNothing(t *testing.T) {
	calls := stubDoctorFixes(t)
	yes := func(string, bool) bool { return true }
	if started, built := doctorApplyFixes(false, false, yes, true, true); started || built || len(*calls) != 0 {
		t.Fatal("repairs ran without --fix")
	}
}
