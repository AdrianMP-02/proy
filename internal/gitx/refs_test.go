package gitx_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/runner"
)

const (
	o1 = "0123456789abcdef0123456789abcdef01234567"
	o2 = "89abcdef0123456789abcdef0123456789abcdef"
)

func TestParseRefs(t *testing.T) {
	out := strings.Join([]string{
		"refs/heads/-x\x1f" + o1 + "\x1f\x1f",
		"refs/heads/feat/a\x1f" + o1 + "\x1frefs/remotes/origin/feat/a\x1f[ahead 1]",
		"refs/heads/gone\x1f" + o2 + "\x1frefs/remotes/origin/gone\x1f[gone]",
		"refs/heads/x$(id)\x1f" + o2 + "\x1f\x1f",
		"refs/remotes/origin/HEAD\x1f" + o1 + "\x1f\x1f",
		"refs/remotes/origin/main\x1f" + o1 + "\x1f\x1f",
	}, "\n") + "\n"
	refs, err := gitx.ParseRefs([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(refs.Heads) != 4 || refs.Heads[0].Name != "-x" || refs.Heads[0].Upstream != "" || refs.Heads[3].Name != "x$(id)" {
		t.Errorf("%+v", refs.Heads)
	}
	if b := refs.Heads[1]; b.Upstream != "refs/remotes/origin/feat/a" || b.Gone || b.OID != o1 {
		t.Errorf("%+v", b)
	}
	if b := refs.Heads[2]; !b.Gone || b.Upstream == "" {
		t.Errorf("%+v", b)
	}
	if len(refs.Remotes) != 1 || refs.Remotes["origin/main"] != o1 {
		t.Errorf("remotos: %v", refs.Remotes)
	}
	for _, bad := range []string{"refs/heads/a\x1fnothex\x1f\x1f\n", "refs/heads/a\x1f" + o1 + "\n"} {
		if _, err := gitx.ParseRefs([]byte(bad)); err == nil {
			t.Errorf("esperaba error para %q", bad)
		}
	}
}

func TestListRefsDefaultBranchAndIsAncestor(t *testing.T) {
	f := &runner.Fake{}
	f.On(runner.Result{Stdout: []byte("refs/heads/main\x1f" + o1 + "\x1f\x1f\n")}, nil, runner.Git, "for-each-ref", runner.RefFormatBranch, "refs/heads/", "refs/remotes/")
	refs, err := gitx.ListRefs(context.Background(), f, "/r")
	if err != nil || len(refs.Heads) != 1 {
		t.Fatalf("%v %+v", err, refs)
	}
	f.On(runner.Result{ExitCode: 128}, nil, runner.Git, "for-each-ref", runner.RefFormatBranch, "refs/heads/", "refs/remotes/")
	var ge *gitx.GitError
	if _, err := gitx.ListRefs(context.Background(), f, "/r"); !errors.As(err, &ge) {
		t.Errorf("%v", err)
	}

	dargs := []string{"rev-parse", "--verify", "--quiet", "--abbrev-ref", "--end-of-options", "refs/remotes/origin/HEAD"}
	f.On(runner.Result{Stdout: []byte("origin/trunk\n")}, nil, runner.Git, dargs...)
	if got, err := gitx.DefaultBranch(context.Background(), f, "/r"); err != nil || got != "trunk" {
		t.Errorf("%q %v", got, err)
	}
	f.On(runner.Result{ExitCode: 1}, nil, runner.Git, dargs...)
	if got, err := gitx.DefaultBranch(context.Background(), f, "/r"); err != nil || got != "" {
		t.Errorf("%q %v", got, err)
	}
	f.On(runner.Result{}, runner.ErrTimeout, runner.Git, dargs...)
	if _, err := gitx.DefaultBranch(context.Background(), f, "/r"); !errors.Is(err, runner.ErrTimeout) {
		t.Errorf("%v", err)
	}

	aargs := []string{"merge-base", "--is-ancestor", "--end-of-options", o1, o2}
	f.On(runner.Result{ExitCode: 0}, nil, runner.Git, aargs...)
	if ok, err := gitx.IsAncestor(context.Background(), f, "/r", o1, o2); !ok || err != nil {
		t.Errorf("%v %v", ok, err)
	}
	f.On(runner.Result{ExitCode: 1}, nil, runner.Git, aargs...)
	if ok, _ := gitx.IsAncestor(context.Background(), f, "/r", o1, o2); ok {
		t.Error("exit 1 = no ancestro")
	}
	f.On(runner.Result{ExitCode: 128}, nil, runner.Git, aargs...)
	if ok, err := gitx.IsAncestor(context.Background(), f, "/r", o1, o2); ok || err != nil {
		t.Error("exit 128 = indeterminado = false, sin error")
	}
	f.On(runner.Result{}, runner.ErrTimeout, runner.Git, aargs...)
	if _, err := gitx.IsAncestor(context.Background(), f, "/r", o1, o2); err == nil {
		t.Error("el timeout debe propagarse")
	}
	// Argumentos que no son oid completos no llegan a git.
	if ok, err := gitx.IsAncestor(context.Background(), f, "/r", "refs/heads/x", o2); ok || err != nil {
		t.Error("ref no oid")
	}
}
