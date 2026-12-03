package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/ask"
	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/event"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/kinds"
	"github.com/leeovery/kit/internal/look"
	"github.com/leeovery/kit/internal/prefs"
	"github.com/leeovery/kit/internal/steps"
	"github.com/leeovery/kit/internal/tilde"
)

// removeOptions are removing's flags: --shared; and, for apps, --zap and
// --keep, saying what becomes of the files and settings they leave, and
// --remove-lines and --keep-lines, of the lines kit-config has for them
// alone.
type removeOptions struct {
	shared, zap, keep      bool
	removeLines, keepLines bool
}

func (a *app) remove(ctx context.Context, r *run, kindName string, names []string, opts removeOptions) error {
	if _, line := lineKinds[kindName]; line {
		return a.removeLines(ctx, r, kindName, names, opts.shared)
	}
	switch {
	case opts.zap && opts.keep:
		return errors.New("--zap or --keep, not both")
	case opts.removeLines && opts.keepLines:
		return errors.New("--remove-lines or --keep-lines, not both")
	}
	k, err := r.kindNamed(kindName)
	if err != nil {
		return err
	}
	var removing []string
	for _, name := range names {
		if isIn, err := installed(ctx, k, name); err == nil && isIn {
			removing = append(removing, name)
		}
	}
	how, err := a.leftovers(ctx, r, k, removing, opts)
	if err != nil {
		return err
	}
	tied, err := a.tiedLines(ctx, r, k, removing, opts)
	if err != nil {
		return err
	}
	// What uninstalling will need an administrator's password for, it's
	// asked for first, Touch ID where sudo has it, as adding does.
	ctx, _, stop := a.holdAdmin(ctx, r, map[string][]string{kindName: removing})
	defer stop()
	_, leaves := k.(kind.Leaver)
	first, after := splitTied(tied)
	rows := tiedSteps(first)
	for _, name := range names {
		rows = append(rows, event.Step{Name: name, Title: name})
	}
	c := startChangesOf(r, append(rows, tiedSteps(after)...), nil)
	// A login item's taken off by its app's bundle id, which System Events
	// reads from the app: it goes while the app's still there, and one that
	// fails keeps the app, as the rest of its lines are kept once the app's
	// uninstall fails.
	for _, t := range first {
		c.takeOut(ctx, r, t, opts.shared)
	}
	for _, name := range names {
		c.stepHeldBy(ctx, name, heldBy(first, name), func(ctx context.Context) check.Result {
			res := removeOne(ctx, r, c, k, name, opts.shared, how[name])
			if opts.zap && leaves && res.State == check.OK && !slices.Contains(removing, name) {
				res = res.Adding("nothing for --zap to remove")
			}
			return res
		})
	}
	for _, t := range after {
		c.takeOut(ctx, r, t, opts.shared, t.of)
	}
	c.sync(ctx, commitMessage("remove", kindName, names, r.machine, "")+c.tiedSaid(tied))
	return c.finish()
}

// uninstaller uninstalls a thing otherwise than its kind's Remove, saying
// how it went, in parts, as in uninstalled with its files.
type uninstaller func(ctx context.Context) ([]string, error)

// everyMac is why removing what's declared for every Mac is refused
// without --shared.
const everyMac = "declared for every Mac, in " + config.Shared + ": --shared takes it out of every Mac's list"

// declaredShared says whether name, of the kind called kindName, is
// declared in the shared file.
func declaredShared(r *run, kindName, name string) (bool, error) {
	where, err := r.cfg.Where(kindName, name)
	return slices.ContainsFunc(where, func(e config.Entry) bool { return e.Scope == config.Shared }), err
}

// leftovers settles, before anything's uninstalled, what becomes of the
// files and settings each of names, apps of k installed, leaves, as opts
// say, else as the person answers at a terminal, asked once for each that
// leaves any and that removing would uninstall: its files, as its kind
// finds them, and its settings kit prefs saved, each said under the
// question. Removed, its own saved settings' domains are deleted, while
// it's there, then it's uninstalled with its files, then its files'
// domains no app installed uses are deleted, so the next capture drops
// them from the store. Kept, it's uninstalled as any thing is; without a
// terminal to ask at, it says so, and that --zap removes them.
func (a *app) leftovers(ctx context.Context, r *run, k kind.Kind, names []string, opts removeOptions) (map[string]uninstaller, error) {
	l, ok := k.(kind.Leaver)
	if !ok || opts.keep || len(names) == 0 {
		return nil, nil
	}
	features, err := r.features()
	if err != nil {
		return nil, err
	}
	p, err := a.prefs(r)
	if err != nil {
		return nil, err
	}
	how := map[string]uninstaller{}
	for _, name := range names {
		if shared, err := declaredShared(r, k.Name(), name); err != nil || shared && !opts.shared {
			// Refused, as removeOne says, it's nothing to ask about.
			continue
		}
		lo, unread, err := leftoverOf(ctx, r, k, l, p, features.on(steps.FeaturePrefs), name)
		if err != nil && !opts.zap {
			// Not knowing what it leaves, kit uninstalls it as any thing.
			continue
		}
		zap, said, err := a.zapping(ctx, lo, opts.zap)
		if err != nil {
			return nil, err
		}
		if do := lo.uninstaller(p, k, l, name, zap, said); unread != nil {
			how[name] = unreadSaid(do, k, name, unread)
		} else if do != nil {
			how[name] = do
		}
	}
	return how, nil
}

