// Package gh is what kit knows of GitHub's CLI as every command of it kit
// runs shares: the variable gh reads its token from, and the runner that
// gives each gh command the token kit-config keeps for it, so gh needs no
// sign-in of its own.
package gh

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/leeovery/kit/internal/redact"
	"github.com/leeovery/kit/internal/runner"
)

// Program is GitHub's CLI.
const Program = "gh"

// TokenVariable is the variable gh reads a token from, over any sign-in of
// its own.
const TokenVariable = "GH_TOKEN"

// SignedOutHint is how to give gh a sign-in without one of its own, for
// what says gh has none.
const SignedOutHint = "run gh auth login, or declare its token as a " + TokenVariable + " secret"

// Token is the token gh's commands are given, read in ctx as each starts:
// false when there's none to give.
type Token func(ctx context.Context) (value string, ok bool)

// Authed returns r with each gh command run with token's value in
// TokenVariable, set as a secret (runner.WithSecretEnv), and hidden in all
// the command gives back: the lines it prints as it runs, its output (but
// a secret's, as gh auth token's), and its error. gh auth's commands, which
// look after gh's own sign-in, run without it, as the token would win over
// that sign-in; so does every other program, and gh when token has none.
func Authed(r runner.Runner, token Token) runner.Runner {
	return authed{runner: r, token: token}
}

type authed struct {
	runner runner.Runner
	token  Token
}

// given is ctx with token's value set for cmd, when cmd is gh's, other than
// gh auth's, and token has one; the value, or "".
func (a authed) given(ctx context.Context, cmd runner.Command) (context.Context, string) {
	if filepath.Base(cmd.Name) != Program || len(cmd.Args) > 0 && cmd.Args[0] == "auth" {
		return ctx, ""
	}
	value, ok := a.token(ctx)
	if !ok || value == "" {
		return ctx, ""
	}
	return runner.WithSecretEnv(ctx, TokenVariable+"="+value), value
}

func (a authed) Find(name string) (string, error) { return runner.Find(a.runner, name) }

func (a authed) Has(name string) bool { return runner.Has(a.runner, name) }

func (a authed) Environ(ctx context.Context, cmd runner.Command) ([]string, bool) {
	ctx, _ = a.given(ctx, cmd)
	return runner.Environ(ctx, a.runner, cmd)
}

func (a authed) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	ctx, value := a.given(ctx, cmd)
	if value == "" {
		return a.runner.Run(ctx, cmd)
	}
	if lines := cmd.Lines; lines != nil {
		cmd.Lines = func(line string) { lines(redact.Text(line, value)) }
	}
	res, err := a.runner.Run(ctx, cmd)
	res.Stderr = []byte(redact.Text(string(res.Stderr), value))
	if !cmd.Secret {
		res.Stdout = []byte(redact.Text(string(res.Stdout), value))
	}
	return res, hide(err, value)
}

// hide is err with value hidden in it. An ExitError in it is copied, its
// last line taken again from what it printed once that's hidden, so a value
// cut short there can't show its start; an error wrapping one says its
// copy's words, and finds the copy first (errors.As), the rest still in it.
func hide(err error, value string) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	if exit, ok := errors.AsType[*runner.ExitError](err); ok {
		hidden := runner.NewExitError(exit.Command, exit.Code, []byte(redact.Text(exit.FullStderr, value)))
		if error(exit) == err {
			return hidden
		}
		text = strings.ReplaceAll(text, exit.Error(), hidden.Error())
		return hiddenError{text: redact.Text(text, value), errs: []error{hidden, err}}
	}
	if redacted := redact.Text(text, value); redacted != text {
		return hiddenError{text: redacted, errs: []error{err}}
	}
	return err
}

// hiddenError is an error said with a secret hidden, wrapping what it
// hides it in.
type hiddenError struct {
	text string
	errs []error
}

func (e hiddenError) Error() string   { return e.text }
func (e hiddenError) Unwrap() []error { return e.errs }
