package pathglob_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AdrianMP-02/proy/internal/pathglob"
)

func TestCanonical(t *testing.T) {
	real, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.MkdirAll(filepath.Join(real, "a", "b"), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		link + "/a/b":            real + "/a/b",
		link + "/a/**":           real + "/a/**",
		link + "/nope/x":         real + "/nope/x", // prefijo inexistente: ancestro existente
		link + "/a/*/c":          real + "/a/*/c",
		"**/node_modules":        "**/node_modules",
		"rel/dir":                "rel/dir",
		"/no/existe/en/absoluto": "/no/existe/en/absoluto",
		"/**/x":                  "/**/x",
		"/no/existe/b/":          "/no/existe/b",
		real + "/a/b/":           real + "/a/b",
		real + "/a/nope/":        real + "/a/nope",
	}
	for in, want := range cases {
		if got := pathglob.Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, quiero %q", in, got, want)
		}
	}
}
