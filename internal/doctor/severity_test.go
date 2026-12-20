package doctor_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/AdrianMP-02/proy/internal/config"
	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/exclrule"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
)

var sevOrder = map[string]int{"info": 1, "low": 2, "medium": 3, "high": 4, "critical": 5}

// 1 y 2: la tabla cubre exactamente los checks conocidos y los de severidad alta coinciden con HighSeverityChecks.
func TestMaxSeverityTableMatchesRegistries(t *testing.T) {
	var keys, high []string
	for c, sev := range doctor.MaxSeverity {
		if _, ok := sevOrder[sev]; !ok {
			t.Errorf("%s: severidad %q no válida", c, sev)
		}
		keys = append(keys, c)
		if sevOrder[sev] >= sevOrder["high"] {
			high = append(high, c)
		}
	}
	slices.Sort(keys)
	want := slices.Sorted(slices.Values(config.KnownChecks))
	if !slices.Equal(keys, want) {
		t.Errorf("claves de MaxSeverity = %v, config.KnownChecks = %v", keys, want)
	}
	slices.Sort(high)
	if wantHigh := slices.Sorted(slices.Values(exclrule.HighSeverityChecks)); !slices.Equal(high, wantHigh) {
		t.Errorf("checks con máximo high o superior = %v, exclrule.HighSeverityChecks = %v", high, wantHigh)
	}
}

// observed acumula, por check, las severidades vistas en los fixtures.
type observed map[string][]string

func (o observed) add(check string, sevs ...string) { o[check] = append(o[check], sevs...) }

func sevsOf(res doctor.Result, check string) []string {
	var out []string
	for _, f := range res.Findings {
		if f.Check == check {
			out = append(out, f.Severity)
		}
	}
	return out
}

func osvJSON(dir, score, label string) string {
	return fmt.Sprintf(`{"results":[{"source":{"path":"%s/package-lock.json"},"packages":[{"package":{"name":"vite","version":"6.0.1","ecosystem":"npm"},
	"groups":[{"ids":["GHSA-aaaa"],"max_severity":%q}],"vulnerabilities":[{"id":"GHSA-aaaa","database_specific":{"severity":%q},"affected":[{"package":{"name":"vite"},"ranges":[{"events":[{"fixed":"6.0.9"}]}]}]}]}]}]}`, dir, score, label)
}

// 3: un fixture por rama de severidad de cada check; ninguno supera el máximo y el máximo se alcanza.
func TestMaxSeverityPerCheck(t *testing.T) {
	obs := observed{}

	// gh.auth.broad_scopes: un solo nivel.
	{
		dir := newRepo(t)
		gh := &fakeGH{API: apiResponse("repo, delete_repo")}
		res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{Checks: []string{doctor.CheckBroadScopes}}, dir)
		obs.add(doctor.CheckBroadScopes, sevsOf(res, doctor.CheckBroadScopes)...)
	}
	// git.branch.orphan: una rama sin upstream ni PR.
	{
		dir := newRepo(t)
		branchWithCommit(t, dir, "lonely")
		res, _ := runDoctor(t, newRunner(t, &fakeGH{}), doctor.Options{Checks: []string{doctor.CheckOrphan}}, dir)
		obs.add(doctor.CheckOrphan, sevsOf(res, doctor.CheckOrphan)...)
	}
	// git.branch.merged_pr_alive: sin commits tras el merge (low) y con ellos (medium).
	for _, ahead := range []bool{false, true} {
		dir := newRepo(t)
		head := branchWithCommit(t, dir, "feature")
		mergeModes[mergeCommitMode].merge(t, dir)
		if ahead {
			gittest.Git(t, dir, "checkout", "-q", "feature")
			gittest.Write(t, dir, "later.txt", "later\n")
			gittest.Git(t, dir, "add", "-A")
			gittest.Git(t, dir, "commit", "-q", "-m", "after merge")
			gittest.Git(t, dir, "checkout", "-q", "main")
		}
		gh := &fakeGH{PRs: []pr{{Number: 1, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head}}}
		res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{Checks: []string{doctor.CheckMergedAlive}}, dir)
		obs.add(doctor.CheckMergedAlive, sevsOf(res, doctor.CheckMergedAlive)...)
	}

	// deps.outdated: cada update_type (major, minor, patch, other) y una versión no comparable.
	for _, latest := range []string{"2.0.0", "1.1.0", "1.0.1", "1.0.0.1", "git", "linked"} {
		dir := depsRepo(t)
		tools := func(req runner.Request) (runner.Result, error) {
			if req.Tool == runner.NPM {
				return runner.Result{Stdout: []byte(`{"left-pad":{"wanted":"1.0.0","latest":"` + latest + `"}}`), ExitCode: 1}, nil
			}
			return runner.Result{Stdout: []byte("[]")}, nil
		}
		res := depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, tools, doctor.Options{Checks: []string{doctor.CheckOutdated}}, dir)
		obs.add(doctor.CheckOutdated, sevsOf(res, doctor.CheckOutdated)...)
	}

	// deps.vulnerable: cada nivel de puntuación CVSS, cada etiqueta GHSA y «sin severidad».
	for _, tc := range []struct{ score, label, want string }{
		{"9.5", "", "critical"},
		{"7.5", "", "high"},
		{"5.0", "", "medium"},
		{"2.0", "", "low"},
		{"", "CRITICAL", "critical"},
		{"", "HIGH", "high"},
		{"", "MODERATE", "medium"},
		{"", "LOW", "low"},
		{"", "", "medium"},
	} {
		dir := depsRepo(t)
		tools := func(req runner.Request) (runner.Result, error) {
			switch req.Tool {
			case runner.OSV:
				if len(req.Args) == 1 {
					return runner.Result{Stdout: []byte(osvVersion)}, nil
				}
				return runner.Result{Stdout: []byte(osvJSON(dir, tc.score, tc.label)), ExitCode: 1}, nil
			}
			return runner.Result{Stdout: []byte("[]")}, nil
		}
		res := depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, tools, doctor.Options{Checks: []string{doctor.CheckVulnerable}}, dir)
		got := sevsOf(res, doctor.CheckVulnerable)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("score %q label %q: severidad %v, quiero [%s]", tc.score, tc.label, got, tc.want)
		}
		obs.add(doctor.CheckVulnerable, got...)
	}

	for _, check := range config.KnownChecks {
		maxSev, ok := doctor.MaxSeverity[check]
		if !ok {
			t.Errorf("%s: sin entrada en MaxSeverity", check)
			continue
		}
		sevs := obs[check]
		if len(sevs) == 0 {
			t.Errorf("%s: ningún fixture produjo hallazgos", check)
		}
		reached := false
		for _, s := range sevs {
			if sevOrder[s] > sevOrder[maxSev] {
				t.Errorf("%s emite %s, por encima de su máximo %s", check, s, maxSev)
			}
			reached = reached || s == maxSev
		}
		if !reached {
			t.Errorf("%s: ningún fixture alcanza su máximo %s (severidades vistas: %v)", check, maxSev, sevs)
		}
	}
}
