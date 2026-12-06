package deps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/AdrianMP-02/proy/internal/runner"
)

// Motivos fijos de skipped.
const (
	ReasonNoManifest     = "no supported manifest (npm or python)"
	ReasonUnreadable     = "repository could not be read"
	ReasonUntrustedPy    = "untrusted repo: python outdated requires trusted_repos or --trust-repos"
	ReasonNoVenv         = "python outdated needs an existing .venv (proy never installs or syncs anything)"
	ReasonUnsafeManifest = "manifest is not a regular file inside the repository"
)

var pythonManifests = []string{"pyproject.toml", "requirements.txt", "Pipfile", "Pipfile.lock", "uv.lock", "poetry.lock"}

// Outdated ejecuta deps.outdated sobre los repos y devuelve, para cada uno, un
// resultado por ecosistema detectado (o un único skipped si no hay manifiesto).
func (e *Engine) Outdated(ctx context.Context, targets []Target) [][]Result {
	out := make([][]Result, len(targets))
	e.forEach(ctx, len(targets), func(i int) { out[i] = e.outdatedRepo(ctx, targets[i]) })
	return out
}

func (e *Engine) outdatedRepo(ctx context.Context, t Target) []Result {
	fs, err := openRepo(canonical(t))
	if err != nil {
		return []Result{skipped(ReasonUnreadable)}
	}
	defer fs.close()

	var res []Result
	if k := fs.kind("package.json"); k != kindAbsent {
		if k == kindUnsafe {
			res = append(res, skipped("npm: "+ReasonUnsafeManifest))
		} else {
			res = append(res, e.npmOutdated(ctx, fs))
		}
	}
	for _, m := range pythonManifests {
		if fs.kind(m) != kindAbsent {
			res = append(res, e.pythonOutdated(ctx, t, fs))
			break
		}
	}
	if len(res) == 0 {
		return []Result{skipped(ReasonNoManifest)}
	}
	return res
}

// ---- npm ----

var (
	npmNameRe = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._~-]*/)?[a-z0-9][a-z0-9._~-]*$`)
	// Solo especificaciones que npm resuelve contra el registro: rangos, etiquetas
	// y alias npm:. Nada de git, URLs, rutas, file:, link:, workspace: ni github:
	// user/repo: no se contacta ningún host del repo (H1).
	npmRangeRe = regexp.MustCompile(`^[A-Za-z0-9.^~<>=|*+\- ]{0,128}$`)
	versionRe  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+!_~-]{0,63}$`)
)

// registrySpec indica si la especificación de una dependencia es consultable
// solo con el registro de npm.
func registrySpec(spec string) bool {
	if alias, ok := strings.CutPrefix(spec, "npm:"); ok {
		i := strings.LastIndex(alias, "@")
		if i <= 0 {
			return npmNameRe.MatchString(alias)
		}
		return npmNameRe.MatchString(alias[:i]) && npmRangeRe.MatchString(alias[i+1:])
	}
	return npmRangeRe.MatchString(spec)
}

type packageJSON struct {
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

// stagedPackageJSON construye el package.json que se copia al directorio
// temporal: solo las dependencias que el registro puede resolver, con las de
// desarrollo y opcionales fundidas en `dependencies`. Sin node_modules, npm
// outdated no informa de las devDependencies; fundirlas las cubre. Nada más del
// original pasa a la copia (scripts, workspaces, overrides, publishConfig...).
func stagedPackageJSON(raw []byte) (staged []byte, names []string, err error) {
	var p packageJSON
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, nil, errors.New("package.json is not valid JSON")
	}
	merged := map[string]string{}
	for _, set := range []map[string]string{p.Dependencies, p.DevDependencies, p.OptionalDependencies} {
		for n, spec := range set {
			if _, dup := merged[n]; dup || !npmNameRe.MatchString(n) || !registrySpec(spec) {
				continue
			}
			merged[n] = spec
		}
	}
	for n := range merged {
		names = append(names, n)
	}
	sort.Strings(names)
	staged, err = json.Marshal(map[string]any{"name": "proy-outdated", "version": "1.0.0", "private": true, "dependencies": merged})
	return staged, names, err
}

