// Package gh is what kit knows of GitHub's CLI as every command of it kit
// runs shares: the variable gh reads its token from, and the runner that
// gives each gh command the token kit-config keeps for it, so gh needs no
// sign-in of its own.
package gh

import (
	"context"
	"path/filepath"

	"github.com/leeovery/kit/internal/redact"
	"github.com/leeovery/kit/internal/runner"
)

// Program is GitHub's CLI.
const Program = "gh"

// TokenVariable is the variable gh reads a token from, over any sign-in of
// its own.
const TokenVariable = "GH_TOKEN"

// Token is the token gh's commands are given, read as each starts: false
// when there's none to give.
type Token func() (value string, ok bool)

// Authed returns r with each gh command run with token's value in
// TokenVariable, set as a secret (runner.WithSecretEnv), so it's hidden in
// everything said of the command, its error included; every other command,
// and a gh command when token has none, runs as r runs it.
func Authed(r runner.Runner, token Token) runner.Runner {
	return authed{runner: r, token: token}
}

type authed struct {
	runner runner.Runner
	token  Token
}

// given is ctx with token's value set for cmd, when cmd is gh's and token
// has one; the value, or "".
func (a authed) given(ctx context.Context, cmd runner.Command) (context.Context, string) {
	if filepath.Base(cmd.Name) != Program {
		return ctx, ""
	}
	value, ok := a.token()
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
	res, err := a.runner.Run(ctx, cmd)
	if exit, ok := err.(*runner.ExitError); ok && value != "" {
		hidden := *exit
		hidden.Stderr, hidden.FullStderr = redact.Text(exit.Stderr, value), redact.Text(exit.FullStderr, value)
		return res, &hidden
	}
	return res, err
}
