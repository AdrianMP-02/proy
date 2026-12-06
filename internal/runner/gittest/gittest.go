// Package gittest son utilidades de TEST para preparar repos temporales con git
// real y para fotografiar su estado (prueba de cero escrituras). Vive bajo
// internal/runner porque depguard solo permite os/exec ahí. Nunca se importa
// desde código de producción.
package gittest

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/runner"
)

// Git ejecuta git SIN endurecer, solo para preparar fixtures en directorios
// temporales. Devuelve stdout+stderr.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	return run(t, dir, nil, args...)
}

func run(t testing.TB, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	out, err := try(dir, extraEnv, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// TryGit es Git pero devuelve el error en vez de abortar (p. ej. un merge con
// conflictos sale con 1 a propósito).
func TryGit(dir string, args ...string) (string, error) { return try(dir, nil, args...) }

func try(dir string, extraEnv []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...) //nolint:gosec // fixtures de test
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e",
		"GIT_ALLOW_PROTOCOL=file")
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Sh ejecuta script con /bin/sh en dir (con el entorno de Git de fixtures) y
// devuelve stdout+stderr. Sirve para probar que un fix_hint, pegado en una
// shell, no ejecuta nada inesperado.
func Sh(t testing.TB, dir, script string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", script) //nolint:gosec // fixtures de test
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh -c %q: %v\n%s", script, err, out)
	}
	return string(out)
}

// Write escribe un fichero relativo a dir (crea los directorios).
func Write(t testing.TB, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
}

// NewRepo crea un repo con un commit (a.txt) en la rama main.
func NewRepo(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	Git(t, dir, "init", "-q", "-b", "main")
	Write(t, dir, "a.txt", "hola\n")
	Git(t, dir, "add", "-A")
	Git(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// Snapshot fotografía todo lo que una lectura no debe cambiar: la salida de
// `git status --porcelain=v2` (con GIT_OPTIONAL_LOCKS=0, que no escribe), el
// sha256 de .git/index, y tamaño, modo y mtime (ns) de cada entrada de .git y
// del árbol de trabajo, más el sha256 del contenido de los ficheros del árbol.
func Snapshot(t testing.TB, dir string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(run(t, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "status", "--porcelain=v2", "--branch"))
	if raw, err := os.ReadFile(filepath.Join(dir, ".git", "index")); err == nil { //nolint:gosec // test
		fmt.Fprintf(&b, "index %x\n", sha256.Sum256(raw))
	} else {
		b.WriteString("index absent\n")
	}
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		line := fmt.Sprintf("%s %v %d %d", rel, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		if fi.Mode().IsRegular() && !strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
			raw, err := os.ReadFile(p) //nolint:gosec // test
			if err != nil {
				return err
			}
			line += fmt.Sprintf(" %x", sha256.Sum256(raw))
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	b.WriteString(strings.Join(lines, "\n"))
	return b.String()
}

// Inconclusive: un control que no se puede ejecutar no debe pasar en silencio
// en CI (variable CI definida): ahí es un fallo; en local, un skip.
func Inconclusive(t testing.TB, msg string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatal(msg)
	}
	t.Skip(msg)
}

// RealRunner devuelve un runner.Real con el git del sistema y el timeout dado
// (0 = por defecto), con un HOME vacío para que la config global del usuario
// no influya.
func RealRunner(t testing.TB, timeout time.Duration, forbidden ...string) *runner.Real {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		Inconclusive(t, "git no disponible")
	}
	return runner.New(runner.Options{
		Binaries:       map[runner.Tool]string{runner.Git: path},
		Timeout:        timeout,
		ForbiddenRoots: forbidden,
		Environ: func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
		},
	})
}
