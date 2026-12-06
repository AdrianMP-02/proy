package gitx

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/AdrianMP-02/proy/internal/runner"
)

// Branch es una rama local.
type Branch struct {
	Name     string // sin "refs/heads/"; texto sin sanear (puede traer cualquier carácter válido en un refname)
	OID      string
	Upstream string // "refs/remotes/..." o "" si no tiene
	Gone     bool   // el upstream configurado ya no existe ([gone])
}

// Refs son las ramas locales y los oid de las ramas remotas.
type Refs struct {
	Heads []Branch // en el orden de git (por nombre)
	// Remotes: "origin/main" -> oid. Sin las entradas ".../HEAD".
	Remotes map[string]string
}

var oidRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// ListRefs lista refs/heads/ y refs/remotes/ con una sola llamada de lectura.
func ListRefs(ctx context.Context, r runner.Runner, dir string) (Refs, error) {
	out, err := run(ctx, r, dir, "for-each-ref", "for-each-ref", runner.RefFormatBranch, "refs/heads/", "refs/remotes/")
	if err != nil {
		return Refs{}, err
	}
	return ParseRefs(out)
}

// ParseRefs interpreta la salida de `for-each-ref` con runner.RefFormatBranch.
func ParseRefs(out []byte) (Refs, error) {
	refs := Refs{Remotes: map[string]string{}}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\x1f")
		if len(f) != 4 || !oidRe.MatchString(f[1]) {
			return Refs{}, fmt.Errorf("malformed for-each-ref line %q", truncate(line, 32))
		}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			refs.Heads = append(refs.Heads, Branch{
				Name: strings.TrimPrefix(f[0], "refs/heads/"), OID: f[1], Upstream: f[2], Gone: strings.Contains(f[3], "gone"),
			})
		case strings.HasPrefix(f[0], "refs/remotes/"):
			name := strings.TrimPrefix(f[0], "refs/remotes/")
			if !strings.HasSuffix(name, "/HEAD") {
				refs.Remotes[name] = f[1]
			}
		}
	}
	return refs, nil
}

// DefaultBranch devuelve la rama por defecto según origin/HEAD ("main"), o ""
// si origin/HEAD no existe (p. ej. un repo que no se clonó).
func DefaultBranch(ctx context.Context, r runner.Runner, dir string) (string, error) {
	res, err := r.Run(ctx, runner.Request{Tool: runner.Git, Dir: dir, Args: []string{
		"rev-parse", "--verify", "--quiet", "--abbrev-ref", "--end-of-options", "refs/remotes/origin/HEAD",
	}})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 { // sin origin/HEAD
		return "", nil
	}
	name := strings.TrimSpace(string(res.Stdout))
	return strings.TrimPrefix(name, "origin/"), nil
}

// IsAncestor indica si el commit a es ancestro de b (o igual). Ambos deben ser
// oid completos: la lista blanca no admite nombres de rama arbitrarios. Si git
// no puede decidirlo (p. ej. un objeto que no existe en el repo local), devuelve
// false: la respuesta segura para quien decide si hay trabajo sin integrar.
func IsAncestor(ctx context.Context, r runner.Runner, dir, a, b string) (bool, error) {
	if !oidRe.MatchString(a) || !oidRe.MatchString(b) {
		return false, nil
	}
	res, err := r.Run(ctx, runner.Request{Tool: runner.Git, Dir: dir, Args: []string{"merge-base", "--is-ancestor", "--end-of-options", a, b}})
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}
