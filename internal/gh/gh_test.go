package gh_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/gh"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

const token = "plain-gh-token"

// has is a Token that has value; none is one that has nothing to give.
func has(value string) gh.Token { return func() (string, bool) { return value, true } }

func none() (string, bool) { return "", false }

// tokens are the values of gh's token variable in env.
func tokens(env []string) []string {
	var values []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, gh.TokenVariable+"="); ok {
			values = append(values, v)
		}
	}
	return values
}

// Only a gh command is given the token, by its name or its path, and only
// when there's one to give; every other command runs as it was.
func TestAuthedGivesGHAloneItsToken(t *testing.T) {
	for _, tc := range []struct {
		name  string
		token gh.Token
		cmd   runner.Command
		want  []string
	}{
		{"gh, by its name", has(token), runner.Command{Name: "gh", Args: []string{"extension", "list"}}, []string{token}},
		{"gh, by its path", has(token), runner.Command{Name: "/opt/homebrew/bin/gh", Args: []string{"extension", "list"}}, []string{token}},
		{"another program", has(token), runner.Command{Name: "git", Args: []string{"push"}}, nil},
		{"a program named like gh", has(token), runner.Command{Name: "ghostty"}, nil},
		{"gh, with no token to give", none, runner.Command{Name: "gh", Args: []string{"extension", "list"}}, nil},
		{"gh, with an empty token", has(""), runner.Command{Name: "gh", Args: []string{"extension", "list"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := runnertest.New(t)
			fake.On(tc.cmd.Name, tc.cmd.Args...)
			r := gh.Authed(fake, tc.token)
			if _, err := r.Run(t.Context(), tc.cmd); err != nil {
				t.Fatal(err)
			}
			if got := tokens(fake.Commands()[0].Env); !slices.Equal(got, tc.want) {
				t.Errorf("ran with %s set to %q, want %q", gh.TokenVariable, got, tc.want)
			}
			env, _ := runner.Environ(t.Context(), r, tc.cmd)
			if got := tokens(env); !slices.Equal(got, tc.want) {
				t.Errorf("Environ() sets %s to %q, want %q", gh.TokenVariable, got, tc.want)
			}
		})
	}
}

// The token is read as each gh command starts, never before: one that
// comes partway through a run is given to the commands after it.
func TestAuthedReadsTheTokenAsEachCommandStarts(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("gh", "auth", "status")
	value, ok := "", false
	r := gh.Authed(fake, func() (string, bool) { return value, ok })
	cmd := runner.Command{Name: "gh", Args: []string{"auth", "status"}}
	if _, err := r.Run(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	value, ok = token, true
	if _, err := r.Run(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	ran := fake.Commands()
	if got := [][]string{tokens(ran[0].Env), tokens(ran[1].Env)}; got[0] != nil || !slices.Equal(got[1], []string{token}) {
		t.Errorf("ran with %q then %q, want none then the token", got[0], got[1])
	}
}

// The token is a secret of the command's context, for what reports it to
// hide; and gh's error never holds it, still the ExitError it was.
func TestAuthedKeepsTheTokenSecret(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("gh", "repo", "view").Exits(4).PrintsToStderr("first, " + token + "\nsigned in with " + token + "\n")
	var secrets []string
	observed := runner.Observed(fake, func(ctx context.Context, _ runner.Report) { secrets = runner.SecretValues(ctx) }, time.Now)
	_, err := gh.Authed(observed, has(token)).Run(t.Context(), runner.Command{Name: "gh", Args: []string{"repo", "view"}})
	if !slices.Equal(secrets, []string{token}) {
		t.Errorf("the command's secrets are %q, want the token", secrets)
	}
	exit, ok := errors.AsType[*runner.ExitError](err)
	if !ok || exit.Code != 4 {
		t.Fatalf("error = %v, want gh's exit 4", err)
	}
	if strings.Contains(err.Error(), token) || strings.Contains(exit.FullStderr, token) {
		t.Errorf("error = %q, holding %q; want the token hidden", err, exit.FullStderr)
	}
}

// What's installed, and where, is the runner's own to say.
func TestAuthedFindsAsItsRunnerDoes(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("gh", "auth", "status")
	r := gh.Authed(fake, has(token))
	if !runner.Has(r, "gh") || runner.Has(r, "git") {
		t.Error("Has() differs from its runner's")
	}
	if _, err := runner.Find(r, "gh"); !errors.Is(err, runner.ErrNotFound) {
		t.Errorf("Find(gh) = %v, want its runner's ErrNotFound, as the fake's Path is empty", err)
	}
}
