package runner

import (
	"fmt"
	"os"
	"path/filepath"
)

// workspace es el directorio de trabajo de un hijo y lo que hay que preparar
// alrededor: variables extra y sustitución de marcadores en los argumentos.
type workspace struct {
	dir     string
	env     []string
	argRepl map[string]string
	root    string // directorio temporal a borrar ("" = ninguno)
}

func (w workspace) cleanup() {
	if w.root != "" {
		_ = os.RemoveAll(w.root)
	}
}

// privateTemp crea un directorio 0700 FUERA de toda raíz o repo escaneado. Si
// TMPDIR cayera dentro de una raíz, falla cerrado: nada correría ahí (T03, H1).
func (r *Real) privateTemp(pattern string) (string, error) {
	root, err := os.MkdirTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("creating private temporary directory: %w", err)
	}
	if insideAny(root, r.opts.ForbiddenRoots) {
		_ = os.RemoveAll(root)
		return "", fmt.Errorf("%w: temporary directory lies inside a scanned root (check TMPDIR)", ErrUnsafeBinary)
	}
	return root, nil
}

// workspace decide dónde corre el hijo:
//   - git: el directorio del llamador (el repo).
//   - gh, uv, osv-scanner: un directorio neutral vacío 0700 por ejecución (T03,
//     §C.3). osv-scanner recibe además un --config vacío propio.
//   - npm: un directorio temporal 0700 con SOLO package.json y package-lock.json
//     (sin .npmrc) y dos ficheros de config de usuario y global vacíos y
//     distintos, fuera de él (ADR-0003 H1). npm nunca corre en el repo.
func (r *Real) workspace(req Request) (workspace, error) {
	switch req.Tool {
	case Git:
		return workspace{dir: req.Dir}, nil
	case NPM:
		root, err := r.privateTemp("proy-npm-")
		if err != nil {
			return workspace{}, err
		}
		fail := func(err error) (workspace, error) {
			_ = os.RemoveAll(root)
			return workspace{}, fmt.Errorf("preparing npm directory: %w", err)
		}
		cfg, proj, cache := filepath.Join(root, "cfg"), filepath.Join(root, "proj"), filepath.Join(root, "cache")
		for _, d := range []string{cfg, proj} {
			if err := os.Mkdir(d, 0o700); err != nil {
				return fail(err)
			}
		}
		user, global := filepath.Join(cfg, "user.npmrc"), filepath.Join(cfg, "global.npmrc")
		for _, f := range []string{user, global} {
			if err := os.WriteFile(f, nil, 0o600); err != nil {
				return fail(err)
			}
		}
		for name, data := range req.Stage {
			if err := os.WriteFile(filepath.Join(proj, name), data, 0o600); err != nil {
				return fail(err)
			}
		}
		// La caché de npm también es temporal: ni ~/.npm ni nada fuera del temporal.
		return workspace{dir: proj, root: root, env: []string{"NPM_CONFIG_USERCONFIG=" + user, "NPM_CONFIG_GLOBALCONFIG=" + global, "NPM_CONFIG_CACHE=" + cache}}, nil
	default: // gh, uv, osv-scanner
		root, err := r.privateTemp("proy-" + string(req.Tool) + "-")
		if err != nil {
			return workspace{}, err
		}
		ws := workspace{dir: root, root: root}
		if req.Tool == UV {
			ws.env = []string{"UV_CACHE_DIR=" + filepath.Join(root, "uv-cache")}
		}
		if req.Tool == OSV {
			stage := filepath.Join(root, "lockfiles")
			if err := os.Mkdir(stage, 0o700); err != nil {
				ws.cleanup()
				return workspace{}, fmt.Errorf("creating lockfile directory: %w", err)
			}
			ws.argRepl = map[string]string{}
			for name, data := range req.Stage {
				p := filepath.Join(stage, name)
				if err := os.WriteFile(p, data, 0o600); err != nil {
					ws.cleanup()
					return workspace{}, fmt.Errorf("staging lockfile: %w", err)
				}
				ws.argRepl[OSVStageDir+"/"+name] = p
			}
			empty := filepath.Join(root, "osv-empty-config.toml")
			if err := os.WriteFile(empty, nil, 0o600); err != nil {
				ws.cleanup()
				return workspace{}, fmt.Errorf("creating empty osv config: %w", err)
			}
			ws.argRepl[OSVEmptyConfig] = empty
		}
		return ws, nil
	}
}