// uninstaller is how name, which left lo, is uninstalled: with what it
// left, zap; else, said, saying it's kept; else as its kind does, nil.
func (lo leftover) uninstaller(p *prefs.Prefs, k kind.Kind, l kind.Leaver, name string, zap, said bool) uninstaller {
	switch {
	case zap:
		return func(ctx context.Context) ([]string, error) {
			forgot := p.Forget(ctx, lo.saved)
			if err := l.RemoveAll(ctx, []string{name}); err != nil {
				return nil, putBack(ctx, p, lo.saved, err)
			}
			return lo.zappedSaid(ctx, p, forgot), nil
		}
	case said:
		return func(ctx context.Context) ([]string, error) {
			if err := k.Remove(ctx, []string{name}); err != nil {
				return nil, err
			}
			return []string{lo.done + ", " + lo.kept("--zap")}, nil
		}
	}
	return nil
}

// leftoverOf is what name, an app of k, leaves, as removing it tells of it
// (leftover), saving saying whether kit prefs saves settings on this Mac;
// unread is why the settings it saved for it weren't read, and err why
// what it leaves couldn't be told, which it says nothing of.
func leftoverOf(ctx context.Context, r *run, k kind.Kind, l kind.Leaver, p *prefs.Prefs, saving bool, name string) (lo leftover, unread, err error) {
	left, err := l.Leaves(ctx, name)
	lo = leftover{app: cmp.Or(left.App, name), done: descriptorOf(k).Removes().Done, zapped: left.Domains, saving: saving}
	for _, f := range left.Files {
		lo.files = append(lo.files, tilde.Shown(r.homeDir, f))
	}
	if left.Bundle != "" && saving {
		// A store kit won't read has no saved settings it would delete.
		lo.saved, unread = p.SavedFor(ctx, left.Bundle)
	}
	return lo, unread, err
}

// zappedSaid is what an uninstall that removed what lo is left says, once
// it's done, its files' domains no app installed uses deleted then, as the
// saved settings were before it; forgot is why they weren't, if they
// weren't.
func (lo leftover) zappedSaid(ctx context.Context, p *prefs.Prefs, forgot error) []string {
	if forgot = cmp.Or(forgot, p.Forget(ctx, p.Unowned(lo.zapped))); forgot != nil {
		return []string{lo.removed() + ", but its settings are still held to be restored: " + forgot.Error()}
	}
	return []string{lo.removed()}
}

// unreadSaid is do, or, nil, k's own uninstall of name, saying why kit
// prefs' store wasn't read for the settings it saved, why: none of them
// were taken out of it.
func unreadSaid(do uninstaller, k kind.Kind, name string, why error) uninstaller {
	if do == nil {
		do = func(ctx context.Context) ([]string, error) {
			if err := k.Remove(ctx, []string{name}); err != nil {
				return nil, err
			}
			return []string{descriptorOf(k).Removes().Done}, nil
		}
	}
	return func(ctx context.Context) ([]string, error) {
		done, err := do(ctx)
		if err != nil {
			return nil, err
		}
		return append(done, "its saved settings weren't looked at: "+why.Error()), nil
	}
}

// putBack restores the saved settings' domains deleted before an uninstall
// that failed, the app still there, so the next capture doesn't take them
// out of the store, the uninstall's error saying what became of them: held
// to come back once the app's quit, or opened and quit, as the restore
// holds them; or, failed, how to put them back.
func putBack(ctx context.Context, p *prefs.Prefs, domains []string, failed error) error {
	if len(domains) == 0 {
		return failed
	}
	report, err := p.Restore(ctx, prefs.RestoreOptions{Domains: domains})
	lost := domains
	if err == nil {
		lost = slices.Sorted(maps.Keys(report.Failed))
	}
	switch {
	case len(lost) > 0:
		return fmt.Errorf("%w; its settings were deleted first: kit prefs restore %s puts them back", failed, strings.Join(lost, " "))
	case len(report.ToOpen) > 0:
		return fmt.Errorf("%w; its settings, deleted first, come back once it's been opened and quit", failed)
	case len(report.Waiting) > 0:
		return fmt.Errorf("%w; its settings, deleted first, come back once it's quit", failed)
	}
	return failed
}

// zapping settles whether what lo is left is removed: as zap says, else, at
// a terminal, as the person answers, when it's left anything; else it's
// kept, said when it's left anything.
func (a *app) zapping(ctx context.Context, lo leftover, zap bool) (removed, said bool, err error) {
	switch {
	case zap:
		return true, false, nil
	case len(lo.files)+len(lo.saved) == 0:
		return false, false, nil
	case !a.pretty(a.Stdout):
		return false, true, nil
	}
	i, err := a.Choose(ctx, ask.Question{
		About:   look.Row{State: look.NeedsYou, Name: lo.title()},
		More:    slices.Concat(lo.files, lo.saved),
		Answers: []look.Choice{{Label: "Keep them", Does: "in case you come back"}, {Label: "Remove them", Does: lo.removes()}},
	})
	if errors.Is(err, ask.ErrCancelled) {
		return false, false, fmt.Errorf("%w: nothing was uninstalled or undeclared", ask.ErrCancelled)
	}
	return i == 1, false, err
}

