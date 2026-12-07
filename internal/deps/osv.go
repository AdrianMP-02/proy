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

// lockfiles devuelve los nombres de los lockfiles regulares de la raíz del repo.
func lockfiles(fs *repoFS) (names []string, unsafe []string) {
	for _, n := range runner.OSVLockfiles {
		switch fs.kind(n) {
		case kindRegular:
			names = append(names, n)
		case kindUnsafe:
			unsafe = append(unsafe, n)
		}
	}
	return names, unsafe
}

func (e *Engine) vulnerableRepo(ctx context.Context, t Target) Result {
	canon := canonical(t)
	fs, err := openRepo(canon)
	if err != nil {
		return skipped(ReasonUnreadable)
	}
	defer fs.close()

	paths, unsafe := lockfiles(fs)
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

	// §C.1: auto y online solo consultan api.osv.dev para repos públicos o sin
	// remoto; un privado (o no determinable) necesita osv_allow_private también
	// con online (que en la práctica equivale a auto). offline usa la base local
	// y no envía nombres de paquetes.
	offline := mode == OSVOffline
	if mode == OSVAuto || mode == OSVOnline {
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
	// L2: osv-scanner recibe COPIAS de los lockfiles (leídas con O_NONBLOCK y fstat),
	// nunca rutas del repo: no hay carrera con un symlink o una FIFO cambiados después.
	names := map[string]bool{}
	stage := map[string][]byte{}
	total := 0
	for _, n := range paths {
		// Presupuesto restante: nunca se leen N×32 MiB antes de comprobar el tope total.
		budget := min(int64(runner.MaxOSVStageFile), int64(runner.MaxOSVStageTotal-total))
		data, err := fs.read(n, budget)
		switch {
		case errors.Is(err, errTooLarge) && budget < runner.MaxOSVStageFile:
			return failed("lockfiles exceed the total size limit")
		case err != nil:
			return failed(n + " could not be read as a regular file")
		}
		total += len(data)
		stage[n] = data
		args = append(args, "-L", runner.OSVStageDir+"/"+n)
		names[n] = true
	}
	res, err := e.opts.Runner.Run(ctx, runner.Request{Tool: runner.OSV, Args: args, Stage: stage})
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
	var out []Finding
	seen := map[string]bool{}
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
				canon := canonicalID(ids)
				sev := severityFromScore(g.MaxSeverity)
				maxLabel := 0
				fixed := map[string]bool{}
				for _, id := range ids {
					vi, ok := byID[id]
					if !ok {
						continue
					}
					v := p.Vulnerabilities[vi]
					// Sin puntuación: la etiqueta MÁXIMA del grupo, no la primera.
					if r := sevRank[severityFromLabel(v.DatabaseSpecific.Severity)]; r > maxLabel {
						maxLabel = r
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
					sev = sevByRank[maxLabel]
				}
				if sev == "" {
					sev = "medium" // la fuente no da severidad (ADR-0002 §4)
				}
				// El mismo paquete, versión y aviso dos veces en un lockfile es un hallazgo.
				key := manifest + "\x00" + pk.Name + "\x00" + pk.Version + "\x00" + canon
				if seen[key] {
					continue
				}
				seen[key] = true
				fixedIn := slices.Sorted(mapKeys(fixed))
				if len(fixedIn) > maxFixed {
					fixedIn = fixedIn[:maxFixed]
				}
				out = append(out, Finding{
					// El subject incluye SIEMPRE el lockfile y un id de aviso canónico: el id del hallazgo es estable.
					Subject:  fmt.Sprintf("%s@%s %s [%s]", pk.Name, pk.Version, canon, manifest),
					Severity: sev,
					Message:  fmt.Sprintf("%s %s is affected by %s", pk.Name, pk.Version, strings.Join(ids, ", ")),
					Evidence: map[string]any{
						"ecosystem": pk.Ecosystem, "manifest": manifest, "package": pk.Name, "version": pk.Version,
						"advisory_ids": ids, "fixed_in": fixedIn,
					},
				})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Subject < out[j].Subject })
	return out, true
}

var (
	sevRank   = map[string]int{"low": 1, "medium": 2, "high": 3, "critical": 4}
	sevByRank = map[int]string{1: "low", 2: "medium", 3: "high", 4: "critical"}
)

// canonicalID elige el id canónico de un grupo: el primer GHSA- (ids ya ordenados)
// y, si no hay, el menor.
func canonicalID(sorted []string) string {
	for _, id := range sorted {
		if strings.HasPrefix(id, "GHSA-") {
			return id
		}
	}
	return sorted[0]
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
