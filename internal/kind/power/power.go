// Package power is the Mac's power settings as a kind: each declared in a
// [power settings] section in pmset's form (-c sleep 0), compared with what
// pmset says, and applied through sudo. As with macOS settings, a
// setting kit has seen as declared and that differs now from what kit last
// saw it as was changed on the Mac, so applying leaves it for kit
// reconcile; one whose line changed while the Mac kept that is set anew.
package power

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/state"
)

// recordName names kit's record of the power settings it has seen as
// declared, and the value it last saw each as.
const recordName = "power.json"

type record struct {
	// Seen are the declared settings kit has seen as declared, by name.
	Seen map[string]bool `json:"seen,omitempty"`
	// SeenAs is each declared setting's value as kit last saw it on the
	// Mac as declared, or last set it so, by name.
	SeenAs map[string]string `json:"seen_as,omitempty"`
}

// sections are pmset -g custom's headings, by the source they're for.
var sections = map[string]string{"AC Power:": "charger", "Battery Power:": "battery", "UPS Power:": "ups"}

// disablesleep is the one setting pmset -g custom leaves out: pmset -g shows
// it as SleepDisabled, under "System-wide power settings:", one value for
// every source.
const (
	disableSleep  = "disablesleep"
	sleepDisabled = "SleepDisabled"
	systemWide    = "System-wide power settings:"
)

// Power is the Mac's power settings, driven through pmset.
type Power struct {
	run      runner.Runner
	stateDir string
	// declared are the declared values, by name: nil till they're read
	// (Values), as a look before then can't tell what's declared no more.
	declared map[string]string
	// diverged are the declared settings changed on the Mac since kit saw
	// them as declared, as its last look found them, under mu: a wait
	// looks while the kind's step compares.
	diverged map[string]bool
	mu       sync.Mutex
	admin    func(ctx context.Context) bool
}

// kindName names the kind.
const kindName = "power"

// Descriptor is power settings' kind, as kit's shared code knows it.
var Descriptor = kind.Descriptor{
	Name:    kindName,
	Label:   "Power settings",
	Group:   kind.Settings,
	Section: config.Section{Kind: kindName, Header: "power settings", Form: config.Power, Sorted: true, FromMac: true},
	Help: &kind.Help{
		What:   "Power settings, in pmset's form",
		Add:    "Declare power settings as this Mac has them",
		Remove: "Undeclare power settings, leaving their values",
	},
	Row:        "Mac settings",
	Installing: kind.Words{Label: "Set", Does: "set it", Doing: "setting", Done: "set"},
	Removing:   kind.Words{Label: "Leave as it is", Does: "leave it as it is", Doing: "leaving", Done: "left as it is"},
	New:        func(d *kind.Deps) kind.Kind { return New(d.Run, d.StateDir) },
}

// New returns the power settings, run through run, with kit's records in
// stateDir.
func New(run runner.Runner, stateDir string) *Power {
	return &Power{run: run, stateDir: stateDir}
}

func (p *Power) Name() string    { return kindName }
func (p *Power) Program() string { return "pmset" }

// Verb says a setting as declared is set.
func (p *Power) Verb() string { return "set" }

// Diverges reports whether a setting set otherwise was changed on purpose:
// whether kit has seen it as declared before, and the Mac has changed since
// kit last saw it so. One never seen so (a new Mac, a newly declared line),
// or whose line has changed while the Mac kept what kit last saw declared,
// is set as declared by applying.
func (p *Power) Diverges(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.diverged[name]
}

// Values reads each setting's declared value.
func (p *Power) Values(list config.List) (config.List, error) {
	p.declared = make(map[string]string, len(list.Entries))
	for _, e := range list.Entries {
		p.declared[e.Name] = e.Value
	}
	return list, nil
}

