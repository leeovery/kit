package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/apps"
	"github.com/leeovery/kit/internal/ask"
	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/event"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/look"
	"github.com/leeovery/kit/internal/prefs"
)

// tiedLine is a line of kit-config's there for an app alone, which removing
// the app finds: its entry, in its tier's section, and why it's tied; of,
// the name of what installed the app, as removing names it; and first,
// whether it's taken off while the app's still there, as its kind's things
// are applied after the app's (Descriptor's After), as a login item is.
type tiedLine struct {
	tier
	entry config.Entry
	why   string
	of    string
	first bool
}

// id is what its step's called: its kind and its name, as reconcile's items
// are.
func (t tiedLine) id() string { return t.kind + ":" + t.entry.Name }

// shown is the line as the question lists it: its section, the line as
// written, and why it's tied.
func (t tiedLine) shown() string {
	return "[" + t.entry.Section + "] " + strings.TrimSpace(t.entry.Name+" "+t.entry.Value) + " · " + t.why
}

// remove takes the line off the Mac, as its kind's remove does, and out of
// this Mac's declarations, and the shared ones with shared.
func (t tiedLine) remove(ctx context.Context, r *run, c *changes, shared bool) check.Result {
	if t.k != nil {
		return removeOne(ctx, r, c, t.k, t.entry.Name, shared, nil)
	}
	from, err := c.undeclareHere(t.kind, t.entry.Name, shared)
	if err != nil {
		return check.Result{State: check.Failed, Reason: err.Error()}
	}
	return check.Result{State: check.OK, Summary: "out of " + strings.Join(from, " and ")}
}

// tier is a section of lines that can be there for one app alone: of the
// kind called kind, how one's tied to an app, and the kind that takes one
// off the Mac, nil for none.
type tier struct {
	kind string
	tied func(apps.App, config.Entry) string
	k    kind.Kind
}

// tiers are the sections of lines that can be there for one app alone: the
// kinds' that say so (kind.Tied), in pipeline order, then kit prefs' files,
// keys and apps.
func (r *run) tiers() []tier {
	var all []tier
	for _, name := range r.allKinds {
		if t, ok := r.kindsByName[name].(kind.Tied); ok {
			all = append(all, tier{kind: name, tied: t.TiedTo, k: r.kindsByName[name]})
		}
	}
	files := func(app apps.App, e config.Entry) string { return prefs.FileTiedTo(r.homeDir, app, e) }
	return append(all,
		tier{kind: config.PrefsFilesKind, tied: files},
		tier{kind: config.PrefsKeysKind, tied: prefs.KeysTiedTo},
		tier{kind: config.PrefsAppsKind, tied: prefs.AppsTiedTo})
}

// tieable are the lines of the tiers that removing could take out: this
// Mac's own, and, with shared, the shared file's.
func (r *run) tieable(shared bool) ([]tiedLine, error) {
	var lines []tiedLine
	for _, t := range r.tiers() {
		list, err := r.cfg.List(t.kind, r.machine)
		if err != nil {
			return nil, err
		}
		for _, e := range list.Entries {
			if e.Scope == r.machine || shared && e.Scope == config.Shared {
				lines = append(lines, tiedLine{tier: t, entry: e})
			}
		}
	}
	return lines, nil
}

// tiedTo are those of lines there for one of the apps alone, each saying
// why, but those in taken.
func tiedTo(lines []tiedLine, found []apps.App, taken []tiedLine) []tiedLine {
	var tied []tiedLine
	for _, l := range lines {
		if slices.ContainsFunc(taken, func(t tiedLine) bool { return t.id() == l.id() }) {
			continue
		}
		for _, app := range found {
			if l.why = l.tied(app, l.entry); l.why != "" {
				tied = append(tied, l)
				break
			}
		}
	}
	return tied
}

