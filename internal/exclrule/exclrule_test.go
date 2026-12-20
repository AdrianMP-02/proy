package exclrule_test

import (
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/exclrule"
)

func TestStrictSubject(t *testing.T) {
	cases := []struct {
		pattern string
		want    bool
	}{
		{"lodash@* GHSA-35jh-r3h4-6jhm **", true},
		{"lodash@4.17.20 GHSA-35jh-r3h4-6jhm", true},
		{"lodash@* GHSA-35jh-r3h4-6jhm \\[frontend/package-lock.json\\]", true},
		{"@types/node@* CVE-2024-12345 **", true},
		{"@scope/name@1.2.* GHSA-35jh-r3h4-6jhm **", true},
		{"django@* PYSEC-2024-12 *", true},
		{"foo@* OSV-2024-123 *", true},
		{"golang.org/x/net@* GO-2024-2687 *", true},
		{"tokio@* RUSTSEC-2024-0001 *", true},
		// Rechazados.
		{"*@* * *", false},
		{"lo*@* GHSA-x *", false},
		{"**@**", false},
		{"lodash@* GHSA-35jh-r3h4-* **", false},
		{"lodash@*", false},
		{"lodash GHSA-35jh-r3h4-6jhm **", false},
		{"@types/no*de@* CVE-2024-12345 **", false},
		{"@types/node CVE-2024-12345 **", false},
		{"@@1.0 CVE-2024-12345 **", false},
		{"@ CVE-2024-12345 **", false},
		{"@1.0 CVE-2024-12345 **", false},
		{"lodash@* CVE-2024-123 **", false},        // CVE con menos de 4 dígitos finales
		{"lodash@* GHSA-35jh-r3h4-6jhl **", false}, // 'l' fuera del alfabeto GHSA
		{"lodash@* FOO-2024-1234 **", false},       // prefijo desconocido
		{"lodash@* CVE-2024-12345x **", false},     // no casa completo
		{"lo{a,b}sh@* CVE-2024-12345 **", false},   // llave en el paquete
		{"lo\\dash@* CVE-2024-12345 **", false},    // escape en el paquete
		{"lo[a]dash@* CVE-2024-12345 **", false},   // clase en el paquete
		{"lo?ash@* CVE-2024-12345 **", false},      // ? en el paquete
		{"@sc*/name@* CVE-2024-12345 **", false},   // comodín en el ámbito
		{"", false},
		{" CVE-2024-12345", false},
		// A1: llaves y corchetes a caballo entre tokens.
		{"lodash@{*, GHSA-35jh-r3h4-6jhm ,x}*", false},
		{"lodash@[^ GHSA-35jh-r3h4-6jhm ]*", false},
		{"lodash@*{ GHSA-35jh-r3h4-6jhm,}", false},
		{"lodash@1.{0,1} GHSA-35jh-r3h4-6jhm **", false}, // llave en la versión
		{"lodash@1.[0-9] GHSA-35jh-r3h4-6jhm **", false}, // clase en la versión
		{"lodash@1\\.0 GHSA-35jh-r3h4-6jhm **", false},   // escape en la versión
		{"lodash@1.? GHSA-35jh-r3h4-6jhm **", true},      // ? sí se admite en la versión
		{"lodash@* GHSA-35jh-r3h4-6jhm {a,b}", true},     // llave en el lockfile
		{"lodash@* GHSA-35jh-r3h4-6jhm [x]", true},       // clase en el lockfile
	}
	for _, tc := range cases {
		if got := exclrule.StrictSubject(tc.pattern); got != tc.want {
			t.Errorf("StrictSubject(%q) = %v, quiero %v", tc.pattern, got, tc.want)
		}
	}
}

func TestLists(t *testing.T) {
	if !exclrule.IsHighSeverityCheck("deps.vulnerable") || exclrule.IsHighSeverityCheck("deps.outdated") {
		t.Error("HighSeverityChecks")
	}
	if !exclrule.RequiresUntil("gh.auth.broad_scopes") || !exclrule.RequiresUntil("deps.vulnerable") || exclrule.RequiresUntil("deps.outdated") {
		t.Error("UntilRequiredChecks")
	}
	if exclrule.MaxUntilDays != 366 {
		t.Error("MaxUntilDays")
	}
}

func TestNeutralizeSlash(t *testing.T) {
	if got := exclrule.NeutralizeSlash("a/b/c"); got != "a\x00b\x00c" {
		t.Errorf("%q", got)
	}
	if strings.Contains(exclrule.NeutralizeSlash("//"), "/") {
		t.Error("quedan barras")
	}
}

