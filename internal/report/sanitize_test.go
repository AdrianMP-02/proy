package report_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/report"
)

func TestSanitize(t *testing.T) {
	cases := []struct{ in, notContains string }{
		{"https://u:SECRET@github.com/o/r", "SECRET"},
		{"https://TOKENONLY@github.com/o/r", "TOKENONLY"},
		{"token ghp_abcdef0123456789", "abcdef"},
		{"ghp_", "ghp_"}, // sin longitud mínima (H4)
		{"gho_abc ghu_abc ghs_abc ghr_abc", "_abc"},
		{"github_pat_11AAAA_bbbb", "11AAAA"},
		{"glpat-abc_DEF-123", "abc_DEF"},
		{"npm_" + strings.Repeat("a", 36), "aaaa"},
		{"Authorization: token SECRETO\nnext", "SECRETO"},
		{"authorization: Basic Zm9v", "Zm9v"},
		{"curl -H 'Bearer abc.def-ghi'", "abc.def"},
	}
	for _, c := range cases {
		got := report.Sanitize(c.in)
		if strings.Contains(got, c.notContains) {
			t.Errorf("Sanitize(%q) = %q aún contiene %q", c.in, got, c.notContains)
		}
		if !strings.Contains(got, report.Redacted) {
			t.Errorf("Sanitize(%q) = %q sin marcador", c.in, got)
		}
	}
	if got := report.Sanitize("nada que ocultar: a@b"); got != "nada que ocultar: a@b" {
		t.Errorf("modificó texto limpio: %q", got)
	}
	if got := report.Sanitize("next"); got != "next" {
		t.Error(got)
	}
}

// H4: sanear ANTES de truncar. Si se truncara antes, un token cortado dejaría
// un prefijo; aquí el token completo desaparece y el truncado actúa después.
func TestSanitizeTruncateOrder(t *testing.T) {
	in := strings.Repeat("x", 10) + "ghp_" + strings.Repeat("A", 40)
	got := report.SanitizeTruncate(in, 16)
	if strings.Contains(got, "ghp_") || strings.Contains(got, "AAAA") {
		t.Errorf("fuga: %q", got)
	}
	// Token que cruza el límite de truncado.
	in = strings.Repeat("x", 4094) + "ghp_SECRETSECRET"
	got = report.SanitizeTruncate(in, 4096)
	if strings.Contains(got, "ghp") || strings.Contains(got, "SECRET") {
		t.Errorf("fuga en el límite: %q", got[len(got)-20:])
	}
	// No parte runas.
	if got := report.SanitizeTruncate("ééé", 3); got != "é…" {
		t.Errorf("runas: %q", got)
	}
	if got := report.SanitizeTruncate("corto", 100); got != "corto" {
		t.Error(got)
	}
	if got := report.SanitizeTruncate("sin límite", 0); got != "sin límite" {
		t.Error(got)
	}
}

func TestShortenHome(t *testing.T) {
	if got := report.ShortenHome("/home/u/code/a", "/home/u"); got != "~/code/a" {
		t.Error(got)
	}
	if got := report.ShortenHome("/home/u", "/home/u/"); got != "~" {
		t.Error(got)
	}
	if got := report.ShortenHome("/home/user2/a", "/home/u"); got != "/home/user2/a" {
		t.Error(got)
	}
	if got := report.ShortenHome("/x", "/"); got != "/x" {
		t.Error(got)
	}
}

func TestSanitizeAllWalksEverything(t *testing.T) {
	secret := "https://u:SECRET@h/x"
	s := report.NewDoctor("v", "t", false)
	s.Repos = []report.DoctorRepo{{Path: "/home/u/r", Name: "n", Errors: []report.RepoError{{Code: "c", Message: secret}}}}
	repo := "ghp_REPO"
	s.Findings = []report.Finding{{
		ID: "x", Repo: &repo, Subject: secret, Message: "Bearer abc",
		Evidence: map[string]any{
			secret: "ok",
			"list": []any{"ghp_IN_LIST", map[string]any{"k": "glpat-zzz"}},
			"n":    3,
		},
	}}
	report.SanitizeAll(&s, "/home/u")
	out, _ := marshal(s)
	for _, bad := range []string{"SECRET", "ghp_", "glpat-", "abc", "/home/u/"} {
		if strings.Contains(out, bad) {
			t.Errorf("queda %q en %s", bad, out)
		}
	}
	if !strings.Contains(out, `"~/r"`) {
		t.Errorf("home no acortado: %s", out)
	}
	report.SanitizeAll(nil, "")
	var np *report.DoctorReport
	report.SanitizeAll(np, "")
	report.SanitizeAll(s, "") // no puntero: no-op
}

func TestTerminalSafe(t *testing.T) {
	cases := map[string]string{
		"a\x1b]52;c;ZXZpbA==\x07b":             "ab",
		"a\x1b]0;title\x1b\\b":                 "ab",
		"a\x1b[31mred\x1b[0m":                  "ared",
		"a\x1bPdcs\x1b\\b":                     "ab",
		"x\ty\nz\r":                            "xyz",
		"del\x7f c1\u0085 bidi\u202e\u2066end": "del c1 bidiend",
		"ñandú ✓":                              "ñandú ✓",
		"\u200e\u200f\u061c":                   "",
	}
	for in, want := range cases {
		if got := report.TerminalSafe(in); got != want {
			t.Errorf("TerminalSafe(%q) = %q, quiero %q", in, got, want)
		}
	}
}

func marshal(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
