package doctor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/exclrule"
	"github.com/AdrianMP-02/proy/internal/report"
)

func strp(s string) *string { return &s }

func fnd(check, repo, subject, sev string) report.Finding {
	var r *string
	if repo != "" {
		r = strp(repo)
	}
	return report.Finding{ID: FindingID(check, "/canon"+repo, subject), Check: check, Severity: sev, Repo: r, Subject: subject, Message: "m", Evidence: map[string]any{}}
}

func TestMatchSubject(t *testing.T) {
	const pat = "lodash@* GHSA-35jh-r3h4-6jhm **"
	for _, tc := range []struct {
		pattern, subject string
		want             bool
	}{
		// `**` cruza "/" aunque no sea un componente completo (ADR-0005 §1).
		{pat, "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [package-lock.json]", true},
		{pat, "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [frontend/package-lock.json]", true},
		{pat, "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [a/b/c/package-lock.json]", true},
		{pat, "lodash@4.17.20 GHSA-AAAA-r3h4-6jhm [x]", false},
		{pat, "underscore@1 GHSA-35jh-r3h4-6jhm [x]", false},
		// B1: `*` no cruza tokens (U+0020).
		{pat, "lodash@4 GHSA-aaaa-bbbb-cccc [evil GHSA-35jh-r3h4-6jhm x/lock]", false},
		{"lodash@* GHSA-35jh-r3h4-6jhm *", "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [package-lock.json]", true},
		// Corchete literal escapado.
		{`lodash@4.17.20 GHSA-35jh-r3h4-6jhm \[frontend/package-lock.json\]`, "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [frontend/package-lock.json]", true},
		{`lodash@4.17.20 GHSA-35jh-r3h4-6jhm \[frontend/package-lock.json\]`, "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [package-lock.json]", false},
		// Paquete con ámbito: `*` casa "/" del nombre.
		{"@types/node@* CVE-2024-12345 **", "@types/node@20.1.0 CVE-2024-12345 [pnpm-lock.yaml]", true},
		{"@scope/name@* GHSA-35jh-r3h4-6jhm **", "@scope/name@1.2.3 GHSA-35jh-r3h4-6jhm [web/package-lock.json]", true},
		{"@scope/name@* GHSA-35jh-r3h4-6jhm **", "@scope/other@1.2.3 GHSA-35jh-r3h4-6jhm [web/package-lock.json]", false},
		{"npm:@types/*", "npm:@types/node", true},
		{"npm:@types/*", "npm:typescript", false},
		{"npm:typescript", "npm:typescript", true},
		{"npm:type?cript", "npm:typescript", true},
		{"npm:{a,typescript}", "npm:typescript", true},
		{"npm:[tx]ypescript", "npm:typescript", true},
		// U+0000 está reservado: nunca casa, ni en el patrón ni en el subject.
		{"a\x00b", "a/b", false},
		{"a/b", "a\x00b", false},
		{"*", "a\x00b", false},
		{"a\x00*", "a/b", false},
		// Patrón inválido: no casa.
		{"[", "[", false},
	} {
		if got := matchSubject(tc.pattern, tc.subject); got != tc.want {
			t.Errorf("matchSubject(%q, %q) = %v, quiero %v", tc.pattern, tc.subject, got, tc.want)
		}
	}
}

func TestApplyExclusionsAND(t *testing.T) {
	fs := []report.Finding{
		fnd(CheckOutdated, "/a", "npm:typescript", SevLow),
		fnd(CheckOutdated, "/b", "npm:typescript", SevLow),
		fnd(CheckOutdated, "/a", "npm:vite", SevLow),
		fnd(CheckOrphan, "/a", "npm:typescript", SevLow),
	}
	canon := map[string]string{"/a": "/canon/a", "/b": "/canon/b"}
	kept, ex, used, warns := applyExclusions(fs, canon, []Exclusion{
		{Index: 1, Check: CheckOutdated, Repo: "/canon/a", Subject: "npm:typescript", Reason: "r"},
	})
	if len(ex) != 1 || ex[0].Finding.Repo == nil || *ex[0].Finding.Repo != "/a" || ex[0].Finding.Subject != "npm:typescript" || ex[0].Finding.Check != CheckOutdated {
		t.Fatalf("solo debe excluirse el que casa los tres campos: %+v", ex)
	}
	if len(kept) != 3 || len(warns) != 0 || !used[1] {
		t.Errorf("kept=%d warns=%v used=%v", len(kept), warns, used)
	}
	// El id del excluido es el mismo que tendría sin excluir.
	if ex[0].Finding.ID != fs[0].ID {
		t.Error("el id cambió")
	}
	// Sin reglas, todo se queda y las listas no son nil.
	kept, ex, used, _ = applyExclusions(fs, canon, nil)
	if len(kept) != 4 || ex == nil || len(ex) != 0 || used == nil {
		t.Errorf("%d %v %v", len(kept), ex, used)
	}
}

