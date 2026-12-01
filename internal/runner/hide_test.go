package runner_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/runner"
)

const secret = "plain-words-value"

// Hide replaces a secret's exact value alone: text shaped like a token, as a
// GitHub extension named for one, is left as it was, for what parses it.
func TestHideReplacesASecretsValueAlone(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"as " + secret + ", twice " + secret, "as [redacted], twice [redacted]"},
		{"gh token\tsomeone-else/gh-token\tv2.0.4", "gh token\tsomeone-else/gh-token\tv2.0.4"},
		{"bearer abcdefghijklmnopqrstuvwxyz", "bearer abcdefghijklmnopqrstuvwxyz"},
	} {
		if got := runner.Hide(tc.text, secret, ""); got != tc.want {
			t.Errorf("Hide(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// HideIn hides a secret in an error, whole even where an ExitError's last
// line cut it short, and keeps what the error is: its ExitError, with its
// code, and what it wraps.
func TestHideInHidesASecretInAnError(t *testing.T) {
	long := strings.Repeat("x", 195) + secret + "\n"
	for _, tc := range []struct {
		name string
		err  error
		is   error
	}{
		{"an exit", runner.NewExitError("brew install tool", 4, []byte("first, "+secret+"\nas "+secret+"\n")), nil},
		{"its last line, cut short", runner.NewExitError("brew install tool", 4, []byte(long)), nil},
		{"an exit wrapped", fmt.Errorf("couldn't install tool: %w", runner.NewExitError("brew install tool", 4, []byte(long))), nil},
		{"an exit joined", errors.Join(runner.NewExitError("brew install tool", 4, []byte(long)), runner.ErrAnsweredLate), runner.ErrAnsweredLate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runner.HideIn(tc.err, secret)
			exit, ok := errors.AsType[*runner.ExitError](err)
			if !ok || exit.Code != 4 {
				t.Fatalf("HideIn() = %v, want the exit 4", err)
			}
			for _, said := range []string{err.Error(), exit.Stderr, exit.FullStderr} {
				if strings.Contains(said, secret[:5]) {
					t.Errorf("HideIn() says %q; want no start of the secret", said)
				}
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
