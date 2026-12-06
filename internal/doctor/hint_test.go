package doctor_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
)

// T13: valores con $(), ;, acento grave, comillas, espacio, salto de línea, "-x"
// o vacíos dan null; los válidos van entre comillas simples y tras "--".
func TestBranchDeleteHintTable(t *testing.T) {
	bad := []string{
		"x$(touch PWNED)", "a;b", "a`id`", "a'b", `a"b`, "a b", "a\nb", "-x", "--force", "", "a|b", "a&b", "a>b", "a*b", "a\\b", "a$b", "é", "a\tb", "a!b", "a#b", "a=b",
	}
	for _, b := range bad {
		if h := doctor.BranchDeleteHint(b); h != nil {
			t.Errorf("%q debería dar null, dio %q", b, *h)
		}
	}
	good := map[string]string{
		"feat/auth-0":                     "git branch -d -- 'feat/auth-0'",
		"release/1.2.3":                   "git branch -d -- 'release/1.2.3'",
		"dependabot/npm_and_yarn/x@1.0+b": "git branch -d -- 'dependabot/npm_and_yarn/x@1.0+b'",
	}
	for b, want := range good {
		h := doctor.BranchDeleteHint(b)
		if h == nil || *h != want {
			t.Errorf("%q: %v, quiero %q", b, h, want)
		}
	}
}

// Las pistas válidas son sintaxis de shell correcta y, ejecutadas en un repo
// temporal, borran la rama y no ejecutan nada más.
func TestValidHintsRunSafelyInShell(t *testing.T) {
	dir := gittest.NewRepo(t)
	for _, b := range []string{"feat/auth-0", "a.b", "x@1+2", "v1/rel-2"} {
		gittest.Git(t, dir, "branch", b)
		h := doctor.BranchDeleteHint(b)
		if h == nil {
			t.Fatalf("%q: null", b)
		}
		gittest.Sh(t, dir, "sh -n <<'EOF'\n"+*h+"\nEOF")
		gittest.Sh(t, dir, *h)
		if out := gittest.Git(t, dir, "branch", "--list", b); strings.TrimSpace(out) != "" {
			t.Errorf("%q no se borró: %q", b, out)
		}
	}
}

// Defensa en profundidad: aunque quote recibiera una comilla simple, el
// resultado seguiría siendo un único literal; se comprueba por el camino público
// con la lista blanca y, por separado, con un valor hostil en una shell.
func TestHostileBranchHintNeverExecutes(t *testing.T) {
	dir := gittest.NewRepo(t)
	for _, name := range []string{"x$(touch${IFS}PWNED)", "q'uote", "semi;touch;PWNED", "bt`touch,PWNED`"} {
		gittest.Git(t, dir, "update-ref", "refs/heads/"+name, "HEAD")
		if h := doctor.BranchDeleteHint(name); h != nil {
			gittest.Sh(t, dir, *h) // no debería llegar aquí
			t.Errorf("%q: se esperaba null", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
		t.Fatal("se ejecutó un comando inesperado")
	}
}

func TestSafeHintValue(t *testing.T) {
	if !doctor.SafeHintValue("a/b-c.d@e+f_g") || doctor.SafeHintValue("-a") || doctor.SafeHintValue("") || doctor.SafeHintValue("a b") {
		t.Error("lista blanca incorrecta")
	}
}
