package gittest_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/runner/gittest"
)

// Snapshot debe ser estable sin cambios y sensible a cualquier escritura que
// la prueba de cero escrituras quiere detectar.
func TestSnapshotDetectsWrites(t *testing.T) {
	dir := gittest.NewRepo(t)
	base := gittest.Snapshot(t, dir)
	if gittest.Snapshot(t, dir) != base {
		t.Fatal("Snapshot no es estable sin cambios")
	}
	later := time.Now().Add(time.Hour)
	mutations := map[string]func(){
		"mtime de .git/HEAD": func() { _ = os.Chtimes(filepath.Join(dir, ".git", "HEAD"), later, later) },
		"nuevo fichero en .git": func() {
			gittest.Write(t, dir, ".git/proy-new", "x")
		},
		"contenido del árbol": func() { gittest.Write(t, dir, "a.txt", "otro\n") },
		"index": func() {
			gittest.Write(t, dir, "n.txt", "n\n")
			gittest.Git(t, dir, "add", "n.txt")
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			mutate()
			if gittest.Snapshot(t, dir) == base {
				t.Errorf("Snapshot no detecta: %s", name)
			}
		})
		// Restaurar un estado base nuevo para el siguiente caso.
		base = gittest.Snapshot(t, dir)
	}
}
