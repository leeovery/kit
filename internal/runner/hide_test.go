package runner_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

const secret = "plain-words-value"

// cut is a last line long enough that an ExitError cuts it short in the
// secret, leaving its start.
var cut = strings.Repeat("x", 195) + secret + "\n"

// Hide replaces a secret's exact value alone, the longest first: text
// shaped like a token, as a GitHub extension named for one, is left as it
// was, for what parses it.
func TestHide(t *testing.T) {
	for _, tc := range []struct {
		text    string
		secrets []string
		want    string
	}{
		{"as " + secret + ", twice " + secret, []string{secret, ""}, "as [redacted], twice [redacted]"},
		{"gh token\tsomeone-else/gh-token\tv2.0.4", []string{secret}, "gh token\tsomeone-else/gh-token\tv2.0.4"},
		{"bearer abcdefghijklmnopqrstuvwxyz", []string{secret}, "bearer abcdefghijklmnopqrstuvwxyz"},
		{"abcdef and abc", []string{"abc", "abcdef"}, "[redacted] and [redacted]"},
		{"one and two", []string{"one", "two"}, "[redacted] and [redacted]"},
	} {
		if got := runner.Hide(tc.text, tc.secrets...); got != tc.want {
			t.Errorf("Hide(%q, %q) = %q, want %q", tc.text, tc.secrets, got, tc.want)
		}
	}
}

// exit is the error of brew failing with code 4, having printed stderr.
func exit(stderr string) *runner.ExitError {
	return runner.NewExitError("brew install tool", 4, []byte(stderr))
}

// HideIn hides the secrets through all an error wraps or joins: every
// ExitError in it made again, whole even where its last line cut a secret
// short, its command hidden too; and the error still is what it was:
// ExitErrors with their codes, and what it wraps.
func TestHideIn(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct {
		name    string
		err     error
		secrets []string
		exits   int
		is      error
	}{
		{"an exit", exit("first, " + secret + "\nas " + secret + "\n"), []string{secret}, 1, nil},
		{"its last line, cut short", exit(cut), []string{secret}, 1, nil},
		{"its command", runner.NewExitError("tool --token "+secret, 4, nil), []string{secret}, 1, nil},
		{"wrapped", fmt.Errorf("couldn't install tool: %w", exit(cut)), []string{secret}, 1, nil},
		{"joined", errors.Join(exit(cut), runner.ErrAnsweredLate), []string{secret}, 1, runner.ErrAnsweredLate},
		{"two joined", errors.Join(exit("first\n"), exit(cut)), []string{secret}, 2, nil},
		{"nested", fmt.Errorf("couldn't: %w", errors.Join(other, fmt.Errorf("tap: %w", exit(cut)), exit(cut))), []string{secret}, 2, other},
		{"two secrets", errors.Join(exit(cut), exit("as two-value\n")), []string{"two-value", secret}, 2, nil},
		{"one within another", exit(strings.Repeat("x", 196) + "plain-words\n" + cut), []string{"plain-words", secret}, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runner.HideIn(tc.err, tc.secrets...)
			var said []string
			n := 0
			for e := range all(err) {
				if x, ok := e.(*runner.ExitError); ok {
					n++
					if x.Code != 4 {
						t.Errorf("an exit's code is %d, want 4", x.Code)
					}
					said = append(said, x.Command, x.Stderr, x.FullStderr)
				}
			}
			if n != tc.exits {
				t.Errorf("HideIn() holds %d ExitErrors, want %d", n, tc.exits)
			}
			for _, s := range append(said, err.Error()) {
				for _, sec := range tc.secrets {
					if strings.Contains(s, sec[:5]) {
						t.Errorf("HideIn() says %q; want no start of %q", s, sec)
					}
				}
			}
			if _, ok := errors.AsType[*runner.ExitError](err); !ok {
				t.Errorf("HideIn() = %v, want an ExitError in it", err)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("HideIn() = %v, want it still %v", err, tc.is)
			}
		})
	}
	plain := errors.New("brew: not found")
	if err := runner.HideIn(plain, secret); err != plain {
		t.Errorf("HideIn() of an error without the secret = %v, want it as it was", err)
	}
	if err := runner.HideIn(fmt.Errorf("asked with %s: %w", secret, plain), secret); err.Error() != "asked with [redacted]: brew: not found" || !errors.Is(err, plain) {
		t.Errorf("HideIn() = %v, want the secret hidden and what it wraps kept", err)
	}
}

// all are err and every error it wraps or joins, through all of it.
func all(err error) func(yield func(error) bool) {
	return func(yield func(error) bool) {
		var walk func(error) bool
		walk = func(e error) bool {
			if e == nil {
				return true
			}
			if !yield(e) {
				return false
			}
			switch u := e.(type) {
			case interface{ Unwrap() []error }:
				for _, inner := range u.Unwrap() {
					if !walk(inner) {
						return false
					}
				}
			case interface{ Unwrap() error }:
				return walk(u.Unwrap())
			}
			return true
		}
		walk(err)
	}
}

// Hidden hides the secrets a command's context sets in all it gives back:
// each line as it prints it, its output (but a secret's), and its error;
// a command with none set runs as it was.
func TestHidden(t *testing.T) {
	for _, tc := range []struct {
		name      string
		secrets   []string
		cmdSecret bool
		lines     []string
		stdout    string
	}{
		{"with a secret", []string{"TOKEN=" + secret}, false, []string{"got [redacted]", "as [redacted]"}, "got [redacted]\n"},
		{"its output a secret", []string{"TOKEN=" + secret}, true, []string{"got [redacted]", "as [redacted]"}, "got " + secret + "\n"},
		{"with none", nil, false, []string{"got " + secret, "as " + secret}, "got " + secret + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := runnertest.New(t)
			fake.On("brew", "update").Prints("got " + secret + "\n").PrintsToStderr("as " + secret + "\n").Exits(1)
			var lines []string
			ctx := runner.WithSecretEnv(context.Background(), tc.secrets...)
			cmd := runner.Command{Name: "brew", Args: []string{"update"}, Secret: tc.cmdSecret, Lines: func(l string) { lines = append(lines, l) }}
			res, err := runner.Hidden(fake).Run(ctx, cmd)
			if !slices.Equal(lines, tc.lines) {
				t.Errorf("its lines were %q, want %q", lines, tc.lines)
			}
			if string(res.Stdout) != tc.stdout {
				t.Errorf("its output is %q, want %q", res.Stdout, tc.stdout)
			}
			hidden := tc.secrets != nil
			if strings.Contains(string(res.Stderr), secret) == hidden || strings.Contains(err.Error(), secret) == hidden {
				t.Errorf("its errors are %q and %v; want the secret hidden: %t", res.Stderr, err, hidden)
			}
		})
	}
}
