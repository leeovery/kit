package cli

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/event"
	"github.com/leeovery/kit/internal/gh"
	"github.com/leeovery/kit/internal/kind/secret"
)

// ghToken is the token kit's gh and git commands are given (gh.Authed),
// read in ctx as each starts, so one synced earlier in the run counts: the
// value ~/.secrets.zsh holds for gh's variable, once kit-config declares
// that secret for this Mac, in the shared file or its own. None before
// then, as on a Mac kit's still setting up: gh signs in its own way. None,
// too, when the config, its secrets or the file won't read, the run's log
// told why once, not at every command.
func (a *app) ghToken() gh.Token {
	var told sync.Once
	return func(ctx context.Context) (string, bool) {
		value, ok, err := a.declaredGHToken()
		if err != nil {
			told.Do(func() {
				event.Log(ctx, event.Logged{Line: "gh and git run without " + gh.TokenVariable + ": " + err.Error(), Alert: true})
			})
		}
		return value, ok && err == nil
	}
}

// declaredGHToken is ghToken's value: ok is false, with no error, when
// there's none yet to give.
func (a *app) declaredGHToken() (value string, ok bool, err error) {
	dirs, err := a.dirs()
	if err != nil {
		return "", false, err
	}
	cfg, err := a.loadConfig(dirs)
	if errors.Is(err, config.ErrNoConfig) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	machine, err := config.ReadMachine(dirs.State)
	if err != nil || !cfg.Knows(machine) {
		return "", false, err
	}
	list, err := cfg.List(secretKind, machine)
	if err != nil || !slices.Contains(list.Names(), gh.TokenVariable) {
		return "", false, err
	}
	home, err := a.HomeDir()
	if err != nil {
		return "", false, err
	}
	return secret.Variable(home, gh.TokenVariable)
}
