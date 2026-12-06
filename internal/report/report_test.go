package report_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/schematest"
)

// El esquema generado debe coincidir con el versionado en schema/v1/ (ADR-0002).
// Si falla: go run ./tools/genschema (o make schema) y revisar el diff.
func TestSchemaMatchesVersioned(t *testing.T) {
	for kind := range report.SchemaFiles {
		got, err := report.GenerateSchema(kind)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(schematest.SchemaPath(kind))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("schema/v1 de %q desactualizado: ejecuta `make schema`", kind)
		}
	}
}

func TestGenerateSchemaUnknownKind(t *testing.T) {
	if _, err := report.GenerateSchema("nope"); err == nil {
		t.Fatal("esperaba error")
	}
}

func TestEmptyReportsValidateAgainstSchema(t *testing.T) {
	st := report.NewStatus("0.1.0", "2026-12-06T10:15:00Z", false)
	doc, _ := schematest.Marshal(st)
	if err := schematest.Validate(report.KindStatus, doc); err != nil {
		t.Fatalf("status: %v\n%s", err, doc)
	}
	dr := report.NewDoctor("0.1.0", "2026-12-06T10:16:00Z", true)
	doc, _ = schematest.Marshal(dr)
	if err := schematest.Validate(report.KindDoctor, doc); err != nil {
		t.Fatalf("doctor: %v\n%s", err, doc)
	}
	// Las listas vacías son [], nunca null.
	if !strings.Contains(string(doc), `"findings": []`) {
		t.Errorf("findings debe ser []: %s", doc)
	}
}

func TestFullReportsValidate(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	st := report.NewStatus("0.1.0", "2026-12-06T10:15:00Z", false)
	st.Repos = []report.Repo{{
		Path: "~/code/api", Name: "api", Branch: str("main"), Head: str("a1b2c3d"), Upstream: str("origin/main"),
		Ahead: num(1), Behind: num(0), LastCommit: &report.LastCommit{SHA: "a1b2c3d", CommittedAt: "2026-12-05T18:02:11Z"},
		Remote: &report.Remote{Name: "origin", Host: "github.com", Owner: "o", Repo: "api"},
		GitHub: report.GitHub{Status: "ok", CurrentPR: num(2), PRs: []report.PR{{
			Number: 2, Title: "t2", URL: "https://github.com/o/api/pull/2", State: "open", HeadRef: "b", BaseRef: "a", StackedOn: num(1),
			Checks: "pending", UpdatedAt: "2026-12-05T09:00:00Z",
		}, {
			Number: 1, Title: "t", URL: "https://github.com/o/api/pull/1", State: "open", HeadRef: "a", BaseRef: "main",
			Checks: "none", UpdatedAt: "2026-12-05T09:00:00Z",
		}}},
		Errors: []report.RepoError{},
	}, {
		Path: "~/code/notas", Name: "notas", Head: str("9f8e7d6"), LastCommit: &report.LastCommit{SHA: "9f8e7d6", CommittedAt: "2026-11-30T20:00:00Z"},
		GitHub: report.GitHub{Status: "not_github", PRs: []report.PR{}}, Errors: []report.RepoError{},
	}}
	doc, _ := schematest.Marshal(st)
	if err := schematest.Validate(report.KindStatus, doc); err != nil {
		t.Fatalf("status: %v\n%s", err, doc)
	}

	dr := report.NewDoctor("0.1.0", "2026-12-06T10:16:00Z", false)
	dr.Repos = []report.DoctorRepo{{Path: "~/code/api", Name: "api", Errors: []report.RepoError{}}}
	dr.ChecksRun = []report.CheckRun{{Check: "deps.vulnerable", Status: "skipped", Reason: str("--offline")}}
	dr.Findings = []report.Finding{{
		ID: "c3f1a09e2b7d", Check: "git.branch.orphan", Severity: "low", Subject: "x",
		Message: "m", Evidence: map[string]any{"reason": "no_upstream"},
	}}
	doc, _ = schematest.Marshal(dr)
	if err := schematest.Validate(report.KindDoctor, doc); err != nil {
		t.Fatalf("doctor: %v\n%s", err, doc)
	}
}

func TestSchemaRejectsInvalid(t *testing.T) {
	bad := `{"schema_version":"1.0","kind":"doctor"}`
	if err := schematest.Validate(report.KindStatus, []byte(bad)); err == nil {
		t.Fatal("un documento incompleto debe fallar")
	}
	if err := schematest.Validate(report.KindStatus, []byte("no json")); err == nil {
		t.Fatal("JSON inválido debe fallar")
	}
}

func TestRenderHuman(t *testing.T) {
	var b bytes.Buffer
	if err := report.RenderStatus(&b, report.NewStatus("v", "t", false)); err != nil || !strings.Contains(b.String(), "No repositories") {
		t.Fatalf("%v %q", err, b.String())
	}
	b.Reset()
	if err := report.RenderDoctor(&b, report.NewDoctor("v", "t", false)); err != nil || !strings.Contains(b.String(), "No findings") {
		t.Fatalf("%v %q", err, b.String())
	}

	evil := "feat\x1b]52;c;ZXZpbA==\x07/x\ty"
	one := 1
	st := report.NewStatus("v", "t", false)
	st.Repos = []report.Repo{{Path: "~/a", Branch: &evil, Ahead: &one, Errors: []report.RepoError{}}}
	b.Reset()
	if err := report.RenderStatus(&b, st); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\x1b\x07") || strings.Contains(b.String(), "ZXZpbA") {
		t.Errorf("secuencia de escape en la salida humana: %q", b.String())
	}
	if !strings.Contains(b.String(), "REPO") {
		t.Errorf("sin cabecera: %q", b.String())
	}

	dr := report.NewDoctor("v", "t", false)
	dr.Findings = []report.Finding{{Severity: "low", Check: "c", Subject: "s\n", Message: "m\u202e"}}
	b.Reset()
	if err := report.RenderDoctor(&b, dr); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\u202e") || strings.Count(b.String(), "\n") != 2 {
		t.Errorf("salida: %q", b.String())
	}
}

func TestRenderStatusCells(t *testing.T) {
	str := func(s string) *string { return &s }
	r := report.NewStatus("v", "t", false)
	r.Repos = []report.Repo{
		{Path: "~/a", Name: "a", Detached: true, Head: str("abc1234"), Dirty: report.Dirty{Staged: 1, Unstaged: 2, Untracked: 3, Conflicted: 4}, StashCount: 2, Errors: []report.RepoError{}},
		{Path: "~/b", Name: "b", Branch: str("main\x1b]52;c;ZZZ\x07"), Clean: true, Errors: []report.RepoError{}},
		{Path: "~/c", Name: "c", Errors: []report.RepoError{{Code: "unsafe_gitdir", Message: "m"}, {Code: "timeout", Message: "m"}}},
	}
	var b bytes.Buffer
	if err := report.RenderStatus(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"(detached abc1234)", "+1 ~2 ?3 !4", "clean", "unsafe_gitdir,timeout"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "ZZZ") {
		t.Errorf("secuencias de escape en la tabla:\n%q", out)
	}
}
