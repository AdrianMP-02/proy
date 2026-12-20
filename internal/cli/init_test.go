package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/cli"
	"github.com/AdrianMP-02/proy/internal/config"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// strictHarness es un harness donde cualquier intento de resolver binarios o
// lanzar un proceso (incluido `git version`) falla el test: init y config show
// no ejecutan nada (ADR-0006 §1.3). Devuelve el Fake para comprobar Calls.
func strictHarness(t *testing.T) (*harness, *runner.Fake) {
	t.Helper()
	h := newHarness(t, goodGit)
	fake := &runner.Fake{} // sin respuestas: toda llamada devuelve error
	h.app.Resolve = func(runner.ResolveOptions) runner.Resolved {
		t.Error("Resolve llamado: init y config show no resuelven binarios (T09)")
		return runner.Resolved{Paths: map[runner.Tool]string{}, Problems: map[runner.Tool]error{}}
	}
	h.app.NewRunner = func(runner.Resolved, time.Duration, []string) runner.Runner {
		t.Error("NewRunner llamado: init y config show no lanzan procesos")
		return fake
	}
	return h, fake
}

func TestInitPrintsTemplateToStdout(t *testing.T) {
	h, fake := strictHarness(t)
	if code := h.run("init"); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	if h.stdout.String() != config.Template {
		t.Errorf("stdout no es la plantilla:\n%s", h.stdout)
	}
	if h.stderr.Len() != 0 {
		t.Errorf("stderr no vacío: %q", h.stderr)
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("init lanzó procesos: %v", fake.Calls())
	}
}

// La salida de init se acepta como configuración con el cargador real.
func TestInitOutputIsAcceptedAsConfig(t *testing.T) {
	h, _ := strictHarness(t)
	if code := h.run("init"); code != cli.ExitOK {
		t.Fatalf("exit %d", code)
	}
	h2 := newHarness(t, goodGit)
	h2.writeConfig(t, h.stdout.String())
	if code := h2.run("status", "--root", h2.cwd); code != cli.ExitOK {
		t.Fatalf("la plantilla impresa no se acepta: exit %d: %s", code, h2.stderr)
	}
	if strings.Contains(h2.stderr.String(), "no configuration found") {
		t.Errorf("la plantilla no se cargó como configuración: %q", h2.stderr)
	}
}

func TestInitRejectsFlagsAndArguments(t *testing.T) {
	cases := map[string][]string{
		"--json":        {"init", "--json"},
		"--config":      {"init", "--config", "x.toml"},
		"--root":        {"init", "--root", "x"},
		"--repo":        {"init", "--repo", "x"},
		"--offline":     {"init", "--offline"},
		"--trust-repos": {"init", "--trust-repos"},
		"positional":    {"init", "foo"},
		"unknown flag":  {"init", "--write"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			h, fake := strictHarness(t)
			if code := h.run(args...); code != cli.ExitUsage {
				t.Fatalf("exit %d, quiero 2 (stderr %q)", code, h.stderr)
			}
			if h.stdout.Len() != 0 {
				t.Errorf("stdout no vacío: %q", h.stdout)
			}
			if h.stderr.Len() == 0 {
				t.Error("sin mensaje de error en stderr")
			}
			if len(fake.Calls()) != 0 {
				t.Errorf("procesos: %v", fake.Calls())
			}
		})
	}
}

// A1: la pista es una sola línea fija, sin ruta, igual byte a byte.
const wantHint = "hint: run \"proy init\" to print a starter config\n"

func hintLines(stderr string) []string {
	var out []string
	for _, l := range strings.SplitAfter(stderr, "\n") {
		if strings.HasPrefix(l, "hint:") {
			out = append(out, l)
		}
	}
	return out
}

func TestHintWhenNoConfiguration(t *testing.T) {
	if cli.HintInit+"\n" != wantHint {
		t.Fatalf("HintInit = %q", cli.HintInit)
	}
	for _, cmd := range [][]string{{"status"}, {"doctor", "--offline"}, {"status", "--json"}, {"doctor", "--json", "--offline"}} {
		t.Run(strings.Join(cmd, " "), func(t *testing.T) {
			h := newHarness(t, goodGit)
			xdg := filepath.Join(filepath.Dir(h.cwd), "xdg-value")
			h.env["XDG_CONFIG_HOME"] = xdg
			if code := h.run(cmd...); code != cli.ExitOK {
				t.Fatalf("exit %d: %s", code, h.stderr)
			}
			lines := hintLines(h.stderr.String())
			if len(lines) != 1 || lines[0] != wantHint {
				t.Fatalf("pista = %q en stderr %q", lines, h.stderr)
			}
			if !strings.Contains(h.stderr.String(), "no configuration found") {
				t.Errorf("falta el aviso de escaneo: %q", h.stderr)
			}
			// Sin ruta: ni «/», ni «~», ni el valor de XDG_CONFIG_HOME o del HOME.
			for _, bad := range []string{"/", "~", xdg, h.home} {
				if strings.Contains(lines[0], bad) {
					t.Errorf("la pista contiene %q", bad)
				}
			}
			// La pista va justo después del aviso (stderr), y stdout sigue limpio.
			if strings.Contains(h.stdout.String(), "hint:") {
				t.Error("pista en stdout")
			}
		})
	}
}

// Con configuración (o raíces explícitas) no hay aviso ni pista.
func TestNoHintWithConfigOrExplicitRoot(t *testing.T) {
	h := newHarness(t, goodGit)
	h.run("status", "--root", h.cwd)
	if len(hintLines(h.stderr.String())) != 0 {
		t.Errorf("pista con --root: %q", h.stderr)
	}
	h = newHarness(t, goodGit)
	h.writeConfig(t, "config_version = 1\n")
	h.run("status")
	if len(hintLines(h.stderr.String())) != 0 {
		t.Errorf("pista con configuración: %q", h.stderr)
	}
	if !strings.Contains(h.stderr.String(), "no roots or repos configured") {
		t.Errorf("aviso: %q", h.stderr)
	}
}