// leftover is what an app, called app, leaves, as removing it tells of it:
// files, its kind's zap list's, on the Mac, by their paths from ~, and the
// preferences domains among them; the domains of its own settings kit
// prefs saved; and whether kit prefs saves settings on this Mac. done is
// its kind's word for taking it off: uninstalled.
type leftover struct {
	app, done            string
	files, zapped, saved []string
	saving               bool
}

// settings reports whether it's left settings kit prefs saved.
func (lo leftover) settings() bool { return lo.saving && len(lo.zapped)+len(lo.saved) > 0 }

// title is what the question about what it's left is about.
func (lo leftover) title() string {
	if len(lo.files) > 0 {
		return lo.app + "'s settings and files"
	}
	return lo.app + "'s settings"
}

// removes is what removing them does.
func (lo leftover) removes() string {
	switch {
	case len(lo.files) > 0 && lo.settings():
		return "its files from this Mac, and its saved settings from kit prefs' store"
	case len(lo.files) > 0:
		return "its files from this Mac"
	}
	return "its saved settings from kit prefs' store"
}

// removed is what an uninstall that removed them did.
func (lo leftover) removed() string {
	switch {
	case len(lo.files) > 0 && lo.settings():
		return lo.done + " with its files and settings"
	case len(lo.files) > 0:
		return lo.done + " with its files"
	case lo.settings():
		return lo.done + " with its saved settings"
	}
	return lo.done
}

// kept is what's become of them, kept, and that by, a flag or a command,
// removes them.
func (lo leftover) kept(by string) string {
	if len(lo.files) > 0 {
		return "its files kept: " + by + " removes them"
	}
	return "its saved settings kept: " + by + " removes them"
}

// takeOff takes name off the Mac, when it's on it (isIn), as how does, or,
// nil, as its kind does, and says so in its kind's words: uninstalled, or
// wasn't installed, in parts.
func takeOff(ctx context.Context, k kind.Kind, name string, isIn bool, how uninstaller) ([]string, error) {
	d := descriptorOf(k)
	if !isIn {
		return []string{"wasn't " + d.Installs().Done}, nil
	}
	ctx = event.WithChanging(ctx)
	if how == nil {
		how = func(ctx context.Context) ([]string, error) {
			if err := k.Remove(ctx, []string{name}); err != nil {
				return nil, err
			}
			return []string{d.Removes().Done}, nil
		}
	}
	said, err := how(ctx)
	if err != nil {
		return nil, errors.New(couldnt(d.Removes()) + engine.Reason(err))
	}
	return said, nil
}

// descriptorOf is the descriptor of k's kind.
func descriptorOf(k kind.Kind) kind.Descriptor {
	d, _ := kinds.Named(k.Name())
	return d
}

// couldnt heads why doing w failed, as in "couldn't uninstall: ".
func couldnt(w kind.Words) string {
	return "couldn't " + strings.ToLower(w.Label[:1]) + w.Label[1:] + ": "
}

// saysCouldnt is reason, why doing w failed, headed as couldnt heads it,
// unless it says so already, as an install's own failure does: "couldn't
// install fetcher: …".
func saysCouldnt(w kind.Words, reason string) string {
	if strings.HasPrefix(reason, "couldn't ") {
		return reason
	}
	return couldnt(w) + reason
}

// removeOne uninstalls name, when it's installed, as how does, else as its
// kind does, and takes it out of this Mac's file, and the shared one with
// shared.
func removeOne(ctx context.Context, r *run, c *changes, k kind.Kind, name string, shared bool, how uninstaller) check.Result {
	kindName := k.Name()
	inShared, err := declaredShared(r, kindName, name)
	if err != nil {
		return check.Result{State: check.Failed, Reason: err.Error()}
	}
	if inShared && !shared {
		return check.Result{State: check.Failed, Reason: everyMac}
	}
	isIn, err := installed(ctx, k, name)
	if err != nil {
		return check.Result{State: check.Failed, Reason: err.Error()}
	}
	said, err := takeOff(ctx, k, name, isIn, how)
	if err != nil {
		return check.Result{State: check.Failed, Reason: err.Error()}
	}
	from, err := c.undeclareHere(kindName, name, shared)
	if err != nil {
		return check.Result{State: check.Failed, Reason: strings.Join(said, "; ") + ", but couldn't undeclare: " + err.Error()}
	}
	switch {
	case len(from) > 0:
		return check.Result{State: check.OK}.Saying(append(said, "out of "+strings.Join(from, " and "))...)
	case isIn:
		return check.Result{State: check.OK}.Saying(append(said, "it wasn't declared")...)
	}
	return check.Result{State: check.OK, Summary: "neither installed nor declared: nothing to do"}
}
