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
// controles bidi (U+202A-202E, U+2066-2069, marcas U+200E, U+200F, U+061C), separadores
// U+2028/2029, ceros de ancho U+200B-200D, U+2060-2064, U+206A-206F, U+FEFF y
// los caracteres de etiqueta U+E0000-E007F.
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
		case r == 0x2028, r == 0x2029, r >= 0x200b && r <= 0x200d, r >= 0x2060 && r <= 0x2064,
			r >= 0x206a && r <= 0x206f, r == 0xfeff, r >= 0xe0000 && r <= 0xe007f:
			return -1
		}
		return r
	}, s)
}
