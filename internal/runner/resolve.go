package runner

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// ResolveOptions configura Resolve.
type ResolveOptions struct {
	// Tools a localizar; vacío = AllTools.
	Tools []Tool
	// ForbiddenRoots son las raíces y repos escaneados: ningún binario puede
	// vivir dentro de ellos (T09).
	ForbiddenRoots []string
	// LookPath, para tests; por defecto exec.LookPath.
	LookPath func(string) (string, error)
}

// Resolved es el resultado de localizar los binarios, una sola vez.
type Resolved struct {
	Paths    map[Tool]string
	Problems map[Tool]error
}

// Resolve localiza cada binario UNA vez con LookPath (T09): rechaza ErrDot,
// exige ruta absoluta y fuera de ForbiddenRoots. Un binario ausente o
// rechazado queda en Problems; el llamador decide si es fatal.
func Resolve(opts ResolveOptions) Resolved {
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	tools := opts.Tools
	if len(tools) == 0 {
		tools = AllTools
	}
	res := Resolved{Paths: map[Tool]string{}, Problems: map[Tool]error{}}
	for _, t := range tools {
		p, err := look(string(t))
		switch {
		case errors.Is(err, exec.ErrDot):
			res.Problems[t] = fmt.Errorf("%w: %s resolved relative to the current directory (PATH contains '.')", ErrUnsafeBinary, t)
			continue
		case err != nil:
			res.Problems[t] = fmt.Errorf("%w: %s not found in PATH", ErrToolMissing, t)
			continue
		}
		if err := checkBinary(p, opts.ForbiddenRoots); err != nil {
			res.Problems[t] = fmt.Errorf("%w: %s: %v", ErrUnsafeBinary, t, err)
			continue
		}
		res.Paths[t] = p
	}
	return res
}

func checkBinary(p string, roots []string) error {
	if !filepath.IsAbs(p) {
		return errors.New("path is not absolute")
	}
	candidates := []string{filepath.Clean(p)}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		candidates = append(candidates, real)
	}
	for _, root := range roots {
		rs := []string{filepath.Clean(root)}
		if real, err := filepath.EvalSymlinks(root); err == nil {
			rs = append(rs, real)
		}
		for _, r := range rs {
			for _, c := range candidates {
				if within(c, r) {
					return fmt.Errorf("binary lies inside scanned root %q", filepath.Base(r))
				}
			}
		}
	}
	return nil
}

func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
