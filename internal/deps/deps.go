// Package deps implementa las comprobaciones de dependencias de `proy doctor`
// (hito 5): deps.outdated (npm y Python) y deps.vulnerable (osv-scanner sobre
// lockfiles). Fase 1: PHASE1_ECOSYSTEMS = npm + Python (ADR-0001); Maven,
// Gradle, pub y Rust llegan en la 1.1, y para vulnerables solo a través de los
// lockfiles que lee osv-scanner.
//
// Todo es de solo lectura y NUNCA instala ni sincroniza nada: ni npm install/ci,
// ni uv sync, ni pip install. Cada proceso hijo pasa por runner.Runner (lista
// blanca, entorno por lista blanca, timeout, límites). Los controles de
// ADR-0003 que viven aquí:
//
//   - H1 (STRIDE §7): npm outdated corre en una copia de package.json y del
//     lockfile en un directorio temporal, nunca en el repo.
//   - T05/T06: el outdated de Python solo corre en repos de confianza y con .venv.
//   - §C: osv-scanner con lockfiles explícitos, --config vacío propio y
//     visibilidad del repo; un error nunca se da por «sin vulnerabilidades».
package deps

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// Estados (los mismos valores que checks_run[].status).
const (
	StatusRan     = "ran"
	StatusSkipped = "skipped"
	StatusError   = "error"
)

// Valores de [deps].osv (ADR-0003 §C.1).
const (
	OSVAuto    = "auto"
	OSVOnline  = "online"
	OSVOffline = "offline"
	OSVOff     = "off"
)

// Visibility es la visibilidad de un repo a efectos de consultar api.osv.dev.
type Visibility int

// Valores de Visibility.
const (
	// VisUnknown: privado, no GitHub, sin gh o sin poder determinarlo. Se trata como privado.
	VisUnknown Visibility = iota
	VisPublic
	// VisNoRemote: el repo no tiene ningún remoto configurado.
	VisNoRemote
	VisPrivate
)

// Finding es un hallazgo; doctor le añade id, repo y fix_hint.
type Finding struct {
	Subject  string
	Severity string
	Message  string
	Evidence map[string]any
}

// Result es el resultado de una comprobación sobre un repo y un ecosistema.
type Result struct {
	Status   string
	Reason   string
	Findings []Finding
	// Notes avisan de lo que un check que SÍ se ejecutó no ha evaluado (workspaces,
	// especificaciones que no son de registro...); doctor los añade al reason de
	// checks_run. Nunca se descarta nada en silencio. Textos fijos, sin cifras.
	Notes []string
}

// Target es un repo a comprobar.
type Target struct {
	// Path es la ruta tal como la muestra status; Canonical, la real (symlinks resueltos).
	Path      string
	Canonical string
	Remote    *report.Remote
}

// Options configura el motor.
type Options struct {
	Runner runner.Runner
	// Trusted indica si el repo es de confianza para el outdated de Python
	// (trusted_repos o --trust-repos); nil = ninguno.
	Trusted func(repo string) bool
	// OSV es [deps].osv: auto | online | offline | off ("" = auto).
	OSV string
	// OSVAllowPrivate indica si [deps].osv_allow_private cubre el repo.
	OSVAllowPrivate func(repo string) bool
	// Visibility resuelve la visibilidad del repo (solo se llama si hace falta).
	Visibility func(ctx context.Context, t Target) Visibility
	// Concurrency acota los repos en paralelo (0 = 4, máximo 8).
	Concurrency int
}

// Engine ejecuta las comprobaciones.
type Engine struct {
	opts Options

	osvOnce    sync.Once
	osvVersion string
	osvSkip    string // motivo si osv-scanner no está disponible o es antiguo
}

// New crea un motor.
func New(opts Options) *Engine {
	if opts.OSV == "" {
		opts.OSV = OSVAuto
	}
	if opts.Concurrency <= 0 || opts.Concurrency > 8 {
		opts.Concurrency = 4
	}
	return &Engine{opts: opts}
}

// forEach ejecuta fn(i) para i en [0,n) con concurrencia acotada.
func (e *Engine) forEach(ctx context.Context, n int, fn func(i int)) {
	idx := make(chan int)
	var wg sync.WaitGroup
	for range min(e.opts.Concurrency, max(n, 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idx {
				if ctx.Err() == nil {
					fn(i)
				}
			}
		}()
	}
	for i := 0; i < n; i++ {
		idx <- i
	}
	close(idx)
	wg.Wait()
}

// ---- lectura segura de ficheros del repo ----

type fileKind int

const (
	kindAbsent fileKind = iota
	kindRegular
	kindUnsafe // symlink, directorio, dispositivo...
)

// maxManifest es el tope de lectura de package.json y package-lock.json.
const maxManifest = runner.MaxNPMStage / 2

// repoFS abre el repo con os.Root: ningún symlink puede sacar la lectura del repo.
type repoFS struct{ root *os.Root }

func openRepo(dir string) (*repoFS, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &repoFS{root: r}, nil
}

func (f *repoFS) close() { _ = f.root.Close() }

// kind clasifica name sin seguir symlinks.
func (f *repoFS) kind(name string) fileKind {
	fi, err := f.root.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return kindAbsent
	case err != nil:
		return kindUnsafe
	case fi.Mode().IsRegular():
		return kindRegular
	}
	return kindUnsafe
}

// lstat devuelve el modo de name sin seguir symlinks.
func (f *repoFS) lstat(name string) (os.FileMode, bool) {
	fi, err := f.root.Lstat(name)
	if err != nil {
		return 0, false
	}
	return fi.Mode(), true
}

// read abre name con O_NONBLOCK (una FIFO puesta tras la comprobación no
// bloquea), exige con fstat sobre el descriptor ABIERTO que es un fichero
// regular y lo lee con un límite (más de max bytes = error).
// errTooLarge: el fichero supera el tope pedido a read.
var errTooLarge = errors.New("file too large")

func (f *repoFS) read(name string, max int64) ([]byte, error) {
	fh, err := f.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	fi, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(fh, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errTooLarge
	}
	return b, nil
}

func canonical(t Target) string {
	if t.Canonical != "" {
		return t.Canonical
	}
	if real, err := filepath.EvalSymlinks(t.Path); err == nil {
		return real
	}
	return t.Path
}

func skipped(reason string) Result { return Result{Status: StatusSkipped, Reason: reason} }
func failed(reason string) Result  { return Result{Status: StatusError, Reason: reason} }
