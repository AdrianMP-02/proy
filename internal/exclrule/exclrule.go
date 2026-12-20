// Package exclrule reúne las reglas compartidas de las exclusiones de
// `proy doctor` (ADR-0005 §5.1): las usa config al validar y doctor al aplicar.
// Es un paquete hoja: no importa nada de internal/.
package exclrule

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

// MaxUntilDays es el horizonte máximo de `until` (días desde la carga) en las
// reglas que lo exigen.
const MaxUntilDays = 366

// HighSeverityChecks son los checks que pueden emitir severidad high o
// critical. Sus reglas exigen repo, subject estricto y until. Un check nuevo
// que pueda emitir high/critical se añade aquí junto con su gramática en
// StrictSubject.
var HighSeverityChecks = []string{"deps.vulnerable"}

// UntilRequiredChecks son los checks sensibles sin severidad alta en los que
// `until` también es obligatorio (ADR-0005 §5.3).
var UntilRequiredChecks = []string{"gh.auth.broad_scopes"}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// IsHighSeverityCheck indica si el check está en HighSeverityChecks.
func IsHighSeverityCheck(check string) bool { return contains(HighSeverityChecks, check) }

// RequiresUntil indica si las reglas de ese check deben llevar `until`
// (HighSeverityChecks y UntilRequiredChecks).
func RequiresUntil(check string) bool {
	return IsHighSeverityCheck(check) || contains(UntilRequiredChecks, check)
}

// advisoryRe son las gramáticas de aviso literal admitidas (ADR-0005 §5.2).
var advisoryRe = regexp.MustCompile(`^(?:` +
	`GHSA-[23456789cfghjmpqrvwx]{4}-[23456789cfghjmpqrvwx]{4}-[23456789cfghjmpqrvwx]{4}` +
	`|CVE-[0-9]{4}-[0-9]{4,}` +
	`|PYSEC-[0-9]{4}-[0-9]+` +
	`|OSV-[0-9]{4}-[0-9]+` +
	`|GO-[0-9]{4}-[0-9]{4,}` +
	`|RUSTSEC-[0-9]{4}-[0-9]{4}` +
	`)$`)

const globMeta = "*?[]{}\\"

// StrictSubject indica si el patrón de subject de deps.vulnerable
// (`<pkg>@<ver> <aviso> [<lockfile>]`) fija paquete y aviso literales: al menos
// dos tokens separados por U+0020, paquete sin metacaracteres y aviso que casa
// entero con una gramática conocida. La versión admite solo `*` y `?`; el
// lockfile (tercer token en adelante) admite cualquier glob.
func StrictSubject(pattern string) bool {
	tokens := strings.Split(pattern, " ")
	if len(tokens) < 2 {
		return false
	}
	first := tokens[0]
	start := 0
	if strings.HasPrefix(first, "@") { // paquete npm con ámbito: el @ inicial es del nombre
		start = 1
	}
	at := strings.IndexByte(first[start:], '@')
	if at < 0 {
		return false
	}
	name := first[:start+at]
	if name == "" || name == "@" || strings.ContainsAny(name, globMeta) {
		return false
	}
	// A1: la versión solo admite `*` y `?`; `{ } [ ] \` podrían abarcar varios
	// tokens y desplazar el aviso literal fuera del patrón efectivo.
	if strings.ContainsAny(first[start+at+1:], "{}[]\\") {
		return false
	}
	return advisoryRe.MatchString(tokens[1])
}

// NeutralizeSubject prepara patrón y subject para doublestar: "/" pasa a U+0000
// (deja de ser separador) y U+0020 pasa a "/" (único separador), de modo que `*`
// y `?` no crucen tokens y `**` sí (ADR-0005 §1, B1). Se aplica igual a ambos.
// Solo se usa con patrones StrictSubject: en el resto, U+0020 no separa y `*`
// casa cualquier subject.
func NeutralizeSubject(s string) string {
	return strings.ReplaceAll(NeutralizeSlash(s), " ", "/")
}