type lockfile struct {
	Packages     map[string]struct{ Version string } `json:"packages"`
	Dependencies map[string]struct{ Version string } `json:"dependencies"`
}

// current devuelve la versión instalada según el lockfile (lockfileVersion 2/3 y 1).
func (l lockfile) current(name string) (string, bool) {
	if p, ok := l.Packages["node_modules/"+name]; ok && p.Version != "" {
		return p.Version, true
	}
	if d, ok := l.Dependencies[name]; ok && d.Version != "" {
		return d.Version, true
	}
	return "", false
}

type npmEntry struct {
	Current string `json:"current"`
	Wanted  string `json:"wanted"`
	Latest  string `json:"latest"`
}

func (e *Engine) npmOutdated(ctx context.Context, fs *repoFS) Result {
	switch fs.kind("package-lock.json") {
	case kindAbsent:
		for _, other := range []string{"pnpm-lock.yaml", "yarn.lock"} {
			if fs.kind(other) != kindAbsent {
				return skipped("npm outdated needs package-lock.json (found " + other + ")")
			}
		}
		return skipped("npm outdated needs package-lock.json")
	case kindUnsafe:
		return skipped("npm: " + ReasonUnsafeManifest)
	}
	pkgRaw, err := fs.read("package.json", maxManifest)
	if err != nil {
		return failed("package.json could not be read")
	}
	lockRaw, err := fs.read("package-lock.json", maxManifest)
	if err != nil {
		return failed("package-lock.json could not be read")
	}
	var lock lockfile
	if err := json.Unmarshal(lockRaw, &lock); err != nil {
		return failed("package-lock.json is not valid JSON")
	}
	staged, names, err := stagedPackageJSON(pkgRaw)
	if err != nil {
		return failed(err.Error())
	}
	if len(names) == 0 {
		return Result{Status: StatusRan}
	}
	// H1: nunca en el repo; solo la copia, sin .npmrc.
	res, err := e.opts.Runner.Run(ctx, runner.Request{
		Tool: runner.NPM,
		Args: []string{"outdated", "--json", "--ignore-scripts", runner.NPMRegistry},
		Stage: map[string][]byte{
			runner.NPMStagePackage: staged,
			runner.NPMStageLock:    lockRaw,
		},
	})
	if r, bad := runFailure("npm", res, err); bad {
		return r
	}
	// npm outdated sale con 1 cuando hay paquetes desactualizados.
	if res.ExitCode != 0 && res.ExitCode != 1 {
		return failed(fmt.Sprintf("npm outdated exited %d", res.ExitCode))
	}
	out, ok := parseNPMOutdated(res.Stdout)
	if !ok {
		return failed("npm outdated returned unexpected output")
	}
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var findings []Finding
	for _, name := range slices.Sorted(mapKeys(out)) {
		if !want[name] {
			continue // solo paquetes de la copia
		}
		cur, known := lock.current(name)
		if !known || !versionRe.MatchString(cur) {
			continue // sin versión instalada en el lockfile no hay comparación posible
		}
		for _, ent := range out[name] {
			if !versionRe.MatchString(ent.Latest) || (ent.Wanted != "" && !versionRe.MatchString(ent.Wanted)) {
				continue // «git», «linked» o texto inesperado: no es una versión
			}
			typ, newer := updateType(cur, ent.Latest)
			if !newer {
				continue
			}
			findings = append(findings, Finding{
				Subject:  name,
				Severity: severityForUpdate(typ),
				Message:  fmt.Sprintf("%s %s -> %s available", name, cur, ent.Latest),
				Evidence: map[string]any{"ecosystem": "npm", "manifest": "package-lock.json", "current": cur, "wanted": ent.Wanted, "latest": ent.Latest, "update_type": typ},
			})
			break // un finding por paquete
		}
	}
	return Result{Status: StatusRan, Findings: findings}
}

func mapKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// parseNPMOutdated acepta {"pkg": {...}} y {"pkg": [{...}]} (workspaces). La
// salida vacía no es «nada desactualizado»: es una salida inesperada.
func parseNPMOutdated(b []byte) (map[string][]npmEntry, bool) {
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&raw); err != nil || raw == nil || dec.More() {
		return nil, false
	}
	out := make(map[string][]npmEntry, len(raw))
	for name, v := range raw {
		var one npmEntry
		var many []npmEntry
		switch {
		case json.Unmarshal(v, &one) == nil:
			out[name] = []npmEntry{one}
		case json.Unmarshal(v, &many) == nil:
			out[name] = many
		default:
			return nil, false
		}
	}
	return out, true
}

// runFailure traduce un error del Runner (o una herramienta ausente) en un
// Result. bad es false si la ejecución terminó por sí misma.
func runFailure(tool string, res runner.Result, err error) (Result, bool) {
	switch {
	case err == nil:
		return Result{}, false
	case errors.Is(err, runner.ErrToolMissing):
		return skipped(tool + " not found or not usable"), true
	case errors.Is(err, runner.ErrTimeout):
		return failed(tool + " timed out"), true
	case errors.Is(err, runner.ErrOutputLimit):
		return failed(tool + " output exceeded the size limit (output_limit)"), true
	}
	_ = res
	return failed(tool + " could not be run"), true
}

// ---- Python ----

var (
	pyNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	pyVerRe  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+!_~-]{0,63}$`)
)

type uvEntry struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	LatestVersion string `json:"latest_version"`
}

func (e *Engine) pythonOutdated(ctx context.Context, t Target, fs *repoFS) Result {
	// T05/T06: nada dentro del .venv de un repo que no es de confianza.
	if e.opts.Trusted == nil || !e.opts.Trusted(canonical(t)) {
		return skipped(ReasonUntrustedPy)
	}
	venvOK := false
	if m, ok := fs.lstat(".venv/bin/python"); ok && (m.IsRegular() || m&os.ModeSymlink != 0) {
		_, cfg := fs.lstat(".venv/pyvenv.cfg")
		venvOK = cfg
	}
	if !venvOK {
		return skipped(ReasonNoVenv)
	}
	python := filepath.Join(canonical(t), ".venv", "bin", "python")
	res, err := e.opts.Runner.Run(ctx, runner.Request{Tool: runner.UV, Args: []string{
		"--no-config", "pip", "list", "--outdated", "--format", "json",
		"--index-url", "https://pypi.org/simple", "--python", python,
	}})
	if r, bad := runFailure("uv", res, err); bad {
		return r
	}
	if res.ExitCode != 0 {
		return failed(fmt.Sprintf("uv exited %d", res.ExitCode))
	}
	var list []uvEntry
	dec := json.NewDecoder(bytes.NewReader(res.Stdout))
	if err := dec.Decode(&list); err != nil || list == nil || dec.More() {
		return failed("uv returned unexpected output")
	}
	manifest := "pyproject.toml"
	for _, m := range pythonManifests {
		if fs.kind(m) == kindRegular {
			manifest = m
			break
		}
	}
	var findings []Finding
	for _, p := range list {
		if !pyNameRe.MatchString(p.Name) || !pyVerRe.MatchString(p.Version) || !pyVerRe.MatchString(p.LatestVersion) {
			return failed("uv returned unexpected output")
		}
		typ, newer := updateType(p.Version, p.LatestVersion)
		if !newer {
			continue
		}
		findings = append(findings, Finding{
			Subject:  p.Name,
			Severity: severityForUpdate(typ),
			Message:  fmt.Sprintf("%s %s -> %s available", p.Name, p.Version, p.LatestVersion),
			Evidence: map[string]any{"ecosystem": "python", "manifest": manifest, "current": p.Version, "wanted": p.LatestVersion, "latest": p.LatestVersion, "update_type": typ},
		})
	}
	sort.Slice(findings, func(i, j int) bool { return findings[i].Subject < findings[j].Subject })
	return Result{Status: StatusRan, Findings: findings}
}