func TestApplyExclusionsRepoGlobAndMissingFields(t *testing.T) {
	fs := []report.Finding{fnd(CheckOrphan, "/x/api", "b", SevLow), fnd(CheckOrphan, "/x/web", "b", SevLow), fnd(CheckBroadScopes, "", "scopes", SevMedium)}
	canon := map[string]string{"/x/api": "/canon/x/api", "/x/web": "/canon/x/web"}
	_, ex, _, _ := applyExclusions(fs, canon, []Exclusion{{Index: 1, Check: CheckOrphan, Repo: "/canon/x/*", Reason: "r"}})
	if len(ex) != 2 {
		t.Errorf("glob de repo: %d", len(ex))
	}
	// Una regla sin repo ni subject vale para todo el check.
	_, ex, _, _ = applyExclusions(fs, canon, []Exclusion{{Index: 1, Check: CheckBroadScopes, Reason: "r"}})
	if len(ex) != 1 || ex[0].Finding.Check != CheckBroadScopes {
		t.Errorf("%+v", ex)
	}
	// Una regla con repo nunca casa un hallazgo global.
	_, ex, _, _ = applyExclusions(fs, canon, []Exclusion{{Index: 1, Check: CheckBroadScopes, Repo: "/canon/**", Reason: "r"}})
	if len(ex) != 0 {
		t.Errorf("%+v", ex)
	}
}

func TestApplyExclusionsLowestIndexWins(t *testing.T) {
	fs := []report.Finding{fnd(CheckOutdated, "/a", "npm:vite", SevLow)}
	until := "2027-01-01"
	// Desordenadas a propósito: gana la de menor índice, no la primera de la lista.
	kept, ex, used, _ := applyExclusions(fs, nil, []Exclusion{
		{Index: 3, Check: CheckOutdated, Reason: "tercera"},
		{Index: 2, Check: CheckOutdated, Subject: "npm:*", Reason: "segunda", Until: &until},
		{Index: 1, Check: CheckOutdated, Subject: "npm:other", Reason: "primera"},
	})
	if len(kept) != 0 || len(ex) != 1 || ex[0].Exclusion.Rule != 2 || ex[0].Exclusion.Reason != "segunda" || ex[0].Exclusion.Until == nil || *ex[0].Exclusion.Until != until {
		t.Fatalf("%+v", ex)
	}
	if used[1] || !used[2] || !used[3] {
		t.Errorf("used = %v (las reglas que casan se marcan, la 1 no)", used)
	}
}

