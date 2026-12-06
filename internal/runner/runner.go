package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/AdrianMP-02/proy/internal/report"
)

// Valores por defecto de T11.
const (
	DefaultTimeout   = 60 * time.Second
	DefaultWaitDelay = 5 * time.Second
	MaxStdout        = 32 << 20
	// MaxStdoutGH es el tope de stdout de gh (una lista de PRs nunca debería acercarse).
	MaxStdoutGH = 8 << 20
	MaxStderr   = 64 << 10
	// StderrSnippet es el tope de stderr que se reenvía (T14).
	StderrSnippet = 4 << 10
)

// SafeStderr devuelve stderr saneado Y luego truncado a 4 KiB (T14, H4).
func (r Result) SafeStderr() string {
	return report.SanitizeTruncate(string(r.Stderr), StderrSnippet)
}

// Options configura Real.
type Options struct {
	// Binaries son las rutas absolutas ya resueltas (Resolve).
	Binaries map[Tool]string
	// Environ devuelve el entorno de proy; por defecto os.Environ.
	Environ func() []string
	// Timeout por hijo (0 = DefaultTimeout), WaitDelay (0 = DefaultWaitDelay).
	Timeout   time.Duration
	WaitDelay time.Duration
	// ForbiddenRoots: raíces y repos escaneados; se quitan del PATH de los hijos.
	ForbiddenRoots []string
	// Límites de salida (0 = por defecto).
	MaxStdout int64
	MaxStderr int64
}

// Real ejecuta procesos hijo con todos los controles de ADR-0003.
type Real struct {
	opts Options

	mu      sync.Mutex // protege solo el mapa, nunca una ejecución
	filters map[string]*filterEntry
}

// filterEntry serializa la enumeración por directorio sin bloquear el resto.
type filterEntry struct {
	mu    sync.Mutex
	done  bool
	pairs []ConfigPair
}

// New crea un Real.
func New(opts Options) *Real {
	if opts.Environ == nil {
		opts.Environ = os.Environ
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.WaitDelay <= 0 {
		opts.WaitDelay = DefaultWaitDelay
	}
	if opts.MaxStdout <= 0 {
		opts.MaxStdout = MaxStdout
	}
	if opts.MaxStderr <= 0 {
		opts.MaxStderr = MaxStderr
	}
	return &Real{opts: opts, filters: map[string]*filterEntry{}}
}

// Run valida, construye el entorno y ejecuta el hijo.
func (r *Real) Run(ctx context.Context, req Request) (Result, error) {
	if err := Validate(req); err != nil {
		return Result{}, err
	}
	var extra []ConfigPair
	if req.Tool == Git && req.Dir != "" {
		var err error
		if extra, err = r.filterOverrides(ctx, req.Dir); err != nil {
			return Result{}, err
		}
	}
	return r.exec(ctx, req, extra)
}

// falseCmd es absoluto y existe en todos los unix: /dev/null no es ejecutable,
// así que el shell falla con "permission denied" (el filtro no obligatorio
// cae al contenido sin filtrar) y no depende de PATH ni de /bin/false, que no
// existe en macOS (coherente con gpg.*). Un `false` plantado en el repo no puede
// secuestrarlo.
const falseCmd = "/dev/null"

// filterRegexp enumera los drivers filter.* del repo (T02.2).
const filterRegexp = `^filter\..*\.(clean|smudge|process)$`

// filterOverrides enumera con una lectura segura los drivers filter.* de
// ámbito local o worktree y devuelve las claves que los neutralizan.
func (r *Real) filterOverrides(ctx context.Context, dir string) ([]ConfigPair, error) {
	r.mu.Lock()
	e, ok := r.filters[dir]
	if !ok {
		e = &filterEntry{}
		r.filters[dir] = e
	}
	r.mu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.done {
		return e.pairs, nil
	}
	res, err := r.exec(ctx, Request{Tool: Git, Dir: dir, Args: []string{"config", "--show-scope", "--get-regexp", "-z", filterRegexp}}, nil)
	if err != nil {
		// Cancelación del llamador, timeout y límite de salida conservan su error.
		if errors.Is(err, ErrTimeout) || errors.Is(err, ErrOutputLimit) || ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: enumerating filter drivers: %w", ErrUnsafeFilter, err)
	}
	if res.ExitCode != 0 && res.ExitCode != 1 { // 1 = sin coincidencias
		return nil, &FilterEnumError{ExitCode: res.ExitCode, Stderr: res.SafeStderr()}
	}
	e.pairs, e.done = FilterOverridesFromConfig(res.Stdout), true
	return e.pairs, nil
}

// FilterEnumError es el fallo de la enumeración de drivers (git config salió
// con error, p. ej. propietario dudoso). Equivale a ErrUnsafeFilter.
type FilterEnumError struct {
	ExitCode int
	Stderr   string // ya saneado y truncado
}

func (e *FilterEnumError) Error() string {
	return fmt.Sprintf("%s: enumerating filter drivers: git exited %d: %s", ErrUnsafeFilter, e.ExitCode, e.Stderr)
}

// Unwrap hace que errors.Is(err, ErrUnsafeFilter) sea cierto.
func (e *FilterEnumError) Unwrap() error { return ErrUnsafeFilter }

// FilterOverridesFromConfig interpreta la salida de
// `git config --show-scope --get-regexp -z` y devuelve, para cada driver de
// ámbito local o worktree, las claves que lo desactivan.
func FilterOverridesFromConfig(out []byte) []ConfigPair {
	var pairs []ConfigPair
	seen := map[string]bool{}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		scope, entry := fields[i], fields[i+1]
		if scope != "local" && scope != "worktree" {
			continue // global/system son del usuario: de confianza
		}
		key, _, _ := strings.Cut(entry, "\n")
		name, ok := strings.CutPrefix(key, "filter.")
		if !ok {
			continue
		}
		dot := strings.LastIndex(name, ".")
		if dot <= 0 {
			continue
		}
		name = name[:dot]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, v := range []string{"clean", "smudge", "process", "required"} {
			val := falseCmd
			if v == "required" { // booleano
				val = "false"
			}
			pairs = append(pairs, ConfigPair{"filter." + name + "." + v, val})
		}
	}
	return pairs
}

