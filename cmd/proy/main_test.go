package main

import (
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
			env.Setenv("GIT_AUTHOR_NAME", "t")
			env.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
			env.Setenv("GIT_COMMITTER_NAME", "t")
			env.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
			return nil
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			// jsonschema <status|doctor> <fichero>: valida contra schema/v1.
			"jsonschema": func(ts *testscript.TestScript, neg bool, args []string) {
				if len(args) != 2 {
					ts.Fatalf("uso: jsonschema <status|doctor> <fichero>")
				}
				kind := args[0]
				if kind != report.KindStatus && kind != report.KindDoctor {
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
