package deps

import "testing"

func TestUpdateType(t *testing.T) {
	for _, tc := range []struct {
		cur, latest, typ string
		newer            bool
	}{
		{"1.0.0", "2.0.0", UpdateMajor, true},
		{"1.0.0", "1.1.0", UpdateMinor, true},
		{"1.0.0", "1.0.1", UpdatePatch, true},
		{"4.17.15", "4.18.1", UpdateMinor, true},
		{"1.0.0", "1.0.0", UpdateOther, false},
		{"2.0.0", "1.9.9", UpdateOther, false},
		{"2.0.0-beta.1", "2.0.0", UpdateOther, true},
		{"2.0.0", "2.0.0-beta.1", UpdateOther, false},
		{"v1.2.3", "1.2.4", UpdatePatch, true},
		{"2020.1", "2021.2", UpdateMajor, true},
		{"1.0.0+build1", "1.0.1", UpdatePatch, true},
		{"1.0rc1", "1.0", UpdateOther, true},
		{"weird", "other", UpdateUnknown, true},
		{"weird", "weird", UpdateUnknown, false},
	} {
		typ, newer := updateType(tc.cur, tc.latest)
		if typ != tc.typ || newer != tc.newer {
			t.Errorf("%s -> %s = %s,%v; quiero %s,%v", tc.cur, tc.latest, typ, newer, tc.typ, tc.newer)
		}
	}
	if severityForUpdate(UpdateMajor) != "low" || severityForUpdate(UpdatePatch) != "info" || severityForUpdate(UpdateUnknown) != "info" {
		t.Error("severidades")
	}
}

func TestSeverityMapping(t *testing.T) {
	for in, want := range map[string]string{"9.8": "critical", "9.0": "critical", "7.2": "high", "4": "medium", "0.1": "low", "0": "", "": "", "x": "", "11": ""} {
		if got := severityFromScore(in); got != want {
			t.Errorf("score %q = %q, quiero %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"CRITICAL": "critical", "high": "high", "MODERATE": "medium", "LOW": "low", "": "", "weird": ""} {
		if got := severityFromLabel(in); got != want {
			t.Errorf("label %q = %q, quiero %q", in, got, want)
		}
	}
}