// limitWriter acumula hasta max bytes; al superarlos marca el exceso y cancela.
type limitWriter struct {
	buf      bytes.Buffer
	max      int64
	exceeded bool
	cancel   context.CancelFunc
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.exceeded {
		return 0, ErrOutputLimit
	}
	if int64(w.buf.Len())+int64(len(p)) > w.max {
		w.exceeded = true
		w.cancel()
		return 0, ErrOutputLimit
	}
	return w.buf.Write(p)
}

func (r *Real) exec(parent context.Context, req Request, extra []ConfigPair) (Result, error) {
	bin, ok := r.opts.Binaries[req.Tool]
	if !ok || bin == "" {
		return Result{}, fmt.Errorf("%w: %s", ErrToolMissing, req.Tool)
	}
	args := req.Args
	if req.Tool == Git {
		args = append([]string{"--no-pager"}, args...)
	}
	ctx, cancel := context.WithTimeout(parent, r.opts.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // binario resuelto por Resolve y args validados por la lista blanca
	cmd.Dir = req.Dir
	if req.Tool == GH {
		// T03: gh nunca corre dentro de un repo: directorio neutral 0700 por ejecución.
		neutral, err := os.MkdirTemp("", "proy-gh-")
		if err != nil {
			return Result{}, fmt.Errorf("creating neutral directory: %w", err)
		}
		defer func() { _ = os.RemoveAll(neutral) }()
		cmd.Dir = neutral
	}
	cmd.Env = BuildEnv(req.Tool, r.opts.Environ(), extra, r.opts.ForbiddenRoots)
	cmd.WaitDelay = r.opts.WaitDelay
	configureProc(cmd)
	maxOut := r.opts.MaxStdout
	if req.Tool == GH {
		maxOut = min(maxOut, MaxStdoutGH)
	}
	stdout := &limitWriter{max: maxOut, cancel: cancel}
	stderr := &limitWriter{max: r.opts.MaxStderr, cancel: cancel}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	err := cmd.Run()
	res := Result{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(), ExitCode: -1}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	switch {
	case stdout.exceeded || stderr.exceeded:
		return res, ErrOutputLimit
	case parent.Err() != nil:
		return res, parent.Err()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return res, fmt.Errorf("%w after %s", ErrTimeout, r.opts.Timeout)
	}
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return res, err
	}
	return res, nil
}
