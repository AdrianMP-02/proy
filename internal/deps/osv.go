package deps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/AdrianMP-02/proy/internal/runner"
)

// MinOSV es la versión mínima de osv-scanner (ADR-0003 §C.4): la contra la que
// se verificaron las opciones y el formato JSON (v2.7.1). Con otra anterior, el
// check queda skipped.
var MinOSV = [3]int{2, 7, 1}

const osvInstallHint = "install it from https://google.github.io/osv-scanner/installation/ (v2.7.1 or newer)"

// Motivos fijos.
const (
	ReasonOSVOff     = "osv = off"
	ReasonOffline    = "--offline"
	ReasonPrivateOSV = "private or unknown visibility; enable with osv_allow_private"
)

var osvVersionRe = regexp.MustCompile(`osv-scanner version: (\d+)\.(\d+)\.(\d+)`)

// toolCheck comprueba UNA vez que osv-scanner existe y alcanza MinOSV.
func (e *Engine) toolCheck(ctx context.Context) (version, skipReason string) {
	e.osvOnce.Do(func() {
		res, err := e.opts.Runner.Run(ctx, runner.Request{Tool: runner.OSV, Args: []string{"--version"}})
		switch {
		case errors.Is(err, runner.ErrToolMissing):
			e.osvSkip = "osv-scanner not found in PATH; " + osvInstallHint
			return
		case err != nil:
			e.osvSkip = "osv-scanner could not be run to check its version"
			return
		case res.ExitCode != 0:
			e.osvSkip = "osv-scanner --version failed"
			return
		}
		m := osvVersionRe.FindStringSubmatch(string(res.Stdout))
		if m == nil {
			e.osvSkip = "osv-scanner version could not be determined"
			return
		}
		var got [3]int
		for i := range got {
			got[i], _ = strconv.Atoi(m[i+1])
		}
		if slices.Compare(got[:], MinOSV[:]) < 0 {
			e.osvSkip = fmt.Sprintf("osv-scanner %s.%s.%s is older than the minimum %d.%d.%d; %s", m[1], m[2], m[3], MinOSV[0], MinOSV[1], MinOSV[2], osvInstallHint)
			return
		}
		e.osvVersion = fmt.Sprintf("%s.%s.%s", m[1], m[2], m[3])
	})
	return e.osvVersion, e.osvSkip
}

// Vulnerable ejecuta deps.vulnerable. Devuelve un resultado por repo y la
// versión de osv-scanner usada ("" si no llegó a ejecutarse).
func (e *Engine) Vulnerable(ctx context.Context, targets []Target) ([]Result, string) {
	out := make([]Result, len(targets))
	e.forEach(ctx, len(targets), func(i int) { out[i] = e.vulnerableRepo(ctx, targets[i]) })
	return out, e.osvVersion
}

// lockfiles devuelve los lockfiles regulares de la raíz del repo (rutas absolutas).
func lockfiles(fs *repoFS, canon string) (paths []string, unsafe []string) {
	for _, n := range runner.OSVLockfiles {
		switch fs.kind(n) {
		case kindRegular:
			paths = append(paths, filepath.Join(canon, n))
		case kindUnsafe:
			unsafe = append(unsafe, n)
		}
	}
	return paths, unsafe
}

