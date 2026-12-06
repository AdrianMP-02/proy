package report_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/report"
)

func on(n int) *int { return &n }

func TestStackInfo(t *testing.T) {
	cases := []struct {
		name    string
		prs     []report.PR
		longest int
		cycle   bool
	}{
		{"vacío", nil, 0, false},
		{"suelto", []report.PR{{Number: 1}}, 1, false},
		{"cadena de 3", []report.PR{{Number: 3, StackedOn: on(2)}, {Number: 2, StackedOn: on(1)}, {Number: 1}}, 3, false},
		{"cadena de 4 y un suelto", []report.PR{{Number: 4, StackedOn: on(3)}, {Number: 3, StackedOn: on(2)}, {Number: 2, StackedOn: on(1)}, {Number: 1}, {Number: 9}}, 4, false},
		{"ciclo de 2", []report.PR{{Number: 1, StackedOn: on(2)}, {Number: 2, StackedOn: on(1)}}, 2, true},
		{"ciclo con cola", []report.PR{{Number: 5, StackedOn: on(1)}, {Number: 1, StackedOn: on(2)}, {Number: 2, StackedOn: on(1)}}, 3, true},
		{"autociclo", []report.PR{{Number: 1, StackedOn: on(1)}}, 1, true},
		{"referencia colgante", []report.PR{{Number: 1, StackedOn: on(99)}}, 1, false},
	}
	for _, c := range cases {
		if n, cyc := report.StackInfo(c.prs); n != c.longest || cyc != c.cycle {
			t.Errorf("%s: %d %v, quiero %d %v", c.name, n, cyc, c.longest, c.cycle)
		}
	}
}

func TestRenderPRsAndBaseColumns(t *testing.T) {
	str := func(s string) *string { return &s }
	pr := func(n int, head, base string, st *int) report.PR {
		return report.PR{Number: n, HeadRef: head, BaseRef: base, StackedOn: st}
	}
	gh := func(status string, cur *int, prs ...report.PR) report.GitHub {
		return report.GitHub{Status: status, PRs: prs, CurrentPR: cur}
	}
	r := report.NewStatus("v", "t", false)
	r.Repos = []report.Repo{
		{Path: "~/stack", Branch: str("c"), GitHub: gh("ok", on(43), pr(41, "a", "main", nil), pr(42, "b", "a", on(41)), pr(43, "c", "b\x1b]52;c;ZZZ\x07\u202e", on(42))), Errors: []report.RepoError{}},
		{Path: "~/single", GitHub: gh("ok", nil, pr(1, "a", "main", nil)), Errors: []report.RepoError{}},
		{Path: "~/none", GitHub: gh("ok", nil), Errors: []report.RepoError{}},
		{Path: "~/cycle", GitHub: gh("ok", nil, pr(1, "a", "b", on(2)), pr(2, "b", "a", on(1))), Errors: []report.RepoError{}},
		{Path: "~/nogh", GitHub: gh("not_github", nil), Errors: []report.RepoError{}},
		{Path: "~/off", GitHub: gh("offline", nil), Errors: []report.RepoError{}},
		{Path: "~/missing", GitHub: gh("gh_missing", nil), Errors: []report.RepoError{}},
		{Path: "~/auth", GitHub: gh("gh_unauthenticated", nil), Errors: []report.RepoError{}},
		{Path: "~/rate", GitHub: gh("rate_limited", nil), Errors: []report.RepoError{}},
		{Path: "~/future", GitHub: gh("algo_nuevo", nil), Errors: []report.RepoError{}},
	}
	var b bytes.Buffer
	if err := report.RenderStatus(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "PRS") || !strings.Contains(out, "BASE") {
		t.Errorf("faltan columnas:\n%s", out)
	}
	row := func(name string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, name+" ") {
				return strings.Join(strings.Fields(l), " ")
			}
		}
		t.Fatalf("sin fila %s en\n%s", name, out)
		return ""
	}
	for name, want := range map[string]string{
		"~/stack":   "3 stack:3 #43>b",
		"~/single":  " 1 - ",
		"~/none":    " 0 - ",
		"~/cycle":   "2 cycle",
		"~/nogh":    " - - ",
		"~/off":     " offline ",
		"~/missing": "no-gh",
		"~/auth":    "no-auth",
		"~/rate":    "rate_limited",
		"~/future":  " - - ",
	} {
		if got := " " + row(name) + " "; !strings.Contains(got, want) {
			t.Errorf("%s: %q no contiene %q", name, got, want)
		}
	}
	// T16: nada de controles ni bidi aunque la rama base venga de GitHub.
	if strings.ContainsAny(out, "\x1b\x07\u202e") || strings.Contains(out, "ZZZ") {
		t.Errorf("secuencias de escape en la tabla:\n%q", out)
	}
}

func TestGHErrorDoesNotHideGitColumns(t *testing.T) {
	r := report.NewStatus("v", "t", false)
	r.Repos = []report.Repo{
		{Path: "~/a", Clean: true, GitHub: report.GitHub{Status: "gh_unauthenticated", PRs: []report.PR{}}, Errors: []report.RepoError{{Code: "gh_unauthenticated", Message: "m"}}},
		{Path: "~/b", Clean: true, Errors: []report.RepoError{{Code: "git_error", Message: "m"}}},
	}
	var b bytes.Buffer
	if err := report.RenderStatus(&b, r); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(b.String(), "\n")
	if !strings.Contains(lines[1], "clean") || strings.Contains(lines[2], "clean") {
		t.Errorf("\n%s", b.String())
	}
}