// settings are the power settings as they are, by source and setting, as
// in charger:sleep. A Mac with one source, which pmset shows without a
// heading, has the charger's. disablesleep, read only when one of names is
// it, is under "system", whatever the source.
func (p *Power) settings(ctx context.Context, names []string) (map[string]string, error) {
	res, err := p.run.Run(ctx, runner.Command{Name: "pmset", Args: []string{"-g", "custom"}})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	source := "charger"
	for line := range strings.Lines(string(res.Stdout)) {
		line = strings.TrimSpace(line)
		if s, ok := sections[line]; ok {
			source = s
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		setting := strings.Join(fields[:len(fields)-1], " ")
		out[source+":"+setting] = fields[len(fields)-1]
	}
	if !slices.ContainsFunc(names, isDisableSleep) {
		return out, nil
	}
	v, ok, err := p.sleepDisabled(ctx)
	if err != nil {
		return nil, err
	}
	if ok {
		out["system:"+disableSleep] = v
	}
	return out, nil
}

func isDisableSleep(name string) bool {
	_, setting, _ := strings.Cut(name, ":")
	return setting == disableSleep
}

// sleepDisabled is disablesleep's value, from pmset -g's system-wide
// section alone: the sections after it hold the settings in use, with notes
// such as "(sleep prevented by powerd)". macOS shows the line set or not, so
// without it pmset's output isn't as kit knows it, and the value isn't found.
func (p *Power) sleepDisabled(ctx context.Context) (string, bool, error) {
	res, err := p.run.Run(ctx, runner.Command{Name: "pmset", Args: []string{"-g"}})
	if err != nil {
		return "", false, err
	}
	in := false
	for line := range strings.Lines(string(res.Stdout)) {
		if strings.TrimLeft(line, " \t") == line {
			in = strings.TrimSpace(line) == systemWide
			continue
		}
		if fields := strings.Fields(line); in && len(fields) == 2 && fields[0] == sleepDisabled {
			return fields[1], true, nil
		}
	}
	return "", false, nil
}

// actual is a declared setting's value: for every source, its value when
// every source pmset shows has the same, else "". disablesleep has one
// value, whichever source it's declared for.
func actual(settings map[string]string, name string) (string, bool) {
	source, setting, _ := strings.Cut(name, ":")
	if setting == disableSleep {
		v, ok := settings["system:"+disableSleep]
		return v, ok
	}
	if source != "all" {
		v, ok := settings[name]
		return v, ok
	}
	value, found := "", false
	for _, s := range slices.Sorted(maps.Keys(settings)) {
		if _, rest, _ := strings.Cut(s, ":"); rest == setting {
			if found && settings[s] != value {
				return "", true
			}
			value, found = settings[s], true
		}
	}
	return value, found
}

// Installed lists the declared settings pmset shows, and those kit has seen
// as declared before. Once the declared values are read, kit forgets those
// it saw that are declared no more, as removing them does, a line taken out
// by hand included: declared again, one is set.
func (p *Power) Installed(ctx context.Context) ([]kind.Installed, error) {
	settings, err := p.settings(ctx, slices.Collect(maps.Keys(p.declared)))
	if err != nil {
		return nil, err
	}
	var out []kind.Installed
	err = state.Update(p.stateDir, recordName, func(rec *record) {
		if rec.Seen == nil {
			rec.Seen = map[string]bool{}
		}
		if rec.SeenAs == nil {
			rec.SeenAs = map[string]string{}
		}
		undeclared := func(name string) bool {
			_, ok := p.declared[name]
			return p.declared != nil && !ok
		}
		maps.DeleteFunc(rec.Seen, func(name string, _ bool) bool { return undeclared(name) })
		maps.DeleteFunc(rec.SeenAs, func(name, _ string) bool { return undeclared(name) })
		diverged := map[string]bool{}
		for _, name := range slices.Sorted(maps.Keys(p.declared)) {
			v, ok := actual(settings, name)
			if ok && v == p.declared[name] {
				rec.Seen[name], rec.SeenAs[name] = true, v
			}
			seenAs, kept := rec.SeenAs[name]
			diverged[name] = rec.Seen[name] && (!ok || !kept || v != seenAs)
			if ok || rec.Seen[name] {
				out = append(out, kind.Installed{Name: name, Explicit: true})
			}
		}
		p.mu.Lock()
		p.diverged = diverged
		p.mu.Unlock()
	})
	return out, err
}

// Differs says how each declared setting changed since kit saw it as
// declared is set now.
func (p *Power) Differs(ctx context.Context, names []string) (map[string]string, error) {
	settings, err := p.settings(ctx, names)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, name := range names {
		switch v, ok := actual(settings, name); {
		case !ok:
			out[name] = "not shown by pmset"
		case v == "":
			out[name] = "set differently on each power source"
		case v != p.declared[name]:
			out[name] = "set to " + v
		}
	}
	return out, nil
}

// Value is a setting's value as it is.
func (p *Power) Value(ctx context.Context, name string) (string, error) {
	settings, err := p.settings(ctx, []string{name})
	if err != nil {
		return "", err
	}
	v, ok := actual(settings, name)
	if !ok || v == "" {
		return "", fmt.Errorf("%s has no one value to declare", name)
	}
	return v, nil
}

// flag is pmset's flag for a setting's source: -a for disablesleep, one
// value for every source.
func flag(name string) string {
	if isDisableSleep(name) {
		return "-a"
	}
	source, _, _ := strings.Cut(name, ":")
	for f, s := range config.PowerSources {
		if s == source {
			return f
		}
	}
	return "-a"
}

// Install sets each declared setting, through sudo. One kit has seen as
// declared is seen as it's set, as reconcile's putting it back has no look
// after; one never seen waits for a look to find the setting took.
func (p *Power) Install(ctx context.Context, names []string) error {
	var errs []error
	var set []string
	for _, name := range names {
		value, ok := p.declared[name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s isn't declared", name))
			continue
		}
		_, setting, _ := strings.Cut(name, ":")
		err := kind.AdminAgain(ctx, func() error {
			_, err := p.run.Run(ctx, runner.Command{Name: "sudo", Args: []string{"-n", "pmset", flag(name), setting, value}})
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		set = append(set, name)
	}
	if len(set) > 0 {
		errs = append(errs, state.Update(p.stateDir, recordName, func(rec *record) {
			if rec.SeenAs == nil {
				rec.SeenAs = map[string]string{}
			}
			for _, name := range set {
				if rec.Seen[name] {
					rec.SeenAs[name] = p.declared[name]
				}
			}
		}))
	}
	return errors.Join(errs...)
}

// Remove leaves each setting as it is, as a power setting has no unset
// state, so undeclaring one leaves the Mac's value; kit forgets having seen
// it as declared, so a line declaring it again is set.
func (p *Power) Remove(_ context.Context, names []string) error {
	return state.Update(p.stateDir, recordName, func(rec *record) {
		for _, name := range names {
			delete(rec.Seen, name)
			delete(rec.SeenAs, name)
		}
	})
}

// NeedsAdmin is names: pmset needs root.
func (p *Power) NeedsAdmin(_ context.Context, names []string) ([]string, error) {
	return slices.Clone(names), nil
}

// SetAdmin is how the kind finds out whether an administrator's password is
// at hand.
func (p *Power) SetAdmin(held func(ctx context.Context) bool) { p.admin = held }

// Blocked holds up every setting missing while kit has no administrator's
// password.
func (p *Power) Blocked(ctx context.Context, missing map[string]string, _ []kind.Installed) (map[string]kind.Block, error) {
	blocked := map[string]kind.Block{}
	if p.admin == nil || p.admin(ctx) {
		return blocked, nil
	}
	for name := range missing {
		blocked[name] = kind.Block{Why: "waiting for an administrator's password: kit apply at a terminal asks for it"}
	}
	return blocked, nil
}

var _ interface {
	kind.Kind
	kind.Valued
	kind.Diverger
	kind.Admin
	kind.Blocker
} = (*Power)(nil)
