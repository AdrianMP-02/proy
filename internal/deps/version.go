package deps

import (
	"strconv"
	"strings"
)

// ver es una versión comparable de forma aproximada (npm y PEP 440): hasta
// tres componentes numéricos y un sufijo de prerelease.
type ver struct {
	nums [3]int
	pre  string
}

// parseVer interpreta "1.2.3", "v1.2", "1.2.3-beta.1" o "2020.1.1.post1".
func parseVer(s string) (ver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if before, _, ok := strings.Cut(s, "+"); ok {
		s = before
	}
	var v ver
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre {
		v.pre = pre
	}
	parts := strings.Split(core, ".")
	for i, p := range parts {
		if i >= 3 {
			break
		}
		digits := p
		for j, r := range p { // "1rc1", "post1": se queda con los dígitos iniciales
			if r < '0' || r > '9' {
				digits = p[:j]
				if v.pre == "" {
					v.pre = p[j:]
				}
				break
			}
		}
		if digits == "" {
			return ver{}, i > 0
		}
		n, err := strconv.Atoi(digits)
		if err != nil {
			return ver{}, false
		}
		v.nums[i] = n
	}
	return v, true
}

// cmpVer devuelve >0 si a > b, <0 si a < b, 0 si son iguales.
func cmpVer(a, b ver) int {
	for i := range a.nums {
		if a.nums[i] != b.nums[i] {
			return a.nums[i] - b.nums[i]
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "": // una release es mayor que su prerelease
		return 1
	case b.pre == "":
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

// Tipos de actualización (evidence.update_type).
const (
	UpdateMajor   = "major"
	UpdateMinor   = "minor"
	UpdatePatch   = "patch"
	UpdateOther   = "other"
	UpdateUnknown = "unknown"
)

// updateType clasifica el salto de current a latest. newer es false si latest
// no es posterior a current (no hay nada que actualizar).
func updateType(current, latest string) (typ string, newer bool) {
	c, okC := parseVer(current)
	l, okL := parseVer(latest)
	if !okC || !okL {
		return UpdateUnknown, current != latest
	}
	switch {
	case cmpVer(l, c) <= 0:
		return UpdateOther, false
	case l.nums[0] != c.nums[0]:
		return UpdateMajor, true
	case l.nums[1] != c.nums[1]:
		return UpdateMinor, true
	case l.nums[2] != c.nums[2]:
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
