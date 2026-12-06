package report_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/report"
)

func tok(prefix string, n int) string { return prefix + strings.Repeat("A1b2", n/4+1)[:n] }

func TestSanitize(t *testing.T) {
	cases := []struct{ in, notContains string }{
		{"https://u:SECRET@github.com/o/r", "SECRET"},
		{"https://TOKENONLY@github.com/o/r", "TOKENONLY"},
		// MEDIO-1: contraseña con @ o con / (regex ávida: redacta de más, nunca de menos).
		{"clone https://u:p@ssWORD@host/x.git failed", "ssWORD"},
		{"clone https://u:pa/ssWORD@host/x.git failed", "ssWORD"},
		{"token " + tok("ghp_", 36), "A1b2"},
		{"x=" + tok("gho_", 40) + " " + tok("ghu_", 36) + " " + tok("ghs_", 36) + " " + tok("ghr_", 36), "A1b2"},
		{tok("github_pat_", 30), "A1b2"},
		{tok("glpat-", 24), "A1b2"},
		{"(" + tok("npm_", 36) + ")", "A1b2"},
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
	// Texto limpio (incluidos prefijos sueltos y cadenas cortas) no se altera.
	for _, clean := range []string{"nada que ocultar: a@b", "next", "ghp_", "npm_config_registry", "glpat-abc", "weight_x", "git@github.com:o/r"} {
		if got := report.Sanitize(clean); got != clean {
			t.Errorf("modificó texto limpio %q -> %q", clean, got)
		}
	}
}

// H4: se sanea ANTES de truncar: el token completo desaparece y el truncado
// actúa después, sin dejar prefijos aprovechables.
func TestSanitizeTruncateOrder(t *testing.T) {
	in := strings.Repeat("x", 10) + " " + tok("ghp_", 40)
	got := report.SanitizeTruncate(in, 16)
	if strings.Contains(got, "ghp_") || strings.Contains(got, "A1b2") {
		t.Errorf("fuga: %q", got)
	}
	in = strings.Repeat("x", 4090) + " " + tok("ghp_", 40)
	got = report.SanitizeTruncate(in, 4096)
	if strings.Contains(got, "ghp") || strings.Contains(got, "A1b2") {
		t.Errorf("fuga en el límite: %q", got[len(got)-20:])
	}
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
	// Solo prefijo o tras delimitador.
	if got := report.ShortenHome("/data/home/u/x and '/home/u/y' at=/home/u", "/home/u"); got != "/data/home/u/x and '~/y' at=~" {
		t.Error(got)
	}
	if got := report.ShortenHome("/home/u.old/x", "/home/u"); got != "/home/u.old/x" {
		t.Error(got)
	}
}

func TestSanitizeAllWalksEverything(t *testing.T) {
	secret := "https://u:SECRET@h/x"
	s := report.NewDoctor("v", "t", false)
	s.Repos = []report.DoctorRepo{{Path: "/home/u/r", Name: "n", Errors: []report.RepoError{{Code: "c", Message: secret}}}}
	repo := tok("ghp_", 36)
	s.Findings = []report.Finding{{
		ID: "x", Repo: &repo, Subject: secret, Message: "Bearer abc",
		Evidence: map[string]any{
			secret: "ok",
			"list": []any{tok("ghp_", 36), map[string]any{"k": tok("glpat-", 24)}},
			"n":    3,
		},
	}}
	report.SanitizeAll(&s, "/home/u")
	out, _ := marshal(s)
	for _, bad := range []string{"SECRET", "ghp_", "glpat-", "abc", "/home/u/", "A1b2"} {
		if strings.Contains(out, bad) {
			t.Errorf("queda %q en %s", bad, out)
		}
	}
	if !strings.Contains(out, `"~/r"`) {
		t.Errorf("home no acortado: %s", out)
	}
	// BAJO-2: los campos de identidad (path, name) no pasan por los patrones de
	// token, solo por userinfo y ShortenHome.
	id := report.NewDoctor("v", "t", false)
	id.Repos = []report.DoctorRepo{{Path: "/home/u/npm_" + strings.Repeat("a", 36), Name: "ghp_" + strings.Repeat("b", 40), Errors: []report.RepoError{}}}
	report.SanitizeAll(&id, "/home/u")
	if id.Repos[0].Path != "~/npm_"+strings.Repeat("a", 36) || id.Repos[0].Name != "ghp_"+strings.Repeat("b", 40) {
		t.Errorf("identidad alterada: %+v", id.Repos[0])
	}
	idu := report.NewDoctor("v", "t", false)
	idu.Repos = []report.DoctorRepo{{Path: "https://u:S@ss@h/x", Name: "n", Errors: []report.RepoError{}}}
	report.SanitizeAll(&idu, "")
	if strings.Contains(idu.Repos[0].Path, "ss") {
		t.Errorf("userinfo en path: %q", idu.Repos[0].Path)
	}
	report.SanitizeAll(nil, "")
	var np *report.DoctorReport
	report.SanitizeAll(np, "")
	report.SanitizeAll(s, "") // no puntero: no-op
}

// BAJO (hito 1): la ruta de un paquete scoped de npm no es userinfo, pero
// ninguna variante con contraseña puede pasar.
func TestRedactUserinfoNpmScopeVsPassword(t *testing.T) {
	keep := []string{
		"https://registry.npmjs.org/@types/node",
		"https://registry.npmjs.org/@types/node/-/node-1.0.0.tgz",
		"GET https://registry.npmjs.org/@scope%2fpkg 404",
		"see https://github.com/o/r/blob/main/@x/y",
	}
	for _, k := range keep {
		if got := report.Sanitize(k); got != k {
			t.Errorf("sobre-redacta %q -> %q", k, got)
		}
	}
	// Userinfo con ":" y otra "@" más adelante: se sobre-redacta hasta la última "@".
	if got := report.Sanitize("https://u:SECRET@host/@types/node@1.0"); got != "https://***@1.0" {
		t.Errorf("userinfo + ruta scoped: %q", got)
	}
	if got := report.Sanitize("https://u:p@a/ss@host/x"); got != "https://***@host/x" {
		t.Errorf("u:p@a/ss@host: %q", got)
	}
	// Con userinfo sin "@" extra en la ruta se conserva host y ruta.
	if got := report.Sanitize("https://u:SECRET@host/x/y"); got != "https://***@host/x/y" {
		t.Errorf("userinfo normal: %q", got)
	}
	// Límite documentado (BAJO-2): userinfo sin ":" con "/" no se redacta.
	if got := report.Sanitize("https://tok/en@host"); got != "https://tok/en@host" {
		t.Errorf("límite documentado cambiado: %q", got)
	}
	for _, leak := range []string{
		"https://u:pa/ssSECRET@host/x", "https://u:p@a/ssSECRET@host/x", "https://u:p@ssSECRET@host/x", "https://u:SECRET@host/@types/node",
		"https://u:12/SECRET@host", "https://TOKEN@host/@types/node",
	} {
		got := report.Sanitize(leak)
		if strings.Contains(got, "SECRET") || strings.Contains(got, "TOKEN") || !strings.Contains(got, report.Redacted) {
			t.Errorf("filtra %q -> %q", leak, got)
		}
	}
	// Límite documentado: host:puerto + "/@" se sobre-redacta (prefiere redactar de más).
	if got := report.Sanitize("https://h:8080/@types/node"); !strings.Contains(got, report.Redacted) {
		t.Errorf("host:puerto debe sobre-redactar: %q", got)
	}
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

func TestTerminalSafeInvisibles(t *testing.T) {
	in := "a\u2028b\u2029c\u200bd\u200de\u2060f\u2064g\u206ah\u206fi\ufeffj\U000E0041k"
	if got := report.TerminalSafe(in); got != "abcdefghijk" {
		t.Errorf("TerminalSafe = %q", got)
	}
}
