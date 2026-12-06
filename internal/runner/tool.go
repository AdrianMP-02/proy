// Package runner es el ÚNICO paquete de proy que importa os/exec (regla
// depguard). Aquí se implementan, una sola vez, los controles de ADR-0003 sobre
// procesos hijo: lista blanca de binarios, subcomandos y argumentos (T02, T21),
// entorno construido desde cero (T04), resolución única de binarios (T09),
// timeouts, kill del grupo de procesos y límites de salida (T11).
package runner

import (
	"context"
	"errors"
)

// Tool identifica un binario externo permitido.
type Tool string

// Binarios permitidos.
const (
	Git Tool = "git"
	GH  Tool = "gh"
	NPM Tool = "npm"
	UV  Tool = "uv"
	OSV Tool = "osv-scanner"
)

// AllTools lista todos los binarios que Resolve intenta localizar.
var AllTools = []Tool{Git, GH, NPM, UV, OSV}

// Errores del paquete.
var (
	// ErrNotAllowed: el comando no está en la lista blanca; no se ejecuta.
	ErrNotAllowed = errors.New("runner: command not allowed")
	// ErrToolMissing: el binario no se resolvió (no instalado o rechazado).
	ErrToolMissing = errors.New("runner: tool not available")
	// ErrUnsafeBinary: el binario resuelto es relativo, está en una raíz o repo
	// escaneado, o LookPath devolvió exec.ErrDot (T09).
	ErrUnsafeBinary = errors.New("runner: unsafe binary location")
	// ErrOutputLimit: el hijo superó el tope de salida y se abortó (T11).
	ErrOutputLimit = errors.New("runner: output_limit exceeded")
	// ErrUnsafeFilter: no se pudieron enumerar (y neutralizar) los drivers
	// filter.* del repo; fail-closed (ADR-0003 T02.2): no se ejecuta nada más.
	ErrUnsafeFilter = errors.New("runner: unsafe_filter_driver")
	// ErrTimeout: el hijo superó su timeout y se mató su grupo de procesos.
	ErrTimeout = errors.New("runner: timeout")
)

// Request describe un proceso hijo a ejecutar. No hay shell: Args es un array.
// Para git, Args NO incluye "--no-pager" (lo antepone el Runner).
type Request struct {
	Tool Tool
	Dir  string
	Args []string
	// Stage son los ficheros que Runner materializa en un directorio temporal
	// privado (0700, fuera de toda raíz escaneada) y en el que corre el hijo.
	// npm (ADR-0003 H1): package.json y package-lock.json copiados, nunca el repo; Dir
	// debe estar vacío. osv-scanner: los lockfiles, copiados a un temporal.
	Stage map[string][]byte
}

// Result es el resultado de un hijo que terminó por sí mismo. Un código de
// salida distinto de 0 NO es un error de Go: lo interpreta el llamador.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner ejecuta procesos hijo. La implementación real y la falsa validan con
// la misma lista blanca.
type Runner interface {
	Run(ctx context.Context, req Request) (Result, error)
}
