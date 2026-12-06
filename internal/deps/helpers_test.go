package deps_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/AdrianMP-02/proy/internal/deps"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// fakeRunner valida cada petición con la lista blanca real y la atiende con h.
type fakeRunner struct {
	mu    sync.Mutex
	calls []runner.Request
	h     func(runner.Request) (runner.Result, error)
}

func (f *fakeRunner) Run(_ context.Context, req runner.Request) (runner.Result, error) {
	if err := runner.Validate(req); err != nil {
		return runner.Result{}, err
	}
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	return f.h(req)
}

func (f *fakeRunner) callsTo(tool runner.Tool) []runner.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []runner.Request
	for _, c := range f.calls {
		if c.Tool == tool {
			out = append(out, c)
		}
	}
	return out
}

// scanCalls son las llamadas distintas de --version.
func (f *fakeRunner) scanCalls(tool runner.Tool) []runner.Request {
	var out []runner.Request
	for _, c := range f.callsTo(tool) {
		if len(c.Args) == 1 && c.Args[0] == "--version" {
			continue
		}
		out = append(out, c)
	}
	return out
}

func mkRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	return dir
}

func target(dir string) deps.Target { return deps.Target{Path: dir, Canonical: dir} }

func ok(stdout string, code int) (runner.Result, error) {
	return runner.Result{Stdout: []byte(stdout), ExitCode: code}, nil
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func joined(args []string) string { return strings.Join(args, " ") }

func osSymlink(oldname, newname string) error { return os.Symlink(oldname, newname) }