func (e *Engine) vulnerableRepo(ctx context.Context, t Target) Result {
	canon := canonical(t)
	fs, err := openRepo(canon)
	if err != nil {
		return skipped(ReasonUnreadable)
	}
	defer fs.close()

	paths, unsafe := lockfiles(fs, canon)
	if len(paths) == 0 {
		switch {
		case len(unsafe) > 0:
			return skipped(unsafe[0] + ": " + ReasonUnsafeManifest)
		case fs.kind("pyproject.toml") != kindAbsent:
			return skipped("python: pyproject.toml has no lockfile (uv.lock, poetry.lock or Pipfile.lock); nothing to scan")
		case fs.kind("package.json") != kindAbsent:
			return skipped("npm: no lockfile (package-lock.json, pnpm-lock.yaml or yarn.lock); nothing to scan")
		}
		return skipped("no supported lockfile")
	}

	mode := e.opts.OSV
	if mode == OSVOff {
		return skipped(ReasonOSVOff)
	}
	if _, why := e.toolCheck(ctx); why != "" {
		return skipped(why)
	}

	// §C.1: auto solo consulta api.osv.dev para repos públicos o sin remoto; un
	// privado (o no determinable) necesita osv_allow_private.
	offline := mode == OSVOffline
	if mode == OSVAuto {
		allowed := e.opts.OSVAllowPrivate != nil && e.opts.OSVAllowPrivate(canon)
		if !allowed {
			vis := VisUnknown
			if e.opts.Visibility != nil {
				vis = e.opts.Visibility(ctx, t)
			}
			if vis != VisPublic && vis != VisNoRemote {
				return skipped(ReasonPrivateOSV)
			}
		}
	}

	args := []string{"scan", "source", "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig}
	if offline {
		args = append(args, runner.OSVFlagOfflineVulns, runner.OSVFlagDownloadDBs)
	}
	names := map[string]bool{}
	for _, p := range paths {
		args = append(args, "-L", p)
		names[filepath.Base(p)] = true
	}
	res, err := e.opts.Runner.Run(ctx, runner.Request{Tool: runner.OSV, Args: args})
	if r, bad := runFailure("osv-scanner", res, err); bad {
		return r
	}
	return interpretOSV(res, names)
}

// interpretOSV aplica el contrato de códigos de salida de osv-scanner (v2): 0 =
// sin vulnerabilidades, 1 = hay vulnerabilidades, 127/128/... = error. Un error,
// una salida no parseable o un código que no cuadra con la salida NUNCA es «sin
// vulnerabilidades» (ADR-0003 §C.5).
func interpretOSV(res runner.Result, names map[string]bool) Result {
	if res.ExitCode != 0 && res.ExitCode != 1 {
		return failed(fmt.Sprintf("osv-scanner failed (exit %d)", res.ExitCode))
	}
	vulns, ok := parseOSV(res.Stdout, names)
	if !ok {
		return failed("osv-scanner returned unexpected output")
	}
	switch {
	case res.ExitCode == 0 && len(vulns) > 0:
		return failed("osv-scanner reported vulnerabilities with exit code 0 (unexpected)")
	case res.ExitCode == 1 && len(vulns) == 0:
		return failed("osv-scanner exited 1 without reporting vulnerabilities (unexpected)")
	}
	return Result{Status: StatusRan, Findings: vulns}
}

// ---- parseo de la salida JSON ----

type osvDoc struct {
	Results *[]struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
		Packages []struct {
			Package struct {
				Name      string `json:"name"`
				Version   string `json:"version"`
				Ecosystem string `json:"ecosystem"`
			} `json:"package"`
			Groups []struct {
				IDs         []string `json:"ids"`
				MaxSeverity string   `json:"max_severity"`
			} `json:"groups"`
			Vulnerabilities []struct {
				ID               string `json:"id"`
				DatabaseSpecific struct {
					Severity string `json:"severity"`
				} `json:"database_specific"`
				Affected []struct {
					Package struct {
						Name      string `json:"name"`
						Ecosystem string `json:"ecosystem"`
					} `json:"package"`
					Ranges []struct {
						Events []struct {
							Fixed string `json:"fixed"`
						} `json:"events"`
					} `json:"ranges"`
				} `json:"affected"`
			} `json:"vulnerabilities"`
		} `json:"packages"`
	} `json:"results"`
}

var (
	osvIDRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	osvPkgRe  = regexp.MustCompile(`^[A-Za-z0-9@][A-Za-z0-9@._/+:~-]{0,213}$`)
	osvVerRe  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+!_~:-]{0,99}$`)
	osvEcosRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,40}$`)
)

