package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/schematest"
)

func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){"proy": main})
}

func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "testdata/script",
		Setup: func(env *testscript.Env) error {
			env.Setenv("XDG_CONFIG_HOME", filepath.Join(env.WorkDir, "xdg"))
			env.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			// MINPATH: solo proy (el directorio de testscript) y git; sin gh.
			minPath, err := minimalPath(env)
			if err != nil {
				return err
			}
			env.Setenv("MINPATH", minPath)
			// UTILS: utilidades básicas de unix para las herramientas FALSAS (sh, cat...),
			// SIN npm, uv ni osv-scanner: un PATH sin osv-scanner es reproducible aunque
			// el equipo lo tenga instalado.
			utils, err := utilsDir(env)
			if err != nil {
				return err
			}
			env.Setenv("UTILS", utils)
			env.Setenv("GIT_AUTHOR_NAME", "t")
			env.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
			env.Setenv("GIT_COMMITTER_NAME", "t")
			env.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
			return nil
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			// jsonschema <status|doctor|config> <fichero>: valida contra schema/v1.
			"jsonschema": func(ts *testscript.TestScript, neg bool, args []string) {
				if len(args) != 2 {
					ts.Fatalf("uso: jsonschema <status|doctor|config> <fichero>")
				}
				kind := args[0]
				if kind != report.KindStatus && kind != report.KindDoctor && kind != report.KindConfig {
					ts.Fatalf("kind desconocido %q", kind)
				}
				err := schematest.Validate(kind, []byte(ts.ReadFile(args[1])))
				if neg && err == nil {
					ts.Fatalf("el JSON no debería validar")
				}
				if !neg && err != nil {
					ts.Fatalf("el JSON no valida contra el esquema: %v", err)
				}
			},
		},
	})
}

// minimalPath crea $WORK/gitonly/git (enlace al git real) y devuelve un PATH
// con el directorio de proy que prepara testscript y ese directorio: ahí gh
// no existe, ni siquiera el real del sistema.
func minimalPath(env *testscript.Env) (string, error) {
	var git string
	for _, d := range filepath.SplitList(env.Getenv("PATH")) {
		if p := filepath.Join(d, "git"); filepath.IsAbs(p) {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				git = p
				break
			}
		}
	}
	if git == "" {
		return "", errors.New("git no encontrado en PATH")
	}
	dir := filepath.Join(env.WorkDir, "gitonly")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // test
		return "", err
	}
	if err := os.Symlink(git, filepath.Join(dir, "git")); err != nil {
		return "", err
	}
	proyDir := filepath.SplitList(env.Getenv("PATH"))[0]
	return proyDir + string(os.PathListSeparator) + dir, nil
}

// utilsDir crea $WORK/utils con enlaces a las utilidades que usan los scripts
// de las herramientas falsas.
func utilsDir(env *testscript.Env) (string, error) {
	dir := filepath.Join(env.WorkDir, "utils")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // test
		return "", err
	}
	for _, name := range []string{"sh", "cat", "ls", "tr", "touch", "dirname", "grep", "sort", "find", "sleep", "head", "sed", "mkdir", "rm", "printf", "date", "env", "pwd", "basename"} {
		for _, d := range filepath.SplitList(env.Getenv("PATH")) {
			p := filepath.Join(d, name)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && filepath.IsAbs(p) {
				if err := os.Symlink(p, filepath.Join(dir, name)); err != nil {
					return "", err
				}
				break
			}
		}
	}
	return dir, nil
}
