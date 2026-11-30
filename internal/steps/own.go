package steps

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/tilde"
)

// OwnName names the step of the user's own checks.
const OwnName = "checks"

// ownTimeout is how long one of the user's checks may take.
const ownTimeout = time.Minute

// Own runs the user's own checks, as their [checks] lines declare them: a
// name, then -- and a command. The contract: exit 0 when all's well;
// otherwise the first line it prints says what's wrong. A ~ starting the
// command is the home; it runs in the folder of the declarations file
// declaring it, in the config repository at configDir. A path a line names
// in a Mac's folder other than machine's needs attention, though the check
// still runs.
func Own(run runner.Runner, home, configDir, machine string, list config.List) engine.Step {
	return engine.Step{
		Name: OwnName, Title: "Your checks", Area: AreaChecks,
		Check: func(ctx context.Context) check.Result {
			var problems [][3]string
			var strays []check.Item
			for _, e := range list.Entries {
				what, cmd := own(ctx, run, home, configDir, e)
				if what != "" {
					problems = append(problems, [3]string{e.Name, e.Name + ": " + what, "your check, " + e.Pos()})
				}
				for _, s := range Strays(configDir, machine, cmd) {
					strays = append(strays, s.Item(OwnName+":"+e.Name, e))
				}
			}
			summary := fmt.Sprintf("%d checks, all passing", len(list.Entries))
			if len(list.Entries) == 1 {
				summary = "1 check, passing"
			}
			res := check.Result{State: check.OK, Summary: summary, Glance: summary}
			if len(problems) > 0 {
				res = problem(OwnName, fmt.Sprintf("%d of %d failing", len(problems), len(list.Entries)), problems...)
			}
			if len(strays) > 0 {
				res.State, res.Glance, res.Items = check.Attention, "", append(res.Items, strays...)
			}
			return res
		},
	}
}

// own runs the check e declares, saying what's wrong: "" when all's well;
// and the command it ran, none when its line has none.
func own(ctx context.Context, run runner.Runner, home, configDir string, e config.Entry) (string, runner.Command) {
	cmd, err := OwnCommand(home, configDir, e, ownTimeout)
	if err != nil {
		return err.Error(), cmd
	}
	res, err := run.Run(ctx, cmd)
	return Outcome(cmd, res, err), cmd
}

// OwnCommand is the command a line of the user's own, e, declares after its
// name: -- then the command, a word starting ~/ starting at the home, as a
// shell has it. It runs in the folder of the declarations file declaring
// it, in the config repository at configDir, so a relative path, as in
// jobs/go-cache, is that folder's file.
func OwnCommand(home, configDir string, e config.Entry, timeout time.Duration) (runner.Command, error) {
	words, err := config.Words(e.Value)
	if err != nil || len(words) < 2 || words[0] != "--" {
		return runner.Command{}, errors.New("its line isn't a name, then -- and a command")
	}
	words = words[1:]
	for i, w := range words {
		words[i] = tilde.Expand(home, w)
	}
	return runner.Command{Name: words[0], Args: words[1:], Dir: filepath.Join(configDir, e.Scope), Timeout: timeout}, nil
}

// Stray is a path a line of the user's own names in another Mac's folder
// of the config repository: copied with that Mac's folder, the line still
// runs the first Mac's file, and fails once that folder's gone.
type Stray struct {
	// Path is where it is in the config repository, as in
	// laptop/jobs/go-cache; Instead is the same path within that Mac's
	// folder, as in jobs/go-cache, as the line could say it.
	Path, Instead string
}

// Strays are the paths cmd, a line of the user's own on machine, names in
// another Mac's folder of the config repository at configDir: a relative
// one as it runs, from the folder it runs in.
func Strays(configDir, machine string, cmd runner.Command) []Stray {
	if cmd.Name == "" {
		return nil
	}
	var strays []Stray
	for _, w := range slices.Concat([]string{cmd.Name}, cmd.Args) {
		if !filepath.IsAbs(w) {
			w = filepath.Join(cmd.Dir, w)
		}
		rel, err := filepath.Rel(configDir, w)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		folder, within, ok := strings.Cut(rel, string(filepath.Separator))
		if ok && folder != config.Shared && folder != machine {
			strays = append(strays, Stray{Path: rel, Instead: within})
		}
	}
	return strays
}

// Item is the stray as kit status says it: an item, its id within id,
// named for e, the line naming it.
func (s Stray) Item(id string, e config.Entry) check.Item {
	return check.Item{
		ID: id + ":" + s.Path, State: Problem,
		Name:   e.Name + ": " + s.Path + " is in another Mac's folder",
		Detail: e.Pos() + " can say " + s.Instead + ", which runs from " + e.Scope + "/",
	}
}

// Outcome says what's wrong with a command of the user's own, as it ran:
// "" when it exited 0; else the first line it printed.
func Outcome(cmd runner.Command, res runner.Result, err error) string {
	_, exited := errors.AsType[*runner.ExitError](err)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, runner.ErrNotFound):
		return filepath.Base(cmd.Name) + " isn't there"
	case !exited:
		return "it didn't finish: " + err.Error()
	}
	for _, out := range [][]byte{res.Stdout, res.Stderr} {
		if line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); line != "" {
			return strings.TrimSpace(line)
		}
	}
	return fmt.Sprintf("it exited %d, saying nothing", res.ExitCode)
}