// tiedLines settles, before anything's uninstalled, which lines kit-config
// has for the apps names install alone come out with them: those of this
// Mac's, and the shared file's with --shared, as opts say, else as the
// person answers at a terminal, asked once for each of names that has any
// and that removing would uninstall (not one refused, as declared for every
// Mac without --shared). Without a terminal to ask at, it's refused, naming
// the flags that answer.
func (a *app) tiedLines(ctx context.Context, r *run, k kind.Kind, names []string, opts removeOptions) ([]tiedLine, error) {
	installer, ok := k.(kind.AppInstaller)
	if !ok || opts.keepLines || len(names) == 0 {
		return nil, nil
	}
	lines, err := r.tieable(opts.shared)
	if err != nil || len(lines) == 0 {
		return nil, err
	}
	var taking []tiedLine
	for _, name := range names {
		if shared, err := declaredShared(r, k.Name(), name); err != nil || shared && !opts.shared {
			continue
		}
		found, err := installer.AppsOf(ctx, name)
		if err != nil || len(found) == 0 {
			// Not knowing its apps, kit finds nothing tied to them.
			continue
		}
		tied := tiedTo(lines, found, taking)
		if len(tied) == 0 {
			continue
		}
		for i := range tied {
			tied[i].of = name
			tied[i].first = tied[i].k != nil && slices.Contains(descriptorOf(tied[i].k).After, k.Name())
		}
		take, err := a.takingOut(ctx, appsNamed(found), tied, opts.removeLines)
		if err != nil {
			return nil, err
		}
		if take {
			taking = append(taking, tied...)
		}
	}
	return taking, nil
}

// appsNamed is the apps found, by their names, in a sentence.
func appsNamed(found []apps.App) string {
	names := make([]string, len(found))
	for i, app := range found {
		names[i] = app.Name()
	}
	return look.InWords(names)
}

// takingOut settles whether the lines tied to the app called app come out
// with it: as removeLines says, else, at a terminal, as the person answers;
// else it's refused, naming the flags that answer.
func (a *app) takingOut(ctx context.Context, app string, tied []tiedLine, removeLines bool) (bool, error) {
	if removeLines {
		return true, nil
	}
	if !a.pretty(a.Stdout) {
		return false, fmt.Errorf("kit-config has lines for %s alone (%s): --remove-lines takes them out too, --keep-lines keeps them", app, strings.Join(tiedIDs(tied), ", "))
	}
	shown := make([]string, len(tied))
	for i, t := range tied {
		shown[i] = t.shown()
	}
	i, err := a.Choose(ctx, ask.Question{
		About:   look.Row{State: look.NeedsYou, Name: app + "'s lines in kit-config"},
		More:    shown,
		Answers: []look.Choice{{Label: "Keep them", Does: "as they are"}, {Label: "Remove them", Does: "each off this Mac and out of kit-config"}},
	})
	if errors.Is(err, ask.ErrCancelled) {
		return false, fmt.Errorf("%w: nothing was uninstalled or undeclared", ask.ErrCancelled)
	}
	return i == 1, err
}

// splitTied splits tied into those taken off while their apps are still
// there, first, and the rest, once they've gone.
func splitTied(tied []tiedLine) (first, after []tiedLine) {
	for _, t := range tied {
		if t.first {
			first = append(first, t)
		} else {
			after = append(after, t)
		}
	}
	return first, after
}

// heldBy are the ids of those of first tied to the app name installed:
// should one fail, the app stays, so its uninstall is held back.
func heldBy(first []tiedLine, name string) []string {
	var ids []string
	for _, t := range first {
		if t.of == name {
			ids = append(ids, t.id())
		}
	}
	return ids
}

// takeOut takes t out as a step, held back should one of by fail.
func (c *changes) takeOut(ctx context.Context, r *run, t tiedLine, shared bool, by ...string) {
	c.stepHeldBy(ctx, t.id(), by, func(ctx context.Context) check.Result { return t.remove(ctx, r, c, shared) })
}

// tiedSteps are the steps taking tied out, each named by its id.
func tiedSteps(tied []tiedLine) []event.Step {
	steps := make([]event.Step, len(tied))
	for i, t := range tied {
		steps[i] = event.Step{Name: t.id(), Title: t.entry.Name}
	}
	return steps
}

// tiedIDs are tied's ids, in turn.
func tiedIDs(tied []tiedLine) []string {
	ids := make([]string, len(tied))
	for i, t := range tied {
		ids[i] = t.id()
	}
	return ids
}

// tiedSaid is what a commit message says of those of tied c took out, with
// what they're of: nothing, when there are none.
func (c *changes) tiedSaid(tied []tiedLine) string {
	done := slices.DeleteFunc(slices.Clone(tied), func(t tiedLine) bool { return c.failed[t.id()] })
	if len(done) == 0 {
		return ""
	}
	return ", with " + strings.Join(tiedIDs(done), ", ")
}
