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
func has(value string) gh.Token {
	return func(context.Context) (string, bool) { return value, true }
}

func none(context.Context) (string, bool) { return "", false }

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

// Only a gh command, or a git command, whose credential helper is gh's, is
// given the token, by its name or its path, and only when there's one to
// give; gh auth's, which look after gh's own sign-in, and every other
// program's run as they were.
func TestAuthedGivesGHAndGitTheToken(t *testing.T) {
	for _, tc := range []struct {
		name  string
		token gh.Token
		cmd   runner.Command
		want  []string
	}{
		{"gh, by its name", has(token), runner.Command{Name: "gh", Args: []string{"extension", "list"}}, []string{token}},
		{"gh, by its path", has(token), runner.Command{Name: "/opt/homebrew/bin/gh", Args: []string{"extension", "list"}}, []string{token}},
		{"gh auth", has(token), runner.Command{Name: "gh", Args: []string{"auth", "status", "--hostname", "github.com"}}, nil},
		{"gh auth's token", has(token), runner.Command{Name: "gh", Args: []string{"auth", "token"}, Secret: true}, nil},
		{"git, by its name", has(token), runner.Command{Name: "git", Args: []string{"push"}}, []string{token}},
		{"git, by its path", has(token), runner.Command{Name: "/usr/bin/git", Args: []string{"fetch"}}, []string{token}},
		{"another program", has(token), runner.Command{Name: "ssh", Args: []string{"-T", "git@github.com"}}, nil},
		{"a program named like gh", has(token), runner.Command{Name: "ghostty"}, nil},
		{"a program named like git", has(token), runner.Command{Name: "gitk"}, nil},
		{"gh, with no token to give", none, runner.Command{Name: "gh", Args: []string{"extension", "list"}}, nil},
		{"git, with no token to give", none, runner.Command{Name: "git", Args: []string{"push"}}, nil},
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
	fake.On("gh", "extension", "list")
	value, ok := "", false
	r := gh.Authed(fake, func(context.Context) (string, bool) { return value, ok })
	cmd := runner.Command{Name: "gh", Args: []string{"extension", "list"}}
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
// hide; and, with runner.Hidden beneath, as kit runs gh and git, it's
// hidden in all the command gives back: each line it prints as it runs,
// its output, and its errors.
func TestAuthedKeepsTheTokenSecret(t *testing.T) {
	for _, cmd := range []runner.Command{{Name: "gh", Args: []string{"api", "user"}}, {Name: "git", Args: []string{"push"}}} {
		t.Run(cmd.Name, func(t *testing.T) {
			fake := runnertest.New(t)
			fake.On(cmd.Name, cmd.Args...).Prints("hello " + token + "\n").PrintsToStderr("as " + token + "\n")
			var secrets, lines []string
			observed := runner.Observed(fake, func(ctx context.Context, _ runner.Report) { secrets = runner.SecretValues(ctx) }, time.Now)
			cmd.Lines = func(line string) { lines = append(lines, line) }
			res, err := gh.Authed(runner.Hidden(observed), has(token)).Run(t.Context(), cmd)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(secrets, []string{token}) {
				t.Errorf("the command's secrets are %q, want the token", secrets)
			}
			if want := []string{"hello [redacted]", "as [redacted]"}; !slices.Equal(lines, want) {
				t.Errorf("its lines were %q, want %q", lines, want)
			}
			if string(res.Stdout) != "hello [redacted]\n" || string(res.Stderr) != "as [redacted]\n" {
				t.Errorf("it printed %q, %q; want the token hidden", res.Stdout, res.Stderr)
			}
		})
	}
}

// Only the token's exact value is hidden: output only shaped like a token,
// as an extension named for one, comes back as gh printed it, for what
// parses it.
func TestAuthedHidesTheTokenAlone(t *testing.T) {
	const listed = "gh token\tsomeone-else/gh-token\tv2.0.4\n"
	fake := runnertest.New(t)
	fake.On("gh", "extension", "list").Prints(listed)
	res, err := gh.Authed(runner.Hidden(fake), has(token)).Run(t.Context(), runner.Command{Name: "gh", Args: []string{"extension", "list"}})
	if err != nil || string(res.Stdout) != listed {
		t.Errorf("Run() = %q, %v; want %q", res.Stdout, err, listed)
	}
}

// What a command whose output is a secret prints is its caller's to keep,
// as the token it asked for.
func TestAuthedLeavesASecretsOutput(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("gh", "secret", "show").Prints(token + "\n")
	res, err := gh.Authed(runner.Hidden(fake), has(token)).Run(t.Context(), runner.Command{Name: "gh", Args: []string{"secret", "show"}, Secret: true})
	if err != nil || string(res.Stdout) != token+"\n" {
		t.Errorf("Run() = %q, %v; want its output as it printed it", res.Stdout, err)
	}
}

// A failing gh's error never holds the token, whole or cut short where its
// last line's cut, and is still what it was: its ExitError, with its code,
// and what it wraps.
func TestAuthedHidesTheTokenInItsErrors(t *testing.T) {
	long := strings.Repeat("x", 195) + token
	for _, tc := range []struct {
		name   string
		script func(s *runnertest.Script)
		is     error
	}{
		{"its exit", func(s *runnertest.Script) {
			s.Exits(4).PrintsToStderr("first, " + token + "\nsigned in with " + token + "\n")
		}, nil},
		{"its last line, cut short", func(s *runnertest.Script) { s.Exits(4).PrintsToStderr(long + "\n") }, nil},
		{"an exit joined to another error", func(s *runnertest.Script) {
			s.Fails(errors.Join(runner.NewExitError("gh repo view", 4, []byte(long+"\n")), runner.ErrAnsweredLate))
		}, runner.ErrAnsweredLate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := runnertest.New(t)
			tc.script(fake.On("gh", "repo", "view"))
			_, err := gh.Authed(runner.Hidden(fake), has(token)).Run(t.Context(), runner.Command{Name: "gh", Args: []string{"repo", "view"}})
			exit, ok := errors.AsType[*runner.ExitError](err)
			if !ok || exit.Code != 4 {
				t.Fatalf("error = %v, want gh's exit 4", err)
			}
			for _, said := range []string{err.Error(), exit.Stderr, exit.FullStderr} {
				if strings.Contains(said, token[:5]) {
					t.Errorf("error says %q; want the token hidden", said)
				}
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("error = %v, want it still %v", err, tc.is)
			}
		})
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
