// Package exclusion is the backup exclusions as a kind: paths declared in a
// [backup exclusions] section (~ for the home folder, * globs), kept out of
// the backups of the tools the Mac uses, through each tool's driver: its
// own exclusions, or those of the tool it follows (backup.Excluders). A
// plain path is kept out fixed, which holds before its folder exists. A glob
// stands for the folders it matches now, each kept out where it is, whether
// it's added, removed or checked. The globs are expanded on every check, so
// kit's scheduled run keeps a new folder matching one out within the hour,
// when the tool keeps it out without a password.
package exclusion

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/backup"
	"github.com/leeovery/kit/internal/backup/tool"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/tilde"
)

// Exclusions is the backup exclusions, kept out by excluders.
type Exclusions struct {
	run       runner.Runner
	home      string
	excluders []tool.Excluder
	admin     func(ctx context.Context) bool
	access    kind.Access
	// matched are the paths a glob matched, by name: kept out where they
	// are; declared every path declared, a glob by its matches.
	matched, declared map[string]bool
	// globs are the globs declared, ~ expanded.
	globs []string
}

// kindName names the kind.
const kindName = "backup-exclusion"

// Descriptor is the backup exclusions' kind, as kit's shared code knows it.
var Descriptor = kind.Descriptor{
	Name:    kindName,
	Label:   "Backup exclusions",
	Group:   kind.Settings,
	Section: config.Section{Kind: kindName, Header: "backup exclusions", Form: config.Paths, Sorted: true},
	Help: &kind.Help{
		What:   "Folders the backups leave out",
		Add:    "Leave folders out of backups, and declare them",
		Remove: "Put folders back in backups, and undeclare them",
	},
	Row:        "Mac settings",
	Installing: kind.Words{Label: "Exclude", Does: "exclude it", Doing: "excluding", Done: "excluded"},
	Removing:   kind.Words{Label: "Stop excluding", Does: "stop excluding it", Doing: "stopping excluding", Done: "no longer excluded"},
	New:        func(d *kind.Deps) kind.Kind { return New(d.Run, d.Home, backup.Excluders(d.Backups)) },
}

// errNoTool is the kind's error on a Mac with no backup tool keeping
// exclusions.
var errNoTool = errors.New("no backup tool this Mac uses keeps them out: name the tools in [backups]")

// New returns the backup exclusions for the user whose home is home, kept
// out by excluders.
func New(run runner.Runner, home string, excluders []tool.Excluder) *Exclusions {
	return &Exclusions{run: run, home: home, excluders: excluders}
}

func (x *Exclusions) Name() string { return kindName }

// Program is the excluders' programs.
func (x *Exclusions) Program() string { return strings.Join(x.Commands(), " and ") }

