package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/steps"
)

// lineKinds are the sections of lines that aren't kinds, by their commands'
// names: those of your own, checks, jobs, steps by hand and steps of your
// own; and the backup tools a Mac uses.
var lineKinds = map[string]string{
	"check":       config.ChecksKind,
	"hourly":      config.HourlyKind,
	"nightly":     config.NightlyKind,
	"manual":      config.ManualKind,
	stepCommand:   config.StepsKind,
	backupCommand: config.BackupsKind,
}

// nightlyVerbs are kit nightly's commands: names no nightly job can take,
// as kit nightly runs jobs by name.
var nightlyVerbs = []string{"add", "remove", "at"}

// addLine declares a check, a job or a step by hand: args are its name, for
// a step by hand what to do, then its command, which starts at dash, where
// the -- was (-1 for none). A check runs once, and a step by hand's command
// too, to say how it stands.
func (a *app) addLine(ctx context.Context, r *run, name string, args []string, dash int, opts addOptions) error {
	kind := lineKinds[name]
	usage := "kit " + name + " " + lineUsage(name)
	var value string
	var err error
	switch {
	case kind == config.NightlyKind && len(args) > 0 && slices.Contains(nightlyVerbs, args[0]):
		return fmt.Errorf("a nightly job can't be named %s: kit nightly %s is the command", args[0], args[0])
	case opts.shared && len(args) == 1 && dash < 0 && opts.group == "":
		if value, err = r.movedValue(kind, args[0], usage); err != nil {
			return err
		}
	case kind == config.ManualKind && (len(args) < 2 || dash >= 0 && (dash != 2 || len(args) == 2) || dash < 0 && len(args) != 2):
		return errors.New("say it as " + usage)
	case kind == config.ManualKind:
		value = config.Quote(args[1])
		if opts.group != "" {
			value += " --group " + config.Quote(opts.group)
		}
		if dash >= 0 {
			value += " --test " + quoteAll(args[2:])
		}
	case len(args) < 2 || dash != 1:
		return errors.New("say it as " + usage)
	default:
		value = "-- " + quoteAll(args[1:])
	}
	scope := r.scope(opts.shared)
	entry := config.Entry{Name: args[0], Value: value, Note: opts.note}
	if kind == config.ManualKind {
		if _, err := steps.ParseManual(r.homeDir, entry); err != nil {
			return err
		}
	}
	c := startChanges(r, args[:1])
	c.step(ctx, args[0], func(ctx context.Context) check.Result {
		said, err := c.declare(kind, scope, entry)
		if err != nil {
			return check.Result{State: check.Failed, Reason: err.Error()}
		}
		says := []string{"declared in " + scope + said}
		switch kind {
		case config.ChecksKind:
			says = append(says, a.tryCheck(ctx, r, scope, entry))
		case config.ManualKind:
			if m, err := steps.ParseManual(r.homeDir, entry); err == nil && m.Command != nil {
				res, err := r.run.Run(ctx, *m.Command)
				if steps.Outcome(*m.Command, res, err) == "" {
					says = append(says, "done already")
				} else {
					says = append(says, "not done yet")
				}
			}
		}
		return check.Result{State: check.OK}.Saying(says...)
	})
	c.sync(ctx, commitMessage("add", name, args[:1], r.machine, opts.note))
	return c.finish()
}

// tryCheck runs a check just declared in scope, saying how it stands.
func (a *app) tryCheck(ctx context.Context, r *run, scope string, e config.Entry) string {
	e.Scope = scope
	cmd, err := steps.OwnCommand(r.homeDir, r.cfg.Dir, e, 0)
	if err != nil {
		return err.Error()
	}
	res, err := r.run.Run(ctx, cmd)
	if what := steps.Outcome(cmd, res, err); what != "" {
		return "it fails now: " + what
	}
	return "it passes now"
}

// quoteAll is words as a line holds them, each quoted as a shell would need.
func quoteAll(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = config.Quote(w)
	}
	return strings.Join(quoted, " ")
}

// removeStepFolders removes the folders of the step of your own called
// name, in each of scopes, noting each changed.
func removeStepFolders(c *changes, scopes []string, name string) error {
	for _, scope := range scopes {
		folder := config.StepFolder(scope, name)
		if err := os.RemoveAll(filepath.Join(c.run.cfg.Dir, folder)); err != nil {
			return err
		}
		c.changed(folder)
	}
	return nil
}

// removeLines takes checks, jobs, steps by hand or steps of your own out of
// this Mac's declarations, and the shared ones with shared: a step of your
// own's folder with it.
func (a *app) removeLines(ctx context.Context, r *run, name string, names []string, shared bool) error {
	kind := lineKinds[name]
	c := startChanges(r, names)
	for _, n := range names {
		c.step(ctx, n, func(context.Context) check.Result {
			from, err := c.undeclareHere(kind, n, shared)
			if kind == config.StepsKind {
				if folderErr := removeStepFolders(c, from, n); err == nil {
					err = folderErr
				}
			}
			if err != nil {
				return check.Result{State: check.Failed, Reason: err.Error()}
			}
			if len(from) == 0 {
				return check.Result{State: check.Failed, Reason: n + " isn't declared for this Mac"}
			}
			return check.Result{State: check.OK, Summary: "out of " + strings.Join(from, " and ")}
		})
	}
	c.sync(ctx, commitMessage("remove", name, names, r.machine, ""))
	return c.finish()
}
