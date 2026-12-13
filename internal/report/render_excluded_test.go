package report_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/report"
)

func exFinding(sev, subject string, rule int, until *string, reason string) report.ExcludedFinding {
	repo := "~/code/api"
	return report.ExcludedFinding{
		Finding:   report.Finding{ID: "000000000001", Check: "deps.vulnerable", Severity: sev, Repo: &repo, Subject: subject, Message: "m", Evidence: map[string]any{}},
		Exclusion: report.Exclusion{Rule: rule, Reason: reason, Until: until},
	}
}

func render(t *testing.T, r report.DoctorReport, show bool) string {
	t.Helper()
	var b bytes.Buffer
	if err := report.RenderDoctorOptions(&b, r, report.RenderOptions{ShowExcluded: show}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRenderNoFindingsWithExcluded(t *testing.T) {
	r := report.NewDoctor("v", "t", false)
	r.Excluded = []report.ExcludedFinding{exFinding("low", "a", 1, nil, "r"), exFinding("info", "b", 2, nil, "r")}
	out := render(t, r, false)
	if !strings.Contains(out, "No findings (2 excluded by configuration).") {
		t.Errorf("%q", out)
	}
	if !strings.Contains(out, "2 findings excluded by configuration. Use --show-excluded to list them.") {
		t.Errorf("%q", out)
	}
	if strings.Contains(out, "EXCLUDED") {
		t.Errorf("sin --show-excluded y sin high/critical no hay tabla: %q", out)
	}
	if got := render(t, r, true); !strings.Contains(got, "SEVERITY  CHECK") || !strings.Contains(got, "RULE") || strings.Contains(got, "Use --show-excluded") {
		t.Errorf("con --show-excluded: %q", got)
	}
}

func TestRenderHighExcludedAlwaysListed(t *testing.T) {
	until := "2027-02-01"
	r := report.NewDoctor("v", "t", false)
	r.Excluded = []report.ExcludedFinding{
		exFinding("high", "lodash@4 GHSA-35jh-r3h4-6jhm [p.json]", 3, &until, "no explotable"),
		exFinding("low", "oculto", 1, nil, "r"),
	}
	out := render(t, r, false)
	for _, want := range []string{
		"EXCLUDED", "SEVERITY", "RULE", "REASON", "UNTIL", "lodash@4", " 3 ", "2027-02-01", "no explotable",
		"2 findings excluded by configuration (1 high). Use --show-excluded to list them.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en\n%s", want, out)
		}
	}
	if strings.Contains(out, "oculto") {
		t.Errorf("el excluido low no debe listarse sin --show-excluded:\n%s", out)
	}
	if got := render(t, r, true); !strings.Contains(got, "oculto") || !strings.Contains(got, "\n-") && !strings.Contains(got, "  -") {
		t.Errorf("--show-excluded debe listar todos (until null = '-'):\n%s", got)
	}
}

func TestRenderExcludedTerminalSafe(t *testing.T) {
	r := report.NewDoctor("v", "t", false)
	r.Excluded = []report.ExcludedFinding{exFinding("high", "s", 1, nil, "motivo\x1b]52;c;ZZZ\x07\nfalso")}
	out := render(t, r, false)
	if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "ZZZ\n") {
		t.Errorf("secuencia de escape o salto de línea en reason: %q", out)
	}
}

func TestRenderSingularExcluded(t *testing.T) {
	r := report.NewDoctor("v", "t", false)
	r.Excluded = []report.ExcludedFinding{exFinding("critical", "s", 1, nil, "r")}
	out := render(t, r, false)
	if !strings.Contains(out, "1 finding excluded by configuration (1 critical).") {
		t.Errorf("%q", out)
	}
}