// Commands are the excluders' programs, each once.
func (x *Exclusions) Commands() []string {
	var out []string
	for _, ex := range x.excluders {
		if p := ex.Program(); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Verb says a path as declared is excluded.
func (x *Exclusions) Verb() string { return "excluded" }

// Expand replaces each glob with what matches it now; a plain path stands
// for itself, there or not, as a fixed exclusion holds before its folder
// exists.
func (x *Exclusions) Expand(list config.List) (config.List, error) {
	out := list
	out.Entries = nil
	x.matched, x.declared, x.globs = map[string]bool{}, map[string]bool{}, nil
	for _, e := range list.Entries {
		if !isGlob(e.Name) {
			out.Entries = append(out.Entries, e)
			x.declared[e.Name] = true
			continue
		}
		glob, matches, err := x.glob(e.Name)
		if err != nil {
			return list, fmt.Errorf("%s: %w", e.Pos(), err)
		}
		x.globs = append(x.globs, glob)
		for _, m := range matches {
			match := e
			match.Name = tilde.Shown(x.home, m)
			out.Entries = append(out.Entries, match)
			x.matched[match.Name] = true
			x.declared[match.Name] = true
		}
	}
	return out, nil
}

// isGlob reports whether name, as declared or given, is a glob, standing for
// the folders it matches.
func isGlob(name string) bool { return strings.ContainsAny(name, "*?[") }

// glob is the glob called name, ~ expanded, and the paths it matches now.
func (x *Exclusions) glob(name string) (glob string, matches []string, err error) {
	glob = tilde.Expand(x.home, name)
	if matches, err = filepath.Glob(glob); err != nil {
		return glob, nil, fmt.Errorf("%q isn't a pattern kit reads: %w", name, err)
	}
	return glob, matches, nil
}

// Missed finds which of names, globs, are kept out, as Installed lists only
// what they match: each with a match any excluder keeps out, so removing it
// puts its matches back in backups. One matching nothing isn't, nor one kit
// can't read, which Install says. A glob's match is itself, though its
// folder's name reads as a glob: Installed lists it, or it isn't kept out.
func (x *Exclusions) Missed(ctx context.Context, names []string) ([]kind.Installed, error) {
	var out []kind.Installed
	for _, name := range names {
		if x.matched[name] || !isGlob(name) {
			continue
		}
		_, matches, err := x.glob(name)
		if err != nil {
			continue
		}
		kept, err := x.anyKept(ctx, matches)
		if err != nil {
			return nil, err
		}
		if kept {
			out = append(out, kind.Installed{Name: name, Explicit: true})
		}
	}
	return out, nil
}

// anyKept reports whether any excluder keeps any of paths out.
func (x *Exclusions) anyKept(ctx context.Context, paths []string) (bool, error) {
	if len(paths) == 0 {
		return false, nil
	}
	for _, ex := range x.excluders {
		kept, err := ex.Excluded(ctx, x.run, paths)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(paths, func(p string) bool { return slices.Contains(kept, p) }) {
			return true, nil
		}
	}
	return false, nil
}

// Installed lists the paths kept out of the backups: one declared while
// every excluder keeps it out, and one declared nowhere while any does, so
// it's seen. One a glob matches with no folder there now, as when its
// folder was deleted, is kit's own and left out: never extra.
func (x *Exclusions) Installed(ctx context.Context) ([]kind.Installed, error) {
	if len(x.excluders) == 0 {
		return nil, errNoTool
	}
	var here []string
	for name := range x.matched {
		here = append(here, tilde.Expand(x.home, name))
	}
	slices.Sort(here)
	var order []string
	keepers := map[string]int{}
	for _, ex := range x.excluders {
		paths, err := ex.Excluded(ctx, x.run, here)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, p := range paths {
			name := tilde.Shown(x.home, p)
			if seen[name] {
				continue
			}
			seen[name] = true
			if keepers[name] == 0 {
				order = append(order, name)
			}
			keepers[name]++
		}
	}
	var out []kind.Installed
	for _, name := range order {
		if !x.declared[name] && x.globbed(name) {
			continue
		}
		if keepers[name] == len(x.excluders) || !x.declared[name] {
			out = append(out, kind.Installed{Name: name, Explicit: true})
		}
	}
	return out, nil
}

// globbed reports whether the path called name matches a glob declared.
func (x *Exclusions) globbed(name string) bool {
	return slices.ContainsFunc(x.globs, func(glob string) bool {
		ok, _ := filepath.Match(glob, tilde.Expand(x.home, name))
		return ok
	})
}

// Install keeps each path out of every excluder's backups, one at a time so
// one that fails leaves the rest: a glob's matches where they are, first,
// none for one matching nothing; a plain path fixed. Held while kit lacks
// Full Disk Access (SetAccess); an excluder refusing for want of it all the
// same refuses every path alike, so that ends it, said once (refusal), ahead
// of what failed before it.
func (x *Exclusions) Install(ctx context.Context, names []string) error {
	if err := x.held(ctx); err != nil {
		return err
	}
	paths, errs := x.paths(names, nil)
	for _, ex := range x.excluders {
		for _, p := range paths {
			err := kind.AdminAgain(ctx, func() error { return ex.Exclude(ctx, x.run, p.full, p.fixed) })
			if errors.Is(err, tool.ErrNoFullDiskAccess) {
				return errors.Join(append([]error{x.refusal(ctx, ex.Program())}, errs...)...)
			}
			errs = append(errs, named(p.name, err))
		}
	}
	return errors.Join(errs...)
}

// Remove stops keeping each path out as Install keeps it out, through the
// excluders keeping it out, held and ended as Install is for want of Full
// Disk Access. A name an excluder keeps out fixed is that path, though it
// reads as a glob, as a folder called Backup [old] does.
func (x *Exclusions) Remove(ctx context.Context, names []string) error {
	if err := x.held(ctx); err != nil {
		return err
	}
	fixed, errs := x.fixedLists(ctx)
	paths, unread := x.paths(names, keptFixed(fixed))
	errs = append(errs, unread...)
	var here []string
	for _, p := range paths {
		if !p.fixed {
			here = append(here, p.full)
		}
	}
	for i, ex := range x.excluders {
		kept := fixed[i]
		if kept == nil {
			continue
		}
		if len(here) > 0 {
			var err error
			if kept, err = ex.Excluded(ctx, x.run, here); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		for _, p := range paths {
			if !slices.Contains(kept, p.full) {
				continue
			}
			err := kind.AdminAgain(ctx, func() error { return ex.Include(ctx, x.run, p.full, p.fixed) })
			if errors.Is(err, tool.ErrNoFullDiskAccess) {
				return errors.Join(append([]error{x.refusal(ctx, ex.Program())}, errs...)...)
			}
			errs = append(errs, named(p.name, err))
		}
	}
	return errors.Join(errs...)
}

// path is a path kept out, or to be: its name, as shown; full, ~ expanded;
// and whether it's kept out fixed, else where it is.
type path struct {
	name, full string
	fixed      bool
}

// paths are the paths names stand for, where they are first, then fixed: a
// glob's match is itself, where it is, though its folder's name reads as a
// glob; a path literal says is kept out fixed (nil: none) is itself, fixed;
// any other glob is its matches now, where they are, unread failing that
// name alone; and a plain path is itself, fixed.
func (x *Exclusions) paths(names []string, literal func(full string) bool) ([]path, []error) {
	var here, fixed []path
	var errs []error
	for _, name := range names {
		full := tilde.Expand(x.home, name)
		switch {
		case literal != nil && literal(full):
			fixed = append(fixed, path{name: name, full: full, fixed: true})
		case x.matched[name]:
			here = append(here, path{name: name, full: full})
		case !isGlob(name):
			fixed = append(fixed, path{name: name, full: full, fixed: true})
		default:
			_, matches, err := x.glob(name)
			errs = append(errs, err)
			for _, m := range matches {
				here = append(here, path{name: tilde.Shown(x.home, m), full: m})
			}
		}
	}
	return slices.Concat(here, fixed), errs
}

// fixedLists are each excluder's fixed exclusions, nil for one that
// couldn't say, and why each couldn't.
func (x *Exclusions) fixedLists(ctx context.Context) ([][]string, []error) {
	var errs []error
	fixed := make([][]string, len(x.excluders))
	for i, ex := range x.excluders {
		kept, err := ex.Excluded(ctx, x.run, nil)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fixed[i] = append([]string{}, kept...)
	}
	return fixed, errs
}

// keptFixed reports whether a full path is among fixed, any excluder's
// fixed exclusions.
func keptFixed(fixed [][]string) func(full string) bool {
	return func(full string) bool {
		return slices.ContainsFunc(fixed, func(kept []string) bool { return slices.Contains(kept, full) })
	}
}

// SetAccess is how the kind finds out whether its changes are held for want
// of Full Disk Access, and what they return when held, or when an
// excluder's program refuses for want of it all the same.
func (x *Exclusions) SetAccess(a kind.Access) { x.access = a }

// granted reports whether nothing holds its changes for want of Full Disk
// Access, only looking.
func (x *Exclusions) granted(ctx context.Context) bool {
	return x.access.Granted == nil || x.access.Granted(ctx)
}

// held is why Install and Remove are held, nil when they aren't: what the
// kind was told to say (SetAccess), telling that they're held.
func (x *Exclusions) held(ctx context.Context) error {
	switch {
	case x.granted(ctx):
		return nil
	case x.access.Held != nil:
		return x.access.Held(ctx)
	}
	return engine.NotYet("needs Full Disk Access")
}

// refusal is the error for program refusing for want of Full Disk Access:
// what the kind was told to say (SetAccess), else held back, saying so.
func (x *Exclusions) refusal(ctx context.Context, program string) error {
	if x.access.Refused != nil {
		return x.access.Refused(ctx, program)
	}
	return engine.NotYet(program + " needs Full Disk Access")
}

// named is err, keeping the path called name out or no longer, saying
// which.
func named(name string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// asAdmin reports whether keeping the path called name out needs an
// administrator's password, for any excluder.
func (x *Exclusions) asAdmin(name string) bool {
	return x.needsAdmin(!x.matched[name] && !isGlob(name))
}

// needsAdmin reports whether keeping a path out, fixed or where it is,
// needs an administrator's password, for any excluder.
func (x *Exclusions) needsAdmin(fixed bool) bool {
	return slices.ContainsFunc(x.excluders, func(ex tool.Excluder) bool { return ex.NeedsAdmin(fixed) })
}

// Unattended is those of names kept out with no password, so the scheduled
// run keeps them out.
func (x *Exclusions) Unattended(names []string) []string {
	var out []string
	for _, name := range names {
		if !x.asAdmin(name) {
			out = append(out, name)
		}
	}
	return out
}

// NeedsAdmin is those of names that need an administrator's password to
// keep out, or to stop keeping out: one a glob matches, or that reads as a
// glob, needs it only while an excluder keeps it out fixed, which is looked
// up only for such a name. None while Full Disk Access holds them, as none
// will be changed.
func (x *Exclusions) NeedsAdmin(ctx context.Context, names []string) ([]string, error) {
	if !x.granted(ctx) {
		return nil, nil
	}
	literal := func(string) bool { return false }
	if x.needsAdmin(true) && slices.ContainsFunc(names, func(name string) bool { return !x.asAdmin(name) }) {
		// Unread, a list asks for no password: Remove fails, saying why.
		fixed, _ := x.fixedLists(ctx)
		literal = keptFixed(fixed)
	}
	var out []string
	for _, name := range names {
		if x.asAdmin(name) || literal(tilde.Expand(x.home, name)) {
			out = append(out, name)
		}
	}
	return out, nil
}

// SetAdmin is how the kind finds out whether an administrator's password is
// at hand.
func (x *Exclusions) SetAdmin(held func(ctx context.Context) bool) { x.admin = held }

// Blocked holds up every path missing that needs an administrator's
// password while kit has none: none while Full Disk Access holds them all,
// what they truly wait for.
func (x *Exclusions) Blocked(ctx context.Context, missing map[string]string, _ []kind.Installed) (map[string]kind.Block, error) {
	blocked := map[string]kind.Block{}
	if x.admin == nil || x.admin(ctx) || !x.granted(ctx) {
		return blocked, nil
	}
	for name := range missing {
		if x.asAdmin(name) {
			blocked[name] = kind.Block{Why: "waiting for an administrator's password: kit apply at a terminal asks for it"}
		}
	}
	return blocked, nil
}

var _ interface {
	kind.Kind
	kind.Commanded
	kind.Expander
	kind.Misser
	kind.Unattended
	kind.Admin
	kind.Blocker
	kind.FullDiskAccessor
} = (*Exclusions)(nil)
