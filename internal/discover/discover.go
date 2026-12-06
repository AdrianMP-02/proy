// Package discover localiza repos git bajo las raíces configuradas: sin seguir
// symlinks, sin abrir FIFOs ni dispositivos, sin descender dentro de un repo y
// con `.git` como fichero validado según ADR-0003 T10.
package discover

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/AdrianMP-02/proy/internal/pathglob"
	"github.com/AdrianMP-02/proy/internal/report"
)

// MaxRepos es el tope de repos por ejecución (T11).
const MaxRepos = 500

// ErrTooManyRepos se devuelve al superar el tope (código de salida 2).
var ErrTooManyRepos = fmt.Errorf("more than %d repositories found; narrow the scan roots or use exclude", MaxRepos)

// Códigos de error por repo.
const (
	CodeUnsafeGitdir  = "unsafe_gitdir"
	CodeInvalidGitdir = "invalid_gitdir"
)

// Options configura Find. Las rutas deben ser absolutas.
type Options struct {
	Roots    []string
	Repos    []string
	MaxDepth int
	// Exclude: globs contra la ruta relativa a la raíz (o absoluta si el
	// patrón es absoluto). Ignore: globs contra la ruta absoluta canónica.
	Exclude []string
	Ignore  []string
}

// Repo es un repo encontrado. Un repo con Errors no vacío no debe analizarse.
type Repo struct {
	Path   string // ruta canónica (symlinks resueltos)
	Name   string
	Errors []report.RepoError
}

// Result es la lista ordenada y deduplicada de repos más avisos no fatales.
type Result struct {
	Repos    []Repo
	Warnings []string
}

type finder struct {
	opts  Options
	seen  map[string]bool
	out   []Repo
	warns []string
}

// Find recorre raíces y repos sueltos.
func Find(opts Options) (Result, error) {
	// Los globs absolutos casan contra rutas canónicas: se resuelve el prefijo
	// literal de cada uno (symlinks en la ruta configurada).
	opts.Ignore = canonGlobs(opts.Ignore)
	opts.Exclude = canonGlobs(opts.Exclude)
	f := &finder{opts: opts, seen: map[string]bool{}}
	for _, root := range opts.Roots {
		real, err := canonicalDir(root)
		if err != nil {
			f.warns = append(f.warns, fmt.Sprintf("scan root %q skipped: %v", filepath.Base(root), unwrap(err)))
			continue
		}
		if err := f.walk(real, real, 0); err != nil {
			return Result{}, err
		}
	}
	for _, r := range opts.Repos {
		real, err := canonicalDir(r)
		if err != nil {
			f.warns = append(f.warns, fmt.Sprintf("repo %q skipped: %v", filepath.Base(r), unwrap(err)))
			continue
		}
		found, err := f.visit(real)
		if err != nil {
			return Result{}, err
		}
		if !found {
			f.warns = append(f.warns, fmt.Sprintf("repo %q skipped: not a git repository", filepath.Base(r)))
		}
	}
	sort.Slice(f.out, func(i, j int) bool { return f.out[i].Path < f.out[j].Path })
	return Result{Repos: f.out, Warnings: f.warns}, nil
}

func canonGlobs(in []string) []string {
	out := make([]string, len(in))
	for i, g := range in {
		out[i] = pathglob.Canonical(g)
	}
	return out
}

func unwrap(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func canonicalDir(p string) (string, error) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", errors.New("not a directory")
	}
	return real, nil
}

func match(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := doublestar.Match(p, filepath.ToSlash(name)); ok {
			return true
		}
	}
	return false
}

func (f *finder) walk(root, dir string, depth int) error {
	if dir != root {
		rel, _ := filepath.Rel(root, dir)
		if match(f.opts.Exclude, rel) || match(f.opts.Exclude, dir) || match(f.opts.Ignore, dir) {
			return nil
		}
	}
	found, err := f.visit(dir)
	if err != nil || found || depth >= f.opts.MaxDepth {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		f.warns = append(f.warns, fmt.Sprintf("cannot read %q: %v", filepath.Base(dir), unwrap(err)))
		return nil
	}
	for _, e := range entries {
		// Solo directorios reales: ni symlinks, ni FIFOs, ni dispositivos.
		if !e.IsDir() || e.Name() == ".git" {
			continue
		}
		if err := f.walk(root, filepath.Join(dir, e.Name()), depth+1); err != nil {
			return err
		}
	}
	return nil
}

