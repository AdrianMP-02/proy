package deps

import (
	"strconv"
	"strings"
	"unicode"
)

// Clases de sufijo respecto a la release: pre < release < post.
const (
	kindPre  = -1
	kindNone = 0
	kindPost = 1
)

// ver es una versión comparable de forma aproximada (semver y PEP 440): cola
// numérica COMPLETA, un sufijo (prerelease o post) y sus identificadores.
type ver struct {
	epoch int // época PEP 440 ("1!2.0"); 0 si no hay
	nums  []int
	kind  int
	suf   []string // identificadores del sufijo: "beta", "10"...
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// tokens trocea un sufijo en series de dígitos y de letras ("rc1" -> rc, 1).
func tokens(s string) []string {
	var out []string
	cur := ""
	for _, r := range strings.ToLower(s) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			continue
		}
		if cur != "" && unicode.IsDigit(rune(cur[0])) != unicode.IsDigit(r) {
			out = append(out, cur)
			cur = ""
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// parseVer interpreta "1.2.3", "v1.2", "1.2.3-beta.1", "1.4.post1",
// "2020.1.1.1" o "1.0rc1". Al encontrar un componente que empieza por letra se
// queda con lo ya parseado y lo restante es el sufijo.
func parseVer(s string) (ver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if before, _, ok := strings.Cut(s, "+"); ok {
		s = before
	}
	var v ver
	if before, after, ok := strings.Cut(s, "!"); ok { // época PEP 440
		n, err := strconv.Atoi(before)
		if !isDigits(before) || err != nil {
			return ver{}, false
		}
		v.epoch = n
		s = after
	}
	core, pre, hasPre := strings.Cut(s, "-")
	var suffix string
	if hasPre {
		suffix = pre
	}
	parts := strings.Split(core, ".")
	for i, p := range parts {
		if isDigits(p) {
			n, err := strconv.Atoi(p)
			if err != nil {
				return ver{}, false
			}
			v.nums = append(v.nums, n)
			continue
		}
		// "0rc1": dígitos iniciales y resto; "post1": todo es sufijo.
		j := 0
		for j < len(p) && p[j] >= '0' && p[j] <= '9' {
			j++
		}
		if j > 0 {
			n, err := strconv.Atoi(p[:j])
			if err != nil {
				return ver{}, false
			}
			v.nums = append(v.nums, n)
		}
		rest := strings.Join(append([]string{p[j:]}, parts[i+1:]...), ".")
		if suffix != "" {
			rest += "." + suffix
		}
		suffix = rest
		break
	}
	if len(v.nums) == 0 {
		return ver{}, false
	}
	v.suf = tokens(suffix)
	switch {
	case len(v.suf) == 0:
		v.kind = kindNone
	case isPostWord(v.suf[0]):
		v.kind = kindPost
	default:
		v.kind = kindPre
	}
	return v, true
}

func isPostWord(w string) bool { return w == "post" || w == "rev" || w == "r" }

// cmpTokens compara identificadores: los numéricos por valor (beta.2 < beta.10),
// un numérico es menor que uno alfabético, y el prefijo más corto es menor.
func cmpTokens(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		x, y := a[i], b[i]
		switch {
		case isDigits(x) && isDigits(y):
			nx, _ := strconv.Atoi(x)
			ny, _ := strconv.Atoi(y)
			if nx != ny {
				return nx - ny
			}
		case isDigits(x):
			return -1
		case isDigits(y):
			return 1
		default:
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
		}
	}
	return len(a) - len(b)
}

// cmpVer devuelve >0 si a > b, <0 si a < b, 0 si son iguales.
func cmpVer(a, b ver) int {
	if a.epoch != b.epoch {
		return a.epoch - b.epoch
	}
	for i := 0; i < len(a.nums) || i < len(b.nums); i++ {
		var x, y int
		if i < len(a.nums) {
			x = a.nums[i]
		}
		if i < len(b.nums) {
			y = b.nums[i]
		}
		if x != y {
			return x - y
		}
	}
	if a.kind != b.kind {
		return a.kind - b.kind
	}
	return cmpTokens(a.suf, b.suf)
}

// Tipos de actualización (evidence.update_type).
const (
	UpdateMajor   = "major"
	UpdateMinor   = "minor"
	UpdatePatch   = "patch"
	UpdateOther   = "other"
	UpdateUnknown = "unknown"
)

func num(v ver, i int) int {
	if i < len(v.nums) {
		return v.nums[i]
	}
	return 0
}

// updateType clasifica el salto de current a latest. newer es false si latest
// no es posterior a current (no hay nada que actualizar). Nota: con CalVer
// (2024.1 -> 2025.1) y con 0.x (0.5 -> 0.6) «major» y «minor» no significan lo
// que en semver; se documenta en el README. Si current o latest no se pueden
// interpretar devuelve (UpdateUnknown, false): una versión no parseable nunca es
// un hallazgo, en npm ni en Python (A6).
func updateType(current, latest string) (typ string, newer bool) {
	c, okC := parseVer(current)
	l, okL := parseVer(latest)
	if !okC || !okL {
		return UpdateUnknown, false // no comparable: nunca es un hallazgo (A6)
	}
	switch {
	case cmpVer(l, c) <= 0:
		return UpdateOther, false
	case l.epoch != c.epoch, num(l, 0) != num(c, 0):
		return UpdateMajor, true
	case num(l, 1) != num(c, 1):
		return UpdateMinor, true
	case num(l, 2) != num(c, 2):
		return UpdatePatch, true
	}
	return UpdateOther, true
}

// severityForUpdate: major = low; el resto, info (ADR-0002 §4).
func severityForUpdate(typ string) string {
	if typ == UpdateMajor {
		return "low"
	}
	return "info"
}
