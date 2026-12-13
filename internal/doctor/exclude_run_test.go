package doctor_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/AdrianMP-02/proy/internal/doctor"
)

// Run aplica las exclusiones antes de ordenar y resumir (ADR-0005 §2).
func TestRunAppliesExclusions(t *testing.T) {
	dir := newRepo(t)
	for _, b := range []string{"lonely", "lonely2"} {
		branchWithCommit(t, dir, b)
	}
	canon, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	opts := doctor.Options{Checks: []string{doctor.CheckOrphan}, Exclusions: []doctor.Exclusion{
		{Index: 1, Check: doctor.CheckOutdated, Reason: "no casa nada"},
		{Index: 2, Check: doctor.CheckOrphan, Repo: canon, Subject: "lonely", Reason: "rama de prueba"},
	}}
	res, _ := runDoctor(t, newRunner(t, &fakeGH{}), opts, dir)

	if got := subjects(res, doctor.CheckOrphan); !reflect.DeepEqual(got, []string{"lonely2"}) {
		t.Fatalf("findings = %v\n%s", got, dump(res))
	}
	if len(res.Excluded) != 1 {
		t.Fatalf("excluded = %d", len(res.Excluded))
	}
	ex := res.Excluded[0]
	if ex.Finding.Subject != "lonely" || ex.Exclusion.Rule != 2 || ex.Exclusion.Reason != "rama de prueba" || ex.Exclusion.Until != nil {
		t.Errorf("%+v", ex)
	}
	if ex.Finding.ID != doctor.FindingID(doctor.CheckOrphan, canon, "lonely") {
		t.Errorf("el id del excluido debe ser el de siempre: %s", ex.Finding.ID)
	}
	if res.Summary.Total != 1 || res.Summary.Total != len(res.Findings) {
		t.Errorf("summary.total = %d con %d findings", res.Summary.Total, len(res.Findings))
	}
	if !res.UsedRules[2] || res.UsedRules[1] || len(res.Warnings) != 0 {
		t.Errorf("used=%v warnings=%v", res.UsedRules, res.Warnings)
	}
	if c := checkRun(t, res, doctor.CheckOrphan); c.Status != "ran" {
		t.Errorf("las exclusiones no tocan checks_run: %+v", c)
	}
	// Sin reglas: Excluded es [] (no nil) para que el JSON lo emita.
	res, _ = runDoctor(t, newRunner(t, &fakeGH{}), doctor.Options{Checks: []string{doctor.CheckOrphan}}, dir)
	if res.Excluded == nil || len(res.Excluded) != 0 || len(res.Findings) != 2 {
		t.Errorf("%v %d", res.Excluded, len(res.Findings))
	}
}
