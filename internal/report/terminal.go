package report

import (
	"regexp"
	"strings"
)

var escapeSeqs = regexp.MustCompile(
	`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?` + // OSC (p. ej. portapapeles OSC 52)
		`|\x1b[P^_X][^\x1b]*(?:\x1b\\)?` + // DCS, PM, APC, SOS
		`|\x1b\[[0-?]*[ -/]*[@-~]?` + // CSI
		`|\x1b[@-Z\\-_]`) // otras secuencias de dos bytes

// TerminalSafe prepara texto de terceros para la salida humana (T16): elimina
// secuencias de escape completas y todo C0 (incluidos \t y \n), DEL, C1 y los
// controles bidi (U+202A-202E, U+2066-2069, y marcas U+200E, U+200F, U+061C).
func TerminalSafe(s string) string {
	s = escapeSeqs.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			return -1
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		case r == 0x200e, r == 0x200f, r == 0x061c:
			return -1
		}
		return r
	}, s)
}
