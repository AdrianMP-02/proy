package runner

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
)

// MinGit es la versión mínima de git: 2.31 aportó GIT_CONFIG_COUNT (ADR-0003 T02) y
// 2.44 GIT_NO_LAZY_FETCH, que evita que un clon parcial haga red y escriba packs al
// leer (antes de 2.44 la variable se ignora).
var MinGit = [2]int{2, 44}

var gitVersionRe = regexp.MustCompile(`git version (\d+)\.(\d+)`)

// ParseGitVersion extrae major y minor de la salida de `git version`.
func ParseGitVersion(out string) (major, minor int, err error) {
	m := gitVersionRe.FindStringSubmatch(out)
	if m == nil {
		return 0, 0, fmt.Errorf("cannot parse git version from %q", out)
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, nil
}

// CheckGitVersion ejecuta `git version` a través del Runner (mismo entorno
// endurecido que el resto, H5) y exige git >= 2.44.
func CheckGitVersion(ctx context.Context, r Runner) (string, error) {
	res, err := r.Run(ctx, Request{Tool: Git, Args: []string{"version"}})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("git version exited %d", res.ExitCode)
	}
	maj, min, err := ParseGitVersion(string(res.Stdout))
	if err != nil {
		return "", err
	}
	v := fmt.Sprintf("%d.%d", maj, min)
	if maj < MinGit[0] || (maj == MinGit[0] && min < MinGit[1]) {
		return v, fmt.Errorf("git %d.%d or newer is required (found %s)", MinGit[0], MinGit[1], v)
	}
	return v, nil
}