// ADR-0005 §5.4: control en ejecución con un check que NO está en
// HighSeverityChecks pero emite high.
func TestApplyExclusionsHighSeverityRuntimeControl(t *testing.T) {
	if exclrule.IsHighSeverityCheck(CheckOrphan) {
		t.Fatal("el test supone que git.branch.orphan no está en HighSeverityChecks")
	}
	high := fnd(CheckOrphan, "/a", "lodash@1.0.0 GHSA-35jh-r3h4-6jhm [x]", SevHigh)
	canon := map[string]string{"/a": "/canon/a"}
	until := "2027-01-01"

	// Sin subject/until: se queda en kept, aviso exacto, y cuenta para --fail-on high.
	kept, ex, _, warns := applyExclusions([]report.Finding{high}, canon, []Exclusion{{Index: 4, Check: CheckOrphan, Repo: "/canon/a", Reason: "r"}})
	if len(ex) != 0 || len(kept) != 1 {
		t.Fatalf("kept=%d excluded=%d", len(kept), len(ex))
	}
	want := []string{"warning: exclusion #4 cannot exclude high/critical finding " + high.ID + ": rule lacks subject/until"}
	if !reflect.DeepEqual(warns, want) {
		t.Errorf("avisos = %q, quiero %q", warns, want)
	}
	if !AtLeast(kept[0].Severity, "high") {
		t.Error("--fail-on high debe seguir alcanzándolo")
	}
	if s := summarize(kept); s.Total != 1 || s.BySeverity.High != 1 {
		t.Errorf("summary = %+v", s)
	}

	// Solo subject sin until, o until sin subject, o subject laxo: tampoco.
	for name, r := range map[string]Exclusion{
		"subject sin until": {Index: 1, Check: CheckOrphan, Subject: "lodash@* GHSA-35jh-r3h4-6jhm **", Reason: "r"},
		"until sin subject": {Index: 1, Check: CheckOrphan, Until: &until, Reason: "r"},
		"subject laxo":      {Index: 1, Check: CheckOrphan, Subject: "*", Until: &until, Reason: "r"},
	} {
		if _, ex, _, w := applyExclusions([]report.Finding{high}, canon, []Exclusion{r}); len(ex) != 0 || len(w) != 1 {
			t.Errorf("%s: excluded=%d warns=%v", name, len(ex), w)
		}
	}

	// Regla estricta (subject con aviso literal + until): sí lo excluye, sin aviso.
	h2 := fnd(CheckVulnerable, "/a", "lodash@4.17.20 GHSA-35jh-r3h4-6jhm [frontend/package-lock.json]", SevHigh)
	strict := Exclusion{Index: 2, Check: CheckVulnerable, Repo: "/canon/a", Subject: "lodash@* GHSA-35jh-r3h4-6jhm **", Until: &until, Reason: "r"}
	kept, ex, _, warns = applyExclusions([]report.Finding{h2}, canon, []Exclusion{strict})
	if len(kept) != 0 || len(ex) != 1 || ex[0].Exclusion.Rule != 2 || len(warns) != 0 {
		t.Errorf("kept=%d ex=%+v warns=%v", len(kept), ex, warns)
	}

	// Varias reglas: gana la primera ESTRICTA aunque haya una no estricta de menor índice;
	// con una estricta no hay avisos.
	loose := Exclusion{Index: 1, Check: CheckVulnerable, Repo: "/canon/a", Reason: "laxa"}
	kept, ex, _, warns = applyExclusions([]report.Finding{h2}, canon, []Exclusion{strict, loose})
	if len(ex) != 1 || ex[0].Exclusion.Rule != 2 || len(warns) != 0 || len(kept) != 0 {
		t.Errorf("ex=%+v warns=%v", ex, warns)
	}
	// Dos no estrictas: un aviso por cada par regla/hallazgo.
	loose2 := Exclusion{Index: 7, Check: CheckVulnerable, Reason: "laxa 2"}
	_, ex, _, warns = applyExclusions([]report.Finding{h2}, canon, []Exclusion{loose, loose2})
	if len(ex) != 0 || len(warns) != 2 || !strings.Contains(warns[0], "#1") || !strings.Contains(warns[1], "#7") {
		t.Errorf("warns=%v", warns)
	}
	// critical se trata igual.
	crit := fnd(CheckOrphan, "/a", "c", SevCritical)
	if _, ex, _, w := applyExclusions([]report.Finding{crit}, canon, []Exclusion{{Index: 1, Check: CheckOrphan, Reason: "r"}}); len(ex) != 0 || len(w) != 1 {
		t.Errorf("critical: %v %v", ex, w)
	}
}

// Heurística de mantenimiento (ADR-0005 §5.1): solo deps/osv.go emite high o
// critical. Si otro fichero de checks los usa, hay que declarar su check en
// exclrule.HighSeverityChecks (y su gramática en StrictSubject) y ampliar esta lista.
func TestHighSeverityEmittersAreDeclared(t *testing.T) {
	allowed := map[string]string{"osv.go": CheckVulnerable} // fichero -> check declarado
	for _, c := range allowed {
		if !exclrule.IsHighSeverityCheck(c) {
			t.Errorf("%s emite high/critical y no está en HighSeverityChecks", c)
		}
	}
	for _, dir := range []string{".", "../deps"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			base := filepath.Base(f)
			if strings.HasSuffix(base, "_test.go") || base == "doctor.go" || base == "exclude.go" || base == "severity.go" {
				continue
			}
			src, err := os.ReadFile(f) //nolint:gosec // test
			if err != nil {
				t.Fatal(err)
			}
			s := string(src)
			if _, ok := allowed[base]; ok {
				continue
			}
			for _, tok := range []string{"SevHigh", "SevCritical", `"high"`, `"critical"`} {
				if strings.Contains(s, tok) {
					t.Errorf("%s usa %s: ¿emite high/critical? Declara el check en exclrule.HighSeverityChecks y StrictSubject, y añádelo a este test", f, tok)
				}
			}
		}
	}
}