// RepoGlobAnchored indica si el glob de `repo` tiene al menos un componente literal, es decir, no casa con cualquier ruta.
// Ignora los componentes vacíos, ".", ".." y "~". Un componente es literal solo
// si no tiene ningún metacarácter (la coma cuenta como tal, por las llaves).
// Rechaza (no anclado) cualquier glob con `{`, `}` o `[`: la alternancia y las
// clases pueden abarcar varios componentes (`{/**,/b,/**}` casa cualquier ruta
// aunque `b,` parezca literal). Es conservador con los escapes `\{` y `\[`: se
// rechazan aunque sean literales. Debe evaluarse sobre el glob canónico (el que
// de verdad se casa) y sobre el escrito por el usuario (un `*` relativo se ancla
// al cwd al canonicalizar, pero no es una ruta concreta), además de RepoRawClean.
func RepoGlobAnchored(g string) bool {
	if strings.ContainsAny(g, "{}[") {
		return false
	}
	for _, c := range strings.Split(g, "/") {
		switch c {
		case "", ".", "..", "~":
			continue
		}
		if !strings.ContainsAny(c, globMeta+",") {
			return true
		}
	}
	return false
}

// RepoAbsolutePrefix indica si el `repo` escrito por el usuario empieza por `/`
// o `~/`. Un relativo se ancla al cwd al canonicalizar y la misma regla
// significaría cosas distintas según desde dónde se ejecute `proy` (A6).
func RepoAbsolutePrefix(g string) bool {
	return strings.HasPrefix(g, "/") || strings.HasPrefix(g, "~/")
}

// RepoLiteralDepth devuelve cuántos componentes literales tiene el prefijo de un
// glob canónico absoluto, es decir, los anteriores al primero con algún
// metacarácter de globMeta (incluida `\`). Un glob que no empieza por `/`
// devuelve 0. Debe medirse sobre el glob canónico (symlinks resueltos), no sobre
// el texto escrito: `~/enlace/**` con `enlace` -> `/` es `/**` (A6, P4 del CISO).
func RepoLiteralDepth(canonical string) int {
	if !strings.HasPrefix(canonical, "/") {
		return 0
	}
	n := 0
	for _, c := range strings.Split(canonical[1:], "/") {
		// Cortar en un componente vacío es seguro: RepoRawClean ya rechaza antes
		// los vacíos (y la barra final) en las reglas de HighSeverityChecks.
		if c == "" || strings.ContainsAny(c, globMeta) {
			break
		}
		n++
	}
	return n
}

// RepoRawClean indica si el glob de `repo`, tal como lo escribió el usuario, no
// tiene componentes `.`, `..` ni vacíos (salvo la `/` inicial y un `~` inicial).
// Esos componentes se colapsan al canonicalizar (filepath.Join/Clean) y pueden
// anular los literales que los preceden: `/x/../**` acabaría siendo `/**`.
// Las reglas de HighSeverityChecks exigen esta forma limpia (ADR-0005 §5.2).
func RepoRawClean(g string) bool {
	if g == "" {
		return false
	}
	comps := strings.Split(g, "/")
	if comps[0] == "" { // ruta absoluta: la barra inicial no cuenta
		comps = comps[1:]
	}
	for _, c := range comps {
		switch c {
		case "", ".", "..":
			return false
		}
	}
	return true
}

// NeutralizeSlash sustituye "/" por U+0000. Se aplica igual al patrón y al
// subject para que "/" no sea separador en doublestar (ADR-0005 §1).
func NeutralizeSlash(s string) string { return strings.ReplaceAll(s, "/", "\x00") }

// ValidSubjectPattern valida un patrón de subject: 1 a 255 caracteres, sin
// caracteres de control (U+0000 incluido, que se reserva a NeutralizeSlash) y
// glob válido tras neutralizar "/".
func ValidSubjectPattern(p string) bool {
	if p == "" || utf8.RuneCountInString(p) > 255 || strings.IndexFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 {
		return false
	}
	return doublestar.ValidatePattern(NeutralizeSlash(p)) && doublestar.ValidatePattern(NeutralizeSubject(p))
}