// visit registra dir si contiene `.git`. Devuelve true si es un repo (aunque
// tenga errores): no se desciende dentro.
func (f *finder) visit(dir string) (bool, error) {
	fi, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil {
		return false, nil //nolint:nilerr // sin .git: no es un repo
	}
	if match(f.opts.Ignore, dir) {
		return true, nil
	}
	if f.seen[dir] {
		return true, nil
	}
	f.seen[dir] = true
	if len(f.out) >= MaxRepos {
		return true, ErrTooManyRepos
	}
	repo := Repo{Path: dir, Name: filepath.Base(dir), Errors: []report.RepoError{}}
	switch {
	case fi.IsDir():
		if !hasGitDirLayout(filepath.Join(dir, ".git"), true) {
			repo.Errors = append(repo.Errors, report.RepoError{Code: CodeInvalidGitdir, Message: ".git is not a valid git directory"})
		}
	case fi.Mode().IsRegular():
		if err := validateGitFile(dir); err != nil {
			repo.Errors = append(repo.Errors, report.RepoError{Code: CodeUnsafeGitdir, Message: err.Error()})
		}
	default: // symlink, FIFO, dispositivo...
		repo.Errors = append(repo.Errors, report.RepoError{Code: CodeUnsafeGitdir, Message: ".git is not a regular file or directory"})
	}
	f.out = append(f.out, repo)
	return true, nil
}

// hasGitDirLayout comprueba la estructura mínima de un directorio git: HEAD
// (fichero regular) y, si full, también objects/ y refs/. Un `.git` vacío o
// inventado no se acepta.
func hasGitDirLayout(dir string, full bool) bool {
	fi, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	if !full {
		return true
	}
	for _, sub := range []string{"objects", "refs"} {
		fi, err := os.Lstat(filepath.Join(dir, sub))
		if err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

func readSmall(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() { // nunca abrir FIFOs ni dispositivos
		return "", errors.New("not a regular file")
	}
	fh, err := os.Open(path) //nolint:gosec // fichero regular verificado con Lstat
	if err != nil {
		return "", err
	}
	defer func() { _ = fh.Close() }()
	b, err := io.ReadAll(io.LimitReader(fh, 4096))
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimRight(line, "\r"), nil
}

// validateGitFile aplica ADR-0003 T10 a un `.git` que es un fichero: se acepta
// si `gitdir:` resuelve bajo el propio repo, o si es un worktree legítimo
// (<X>/.git/worktrees/<n> cuyo commondir resuelve a <X>/.git).
func validateGitFile(repoDir string) error {
	errUnsafe := errors.New(".git file points outside the repository and is not a valid worktree")
	line, err := readSmall(filepath.Join(repoDir, ".git"))
	if err != nil {
		return errors.New(".git file is unreadable")
	}
	target, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return errors.New(".git file has no gitdir line")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return errUnsafe
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(repoDir, target)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return errUnsafe
	}
	repoReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return errUnsafe
	}
	if within(resolved, repoReal) {
		if !hasGitDirLayout(resolved, true) {
			return errors.New(".git file points to something that is not a git directory")
		}
		return nil
	}
	// Worktree legítimo.
	worktrees := filepath.Dir(resolved)
	commonGit := filepath.Dir(worktrees)
	if filepath.Base(worktrees) != "worktrees" || filepath.Base(commonGit) != ".git" {
		return errUnsafe
	}
	common, err := readSmall(filepath.Join(resolved, "commondir"))
	if err != nil || common == "" {
		return errUnsafe
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(resolved, common)
	}
	commonReal, err1 := filepath.EvalSymlinks(common)
	wantReal, err2 := filepath.EvalSymlinks(commonGit)
	if err1 != nil || err2 != nil || commonReal != wantReal {
		return errUnsafe
	}
	if !hasGitDirLayout(resolved, false) || !hasGitDirLayout(commonReal, true) {
		return errors.New("worktree administrative directory is not valid")
	}
	// El worktree debe apuntar de vuelta a este repo (<repo>/.git).
	back, err := readSmall(filepath.Join(resolved, "gitdir"))
	if err != nil || back == "" {
		return errUnsafe
	}
	if !filepath.IsAbs(back) {
		back = filepath.Join(resolved, back)
	}
	backReal, err := filepath.EvalSymlinks(back)
	if err != nil || backReal != filepath.Join(repoReal, ".git") {
		return errors.New("worktree does not point back to this repository")
	}
	return nil
}

func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}
