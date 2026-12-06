package discover_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/AdrianMP-02/proy/internal/discover"
)

// mk crea directorios bajo root. Un rel que termina en ".git" crea un
// directorio git con estructura mínima válida (HEAD, objects/, refs/).
func mk(t *testing.T, root string, rel ...string) {
	t.Helper()
	if len(rel) == 0 {
		t.Fatal("mk sin rutas relativas: no crearía nada")
	}
	for _, r := range rel {
		if r == "" {
			t.Fatal("mk con ruta vacía")
		}
		p := filepath.Join(root, r)
		if filepath.Base(p) == ".git" {
			gitLayout(t, p)
			continue
		}
		if err := os.MkdirAll(p, 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
}

// mkabs crea un directorio de ruta absoluta.
func mkabs(t *testing.T, path string) {
	t.Helper()
	if !filepath.IsAbs(path) {
		t.Fatalf("mkabs necesita ruta absoluta: %q", path)
	}
	if err := os.MkdirAll(path, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
}

func gitLayout(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
}

func canon(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func names(r discover.Result) []string {
	var out []string
	for _, x := range r.Repos {
		out = append(out, x.Name)
	}
	return out
}

func TestFindDepthExcludeIgnore(t *testing.T) {
	root := canon(t, t.TempDir())
	mk(t, root, "a/.git", "b/c/.git", "b/c/d/.git" /* dentro de un repo: no se ve */, "x/y/z/w/.git", // profundidad 4
		"node_modules/pkg/.git", "b/node_modules/.git", "arch/old/.git", ".git")
	mk(t, root, "a/sub/.git") // dentro del repo a
	res, err := discover.Find(discover.Options{
		Roots: []string{root}, MaxDepth: 3, Exclude: []string{"**/node_modules"}, Ignore: []string{root + "/arch/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// La raíz tiene .git: es un repo y no se desciende.
	if got := names(res); len(got) != 1 || got[0] != filepath.Base(root) {
		t.Fatalf("raíz con .git: %v", got)
	}

	root = canon(t, t.TempDir())
	mk(t, root, "a/.git", "b/c/.git", "b/c/d/.git", "x/y/z/w/.git", "x/y/z/.git",
		"node_modules/pkg/.git", "b/node_modules/.git", "arch/old/.git")
	res, err = discover.Find(discover.Options{
		Roots: []string{root}, MaxDepth: 3, Exclude: []string{"**/node_modules"}, Ignore: []string{root + "/arch/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rels []string
	for _, r := range res.Repos {
		rel, _ := filepath.Rel(root, r.Path)
		rels = append(rels, rel)
		if len(r.Errors) != 0 {
			t.Errorf("%s con errores: %v", rel, r.Errors)
		}
	}
	want := []string{"a", "b/c", "x/y/z"}
	if strings.Join(rels, ",") != strings.Join(want, ",") {
		t.Errorf("repos = %v, quiero %v (ordenados)", rels, want)
	}

	// max_depth = 1: solo hijos directos.
	res, _ = discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 1})
	if got := names(res); len(got) != 1 || got[0] != "a" {
		t.Errorf("depth 1: %v", got)
	}
	// max_depth = 0: solo la raíz (que no es repo).
	res, _ = discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 0})
	if len(res.Repos) != 0 {
		t.Errorf("depth 0: %v", names(res))
	}
}

func TestFindDedupAndExplicitRepos(t *testing.T) {
	root := canon(t, t.TempDir())
	mk(t, root, "a/.git", "plain")
	other := canon(t, t.TempDir())
	mk(t, other, "r/.git")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "a"), link); err != nil {
		t.Fatal(err)
	}
	res, err := discover.Find(discover.Options{
		Roots: []string{root, root}, MaxDepth: 2,
		Repos: []string{filepath.Join(root, "a"), link, filepath.Join(other, "r"), filepath.Join(root, "plain"), "/no/existe"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); len(got) != 2 || got[0] != "a" || got[1] != "r" {
		t.Errorf("repos: %v", got)
	}
	if res.Repos[0].Path != filepath.Join(root, "a") {
		t.Errorf("ruta no canónica: %s", res.Repos[0].Path)
	}
	if len(res.Warnings) != 2 {
		t.Errorf("avisos: %v", res.Warnings)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, root) || strings.Contains(w, "/no/") {
			t.Errorf("el aviso incluye rutas absolutas: %s", w)
		}
	}
}

func TestNoSymlinksFollowedNoSpecialFiles(t *testing.T) {
	root := canon(t, t.TempDir())
	outside := canon(t, t.TempDir())
	mk(t, outside, "evil/.git")
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	mk(t, root, "real/.git")
	// .git que es un symlink (a un directorio externo) o un FIFO: error, sin abrirlo.
	mk(t, root, "symgit", "fifogit")
	if err := os.Symlink(filepath.Join(outside, "evil", ".git"), filepath.Join(root, "symgit", ".git")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifogit", ".git"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 3})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, r := range res.Repos {
		got[r.Name] = len(r.Errors)
	}
	if _, ok := got["evil"]; ok {
		t.Error("se siguió un symlink")
	}
	if got["real"] != 0 || got["symgit"] != 1 || got["fifogit"] != 1 || len(got) != 3 {
		t.Errorf("repos: %v", got)
	}
}

func TestRootSymlinkIsResolved(t *testing.T) {
	real := canon(t, t.TempDir())
	mk(t, real, "a/.git")
	link := filepath.Join(t.TempDir(), "l")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	res, err := discover.Find(discover.Options{Roots: []string{link}, MaxDepth: 2})
	if err != nil || len(res.Repos) != 1 || res.Repos[0].Path != filepath.Join(real, "a") {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestMissingRootAndFileRoot(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	write(t, f, "x")
	res, err := discover.Find(discover.Options{Roots: []string{"/no/existe", f}, MaxDepth: 2})
	if err != nil || len(res.Repos) != 0 || len(res.Warnings) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestTooManyRepos(t *testing.T) {
	root := canon(t, t.TempDir())
	for i := 0; i < discover.MaxRepos+1; i++ {
		mk(t, root, filepath.Join("r"+strings.Repeat("0", 3)+itoa(i), ".git"))
	}
	if _, err := discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 1}); !errors.Is(err, discover.ErrTooManyRepos) {
		t.Fatalf("esperaba ErrTooManyRepos: %v", err)
	}
	// Exactamente 500: permitido.
	root = canon(t, t.TempDir())
	for i := 0; i < discover.MaxRepos; i++ {
		mk(t, root, filepath.Join("r"+itoa(i), ".git"))
	}
	res, err := discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 1})
	if err != nil || len(res.Repos) != discover.MaxRepos {
		t.Fatalf("%v %d", err, len(res.Repos))
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

func TestUnreadableDirectoryWarns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignora los permisos")
	}
	root := canon(t, t.TempDir())
	mk(t, root, "locked/inner")
	if err := os.Chmod(filepath.Join(root, "locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "locked"), 0o700) }) //nolint:gosec // restaurar permisos del test
	res, err := discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 3})
	if err != nil || len(res.Warnings) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
}

// T10: validación de `.git` como fichero.
func TestGitFileValidation(t *testing.T) {
	base := canon(t, t.TempDir())
	external := filepath.Join(base, "external", ".git")
	mkabs(t, external)

	type tc struct {
		name    string
		setup   func(repo string)
		wantErr bool
	}
	cases := []tc{
		{"gitdir dentro del repo", func(r string) {
			gitLayout(t, filepath.Join(r, ".gitdata"))
			write(t, filepath.Join(r, ".git"), "gitdir: .gitdata\n")
		}, false},
		{"gitdir absoluto dentro del repo", func(r string) {
			gitLayout(t, filepath.Join(r, ".gitdata"))
			write(t, filepath.Join(r, ".git"), "gitdir: "+filepath.Join(r, ".gitdata")+"\r\n")
		}, false},
		{"gitdir externo", func(r string) {
			write(t, filepath.Join(r, ".git"), "gitdir: "+external+"\n")
		}, true},
		{"gitdir relativo escapando", func(r string) {
			write(t, filepath.Join(r, ".git"), "gitdir: ../../external/.git\n")
		}, true},
		{"gitdir inexistente", func(r string) {
			write(t, filepath.Join(r, ".git"), "gitdir: /no/existe\n")
		}, true},
		{"gitdir vacío", func(r string) { write(t, filepath.Join(r, ".git"), "gitdir:   \n") }, true},
		{"sin línea gitdir", func(r string) { write(t, filepath.Join(r, ".git"), "basura\n") }, true},
		{"worktree legítimo", func(r string) {
			wt := worktree(t, filepath.Join(base, "main"), r)
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, false},
		{"worktree con commondir absoluto", func(r string) {
			wt := worktree(t, filepath.Join(base, "main2"), r)
			write(t, filepath.Join(wt, "commondir"), filepath.Join(base, "main2", ".git"))
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, false},
		{"worktree con commondir hacia otro sitio", func(r string) {
			wt := worktree(t, filepath.Join(base, "main3"), r)
			write(t, filepath.Join(wt, "commondir"), external)
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, true},
		{"worktree sin commondir", func(r string) {
			wt := worktree(t, filepath.Join(base, "main4"), r)
			if err := os.Remove(filepath.Join(wt, "commondir")); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, true},
		{"parece worktree pero el padre no es .git", func(r string) {
			wt := filepath.Join(base, "main5", "x", "worktrees", "wt1")
			gitLayout(t, filepath.Join(base, "main5", "x"))
			mkabs(t, wt)
			write(t, filepath.Join(wt, "HEAD"), "ref: refs/heads/x\n")
			write(t, filepath.Join(wt, "commondir"), "../..\n")
			write(t, filepath.Join(wt, "gitdir"), filepath.Join(r, ".git")+"\n")
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, true},
		{"worktree sin puntero de vuelta (gitdir)", func(r string) {
			wt := worktree(t, filepath.Join(base, "main6"), r)
			if err := os.Remove(filepath.Join(wt, "gitdir")); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, true},
		{"worktree que apunta de vuelta a otro repo", func(r string) {
			wt := worktree(t, filepath.Join(base, "main7"), r)
			write(t, filepath.Join(wt, "gitdir"), filepath.Join(base, "otro", ".git")+"\n")
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, true},
		{"worktree con puntero relativo", func(r string) {
			wt := worktree(t, filepath.Join(base, "main8"), r)
			rel, _ := filepath.Rel(wt, filepath.Join(r, ".git"))
			write(t, filepath.Join(wt, "gitdir"), rel+"\n")
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, false},
		{"gitdir dentro del repo pero vacío", func(r string) {
			mkabs(t, filepath.Join(r, ".gitdata"))
			write(t, filepath.Join(r, ".git"), "gitdir: .gitdata\n")
		}, true},
		{"worktree con repo común inválido", func(r string) {
			wt := worktree(t, filepath.Join(base, "main9"), r)
			if err := os.Remove(filepath.Join(base, "main9", ".git", "HEAD")); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(r, ".git"), "gitdir: "+wt+"\n")
		}, true},
	}
	for i, c := range cases {
		repo := filepath.Join(base, "repos", "r"+itoa(i))
		mkabs(t, repo)
		c.setup(repo)
		res, err := discover.Find(discover.Options{Repos: []string{repo}})
		if err != nil || len(res.Repos) != 1 {
			t.Errorf("%s: %v %+v", c.name, err, res)
			continue
		}
		gotErr := len(res.Repos[0].Errors) > 0
		if gotErr != c.wantErr {
			t.Errorf("%s: errores=%v, quiero error=%v", c.name, res.Repos[0].Errors, c.wantErr)
		}
		if gotErr && res.Repos[0].Errors[0].Code != "unsafe_gitdir" && c.name != "sin línea gitdir" {
			t.Errorf("%s: código %q", c.name, res.Repos[0].Errors[0].Code)
		}
	}
}

// worktree crea <main>/.git (válido) y <main>/.git/worktrees/wt1 con HEAD,
// commondir y el puntero de vuelta a <repo>/.git.
func worktree(t *testing.T, main, repo string) string {
	t.Helper()
	gitLayout(t, filepath.Join(main, ".git"))
	wt := filepath.Join(main, ".git", "worktrees", "wt1")
	mkabs(t, wt)
	write(t, filepath.Join(wt, "HEAD"), "ref: refs/heads/wt\n")
	write(t, filepath.Join(wt, "commondir"), "../..\n")
	write(t, filepath.Join(wt, "gitdir"), filepath.Join(repo, ".git")+"\n")
	return wt
}

func TestGitFileIsFIFO(t *testing.T) {
	// Un commondir que es FIFO no debe colgar la lectura.
	base := canon(t, t.TempDir())
	repo := filepath.Join(base, "r")
	mkabs(t, repo)
	wt := worktree(t, filepath.Join(base, "main"), repo)
	if err := os.Remove(filepath.Join(wt, "commondir")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(wt, "commondir"), 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, ".git"), "gitdir: "+wt+"\n")
	res, err := discover.Find(discover.Options{Repos: []string{repo}})
	if err != nil || len(res.Repos) != 1 || len(res.Repos[0].Errors) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
}

// BAJO-3: un .git que es un directorio vacío o inventado no se acepta.
func TestEmptyOrFakeGitDirRejected(t *testing.T) {
	root := canon(t, t.TempDir())
	mkabs(t, filepath.Join(root, "empty", ".git"))
	mkabs(t, filepath.Join(root, "nohead", ".git", "objects"))
	mkabs(t, filepath.Join(root, "nohead", ".git", "refs"))
	mkabs(t, filepath.Join(root, "headdir", ".git", "HEAD")) // HEAD es un directorio
	mk(t, root, "ok/.git")
	res, err := discover.Find(discover.Options{Roots: []string{root}, MaxDepth: 2})
	if err != nil || len(res.Repos) != 4 {
		t.Fatalf("%v %+v", err, res)
	}
	for _, r := range res.Repos {
		want := r.Name != "ok"
		if got := len(r.Errors) > 0; got != want {
			t.Errorf("%s: errores=%v", r.Name, r.Errors)
		}
		if want && r.Errors[0].Code != discover.CodeInvalidGitdir {
			t.Errorf("%s: código %q", r.Name, r.Errors[0].Code)
		}
	}
}

// MEDIO-1: los globs ignore/exclude absolutos casan aunque la raíz se escriba
// a través de un symlink.
func TestIgnoreAndExcludeThroughSymlinkedRoot(t *testing.T) {
	real := canon(t, t.TempDir())
	mk(t, real, "keep/.git", "arch/old/.git", "skip/deep/.git")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	res, err := discover.Find(discover.Options{
		Roots: []string{link}, MaxDepth: 3,
		Ignore:  []string{link + "/arch/**"},
		Exclude: []string{link + "/skip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); len(got) != 1 || got[0] != "keep" {
		t.Errorf("repos = %v, quiero solo [keep]", got)
	}
}
