package cli

import (
	"slices"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/gh"
	"github.com/leeovery/kit/internal/kind/secret"
)

// ghToken is the token kit's gh commands are given (gh.Authed), read as
// each starts, so one synced earlier in the run counts: the value
// ~/.secrets.zsh holds for gh's variable, once kit-config declares that
// secret for this Mac, in the shared file or its own. None before then,
// or when the config, the Mac's name, the file or the value isn't there
// yet, as on a Mac kit's still setting up: gh signs in its own way then.
func (a *app) ghToken() (string, bool) {
	dirs, err := a.dirs()
	if err != nil {
		return "", false
	}
	cfg, err := a.loadConfig(dirs)
	if err != nil {
		return "", false
	}
	machine, err := config.ReadMachine(dirs.State)
	if err != nil || !cfg.Knows(machine) {
		return "", false
	}
	list, err := cfg.List(secretKind, machine)
	if err != nil || !slices.Contains(list.Names(), gh.TokenVariable) {
		return "", false
	}
	home, err := a.HomeDir()
	if err != nil {
		return "", false
	}
	value, ok, err := secret.Variable(home, gh.TokenVariable)
	return value, ok && err == nil
}