func TestValidSubjectPattern(t *testing.T) {
	for p, want := range map[string]bool{
		"lodash@* GHSA-x **":     true,
		"npm:@types/*":           true,
		"[":                      false, // clase sin cerrar
		"a\x00b":                 false, // U+0000 ya presente
		"":                       false,
		strings.Repeat("a", 256): false,
		strings.Repeat("a", 255): true,
		"a\nb":                   false,
	} {
		if got := exclrule.ValidSubjectPattern(p); got != want {
			t.Errorf("ValidSubjectPattern(%q) = %v", p, got)
		}
	}
}

func TestNeutralizeSubject(t *testing.T) {
	if got := exclrule.NeutralizeSubject("a b/c"); got != "a/b\x00c" {
		t.Errorf("%q", got)
	}
}

func TestRepoGlobAnchored(t *testing.T) {
	for g, want := range map[string]bool{
		"/home/u/api":     true,
		"~/Proyectos/api": true,
		"/home/u/**":      true,
		"api":             true,
		"*":               false,
		"**":              false,
		"/**":             false,
		"**/*":            false,
		"~/**":            false,
		"./*":             false,
		"/*/*":            false,
		"{a,b}":           false,
		"/{a,b}/**":       false,
		"":                false,
		"{/**,/b,/**}":    false,
		"{/**,/b,}":       false,
		"{/a,/b}":         false,
		"/[a]/**":         false,
		"/{a,b}/x":        false,
		"/home/u/proy":    true,
		"/home/u/a\\[b":   false,
	} {
		if got := exclrule.RepoGlobAnchored(g); got != want {
			t.Errorf("RepoGlobAnchored(%q) = %v", g, got)
		}
	}
}

func TestValidSubjectPatternCountsRunes(t *testing.T) {
	if !exclrule.ValidSubjectPattern(strings.Repeat("é", 255)) {
		t.Error("255 runas deben valer")
	}
	if exclrule.ValidSubjectPattern(strings.Repeat("é", 256)) {
		t.Error("256 runas no deben valer")
	}
}

func TestRepoRawClean(t *testing.T) {
	for g, want := range map[string]bool{
		"/home/u/**":                true,
		"/home/u/proy":              true,
		"~/x":                       true,
		"~":                         true,
		"x/y":                       true,
		"**/x":                      true,
		"/x/../**":                  false,
		"/a/../**":                  false,
		"/tmp/./../**":              false,
		"x/../../../../../../../**": false,
		"~/x/../../../../../../**":  false,
		"x/../../*":                 false,
		"/a//b":                     false,
		"/a/b/":                     false,
		"/a/./b":                    false,
		"./a":                       false,
		"../a":                      false,
		"":                          false,
		"/x/~/y":                    true, // "~" fuera del inicio es un literal más
	} {
		if got := exclrule.RepoRawClean(g); got != want {
			t.Errorf("RepoRawClean(%q) = %v", g, got)
		}
	}
}

func TestRepoLiteralDepth(t *testing.T) {
	for g, want := range map[string]int{
		"/":                   0,
		"/**":                 0,
		"/**/proy":            0,
		"/*/u/proy":           0,
		"/home":               1,
		"/home/**":            1,
		"/home/*/x":           1,
		"/home/u":             2,
		"/home/u/**":          2,
		"/srv/repos/*":        2,
		"/home/u/Proyectos/a": 4,
		"/a/b\\*/c":           1, // la barra invertida es metacarácter: corta el prefijo literal
		"/a/b]/c":             1,
		"/a/b}/c":             1,
		"proy/**":             0, // relativo: sin ancla absoluta
		"./api":               0,
		"":                    0,
	} {
		if got := exclrule.RepoLiteralDepth(g); got != want {
			t.Errorf("RepoLiteralDepth(%q) = %d, quiero %d", g, got, want)
		}
	}
}

func TestRepoAbsolutePrefix(t *testing.T) {
	for g, want := range map[string]bool{
		"/home/u": true, "~/Proyectos/api": true, "~/x": true, "/": true,
		"proy/**": false, "./api": false, "~": false, "~x/y": false, "": false, "api": false,
	} {
		if got := exclrule.RepoAbsolutePrefix(g); got != want {
			t.Errorf("RepoAbsolutePrefix(%q) = %v, quiero %v", g, got, want)
		}
	}
}
