package doctor

import (
	"regexp"
	"strings"
)

// hintValue es la lista blanca de valores interpolables en un fix_hint
// (ADR-0003 T13).
var hintValue = regexp.MustCompile(`^[A-Za-z0-9._/@+-]+$`)

// SafeHintValue indica si v puede interpolarse en un fix_hint: solo
// [A-Za-z0-9._/@+-] y sin empezar por "-".
func SafeHintValue(v string) bool {
	return hintValue.MatchString(v) && !strings.HasPrefix(v, "-")
}

// quote cita v con comillas simples POSIX. Tras SafeHintValue no puede haber
// comillas simples en v, pero se escapan igualmente por defensa en profundidad.
func quote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// BranchDeleteHint devuelve `git branch -d -- '<rama>'` o nil si el nombre no
// cumple la lista blanca (T13). Nunca interpola rutas: la del repo ya está en
// finding.repo y se asume que el usuario está en él. proy no ejecuta nunca la pista.
func BranchDeleteHint(branch string) *string {
	if !SafeHintValue(branch) {
		return nil
	}
	h := "git branch -d -- " + quote(branch)
	return &h
}
