package deps

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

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
		{"1.4.post1", "1.5", UpdateMinor, true},
		{"1.4.post1", "1.4", UpdateOther, false}, // post > release
		{"1.4", "1.4.post1", UpdateOther, true},
		{"2024.1.1.1", "2024.1.1.2", UpdateOther, true}, // cola numérica completa
		{"1.0.0", "1.0.0.1", UpdateOther, true},
		{"1.0.0.1", "1.0.0", UpdateOther, false},
		{"1.0.0.0", "1.0.0", UpdateOther, false},
		{"1.0.0-beta.2", "1.0.0-beta.10", UpdateOther, true},
		{"1.0.0-beta.10", "1.0.0-beta.2", UpdateOther, false},
		{"1.0.0-alpha", "1.0.0-beta", UpdateOther, true},
		{"1.0.0-1", "1.0.0-alpha", UpdateOther, true}, // numérico < alfabético
		{"1.0a1", "1.0b1", UpdateOther, true},
		{"1.0rc1", "1.0.post1", UpdateOther, true},
		{"1.0.0-rc.1", "1.0.0-rc.1.1", UpdateOther, true},
		{"2.0.0-rc.1", "2.0.0", UpdateOther, true},
		{"1!1.0", "2.0", UpdateOther, false}, // la época manda: 1!1.0 > 2.0
		{"2.0", "1!1.0", UpdateMajor, true},
		{"1!1.0", "1!1.1", UpdateMinor, true},
		{"1!1.0", "1!1.0", UpdateOther, false},
		{"1!1.0", "2!1.0", UpdateMajor, true},
		{"x!1.0", "2.0", UpdateUnknown, false}, // época no numérica
		{"weird", "other", UpdateUnknown, false},
		{"weird", "weird", UpdateUnknown, false},
		{"1.0.0", "git", UpdateUnknown, false},
		{"1.0.0", "linked", UpdateUnknown, false},
		{"git", "1.0.0", UpdateUnknown, false},
	} {
		typ, newer := updateType(tc.cur, tc.latest)
		if typ != tc.typ || newer != tc.newer {
			t.Errorf("%s -> %s = %s,%v; quiero %s,%v", tc.cur, tc.latest, typ, newer, tc.typ, tc.newer)
		}
	}
	if v, ok := parseVer("1.4.post1"); !ok || len(v.nums) != 2 || v.kind != kindPost {
		t.Errorf("1.4.post1 = %+v", v)
	}
	if v, ok := parseVer("2024.1.1.1"); !ok || len(v.nums) != 4 {
		t.Errorf("2024.1.1.1 = %+v", v)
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

// L1: una FIFO que sustituye al lockfile tras la comprobación no bloquea la lectura.
func TestReadDoesNotBlockOnFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "package-lock.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs, err := openRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.close()
	done := make(chan error, 1)
	go func() { _, err := fs.read("package-lock.json", 1<<20); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("una FIFO no es un fichero regular")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read se bloqueó en una FIFO")
	}
}
