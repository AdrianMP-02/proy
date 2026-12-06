package runner

import (
	"errors"
	"fmt"
	"os"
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
	// Path es el PATH a recorrer; por defecto el del entorno.
	Path string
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
	pathVar := opts.Path
	if pathVar == "" {
		pathVar = os.Getenv("PATH")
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
		first := checkBinary(p, opts.ForbiddenRoots)
		if first == nil {
			res.Paths[t] = p
			continue
		}
		// La primera coincidencia está dentro de una raíz: se prueban las
		// siguientes entradas (absolutas) del PATH.
		if alt := searchPath(look, string(t), pathVar, opts.ForbiddenRoots); alt != "" {
			res.Paths[t] = alt
			continue
		}
		res.Problems[t] = fmt.Errorf("%w: %s: %v", ErrUnsafeBinary, t, first)
	}
	return res
}

func searchPath(look func(string) (string, error), name, pathVar string, roots []string) string {
	for _, dir := range filepath.SplitList(pathVar) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		p, err := look(filepath.Join(dir, name))
		if err != nil || checkBinary(p, roots) != nil {
			continue
		}
		return p
	}
	return ""
}

func checkBinary(p string, roots []string) error {
	if !filepath.IsAbs(p) {
		return errors.New("path is not absolute")
	}
	if insideAny(p, roots) {
		return errors.New("binary lies inside a scanned root")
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
