package runner

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Fake es un Runner falso para los tests de capas superiores. Aplica la misma
// lista blanca que Real, así que ningún test puede generar comandos prohibidos.
type Fake struct {
	mu        sync.Mutex
	responses map[string]fakeResponse
	// Fallback atiende las llamadas sin respuesta registrada (opcional).
	Fallback func(Request) (Result, error)
	calls    []Request
}

type fakeResponse struct {
	res Result
	err error
}

// FakeKey es la clave de una llamada: herramienta y argumentos.
func FakeKey(tool Tool, args ...string) string {
	return string(tool) + " " + strings.Join(args, " ")
}

// On registra la respuesta para una llamada exacta.
func (f *Fake) On(res Result, err error, tool Tool, args ...string) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.responses == nil {
		f.responses = map[string]fakeResponse{}
	}
	f.responses[FakeKey(tool, args...)] = fakeResponse{res, err}
	return f
}

// Run valida, registra la llamada y devuelve la respuesta registrada.
func (f *Fake) Run(_ context.Context, req Request) (Result, error) {
	if err := Validate(req); err != nil {
		return Result{}, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, Request{Tool: req.Tool, Dir: req.Dir, Args: append([]string(nil), req.Args...)})
	resp, ok := f.responses[FakeKey(req.Tool, req.Args...)]
	fb := f.Fallback
	f.mu.Unlock()
	if ok {
		return resp.res, resp.err
	}
	if fb != nil {
		return fb(req)
	}
	return Result{}, fmt.Errorf("fake runner: unexpected call: %s", FakeKey(req.Tool, req.Args...))
}

// Calls devuelve una copia de las llamadas recibidas.
func (f *Fake) Calls() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.calls...)
}
