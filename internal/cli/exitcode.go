// Package cli cablea cobra con config, discover, runner y report.
package cli

// Códigos de salida (ADR-0002 §5).
const (
	ExitOK       = 0 // todo procesado; en doctor, sin findings >= --fail-on
	ExitFindings = 1 // doctor: findings con severidad >= --fail-on
	ExitUsage    = 2 // error de uso o de configuración
	ExitPartial  = 3 // algún repo o check terminó en error, pero hay salida válida
	ExitTotal    = 4 // fallo total: ningún repo procesado

	// ExitInterrupted es la convención de shell para SIGINT/SIGTERM/SIGHUP (128+2).
	ExitInterrupted = 130
)

// priority: mayor valor = gana. 2 > 4 > 3 > 1 > 0.
var priority = map[int]int{ExitOK: 0, ExitFindings: 1, ExitPartial: 2, ExitTotal: 3, ExitUsage: 4}

// Combine devuelve el código de mayor prioridad entre los dados.
func Combine(codes ...int) int {
	best := ExitOK
	for _, c := range codes {
		if priority[c] > priority[best] {
			best = c
		}
	}
	return best
}