// maxFixed acota los «fixed_in» por hallazgo.
const maxFixed = 20

func parseOSV(b []byte, names map[string]bool) ([]Finding, bool) {
	var doc osvDoc
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&doc); err != nil || doc.Results == nil || dec.More() {
		return nil, false
	}
	type item struct {
		f        Finding
		manifest string
	}
	var items []item
	for _, r := range *doc.Results {
		manifest := filepath.Base(r.Source.Path)
		if !names[manifest] {
			return nil, false // un resultado de un fichero que no se pidió
		}
		for _, p := range r.Packages {
			pk := p.Package
			if !osvPkgRe.MatchString(pk.Name) || !osvVerRe.MatchString(pk.Version) || !osvEcosRe.MatchString(pk.Ecosystem) {
				return nil, false
			}
			byID := map[string]int{}
			for i, v := range p.Vulnerabilities {
				byID[v.ID] = i
			}
			for _, g := range p.Groups {
				var ids []string
				for _, id := range g.IDs {
					if !osvIDRe.MatchString(id) {
						return nil, false
					}
					ids = append(ids, id)
				}
				if len(ids) == 0 {
					return nil, false
				}
				sort.Strings(ids)
				sev := severityFromScore(g.MaxSeverity)
				fixed := map[string]bool{}
				for _, id := range ids {
					vi, ok := byID[id]
					if !ok {
						continue
					}
					v := p.Vulnerabilities[vi]
					if sev == "" {
						sev = severityFromLabel(v.DatabaseSpecific.Severity)
					}
					for _, a := range v.Affected {
						if a.Package.Name != pk.Name {
							continue
						}
						for _, rg := range a.Ranges {
							for _, ev := range rg.Events {
								if ev.Fixed != "" && osvVerRe.MatchString(ev.Fixed) {
									fixed[ev.Fixed] = true
								}
							}
						}
					}
				}
				if sev == "" {
					sev = "medium" // la fuente no da severidad (ADR-0002 §4)
				}
				fixedIn := slices.Sorted(mapKeys(fixed))
				if len(fixedIn) > maxFixed {
					fixedIn = fixedIn[:maxFixed]
				}
				items = append(items, item{manifest: manifest, f: Finding{
					Subject:  fmt.Sprintf("%s@%s %s", pk.Name, pk.Version, ids[0]),
					Severity: sev,
					Message:  fmt.Sprintf("%s %s is affected by %s", pk.Name, pk.Version, strings.Join(ids, ", ")),
					Evidence: map[string]any{
						"ecosystem": pk.Ecosystem, "manifest": manifest, "package": pk.Name, "version": pk.Version,
						"advisory_ids": ids, "fixed_in": fixedIn,
					},
				}})
			}
		}
	}
	// El mismo (paquete, aviso) en dos lockfiles son dos hallazgos: el subject los distingue.
	count := map[string]int{}
	for _, it := range items {
		count[it.f.Subject]++
	}
	out := make([]Finding, 0, len(items))
	for _, it := range items {
		if count[it.f.Subject] > 1 {
			it.f.Subject += " [" + it.manifest + "]"
		}
		out = append(out, it.f)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Subject < out[j].Subject })
	return out, true
}

// severityFromScore convierte una puntuación CVSS (0-10) al enum; "" si no hay.
func severityFromScore(s string) string {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	switch {
	case err != nil || f <= 0 || f > 10:
		return ""
	case f >= 9:
		return "critical"
	case f >= 7:
		return "high"
	case f >= 4:
		return "medium"
	}
	return "low"
}

// severityFromLabel convierte la etiqueta GHSA (CRITICAL/HIGH/MODERATE/LOW).
func severityFromLabel(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "CRITICAL":
		return "critical"
	case "HIGH":
		return "high"
	case "MODERATE", "MEDIUM":
		return "medium"
	case "LOW":
		return "low"
	}
	return ""
}
