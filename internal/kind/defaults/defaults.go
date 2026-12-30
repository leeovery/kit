// Package defaults is macOS settings as a kind, default: each declared in a
// [macos settings] section in defaults write's form, compared with what
// defaults export says.
//
// A setting the Mac has never had as declared (a new Mac, a newly declared
// line) is missing, and applying writes it. One kit has seen as declared,
// and that differs now, was changed on the Mac, in System Settings: it's
// diverged, and applying leaves it for kit reconcile to adopt or revert.
// One whose line has changed since, the Mac still as kit last saw it
// declared, was changed in the config: applying writes it.
// kit also watches a set of Apple's domains, and every domain a setting is
// declared in, so a setting changed there and not declared shows up, to
// adopt or put back.
package defaults

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/plist"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/state"
)

// recordName names kit's record of the settings it has seen as declared,
// and the watched settings' values as it last accepted them.
const recordName = "settings.json"

type record struct {
	// Seen are the declared settings kit has seen as declared, by name.
	Seen map[string]bool `json:"seen,omitempty"`
	// SeenAs is each declared setting's value as kit last saw it on the
	// Mac as declared, as XML, by name.
	SeenAs map[string]string `json:"seen_as,omitempty"`
	// Domains are the watched domains whose values kit has taken, by
	// export, as in currentHost:NSGlobalDomain.
	Domains map[string]bool `json:"domains,omitempty"`
	// Baseline is each watched setting's value as kit last accepted it, as
	// XML, by name.
	Baseline map[string]string `json:"baseline,omitempty"`
	// Chosen are the keys of chosen kit has taken the values of, in each
	// watched domain it had taken before they were chosen, by name, as in
	// com.apple.menuextra.clock:ShowDate.
	Chosen map[string]bool `json:"chosen,omitempty"`
}

// Watched are Apple's domains whose settings kit watches for changes, as
// well as every domain a setting is declared in: the Dock, Finder, the
// global domain, the trackpad, the keyboard, screenshots, the menu bar
// clock, Control Center, Stage Manager, Spaces and keyboard shortcuts.
var Watched = []string{
	"NSGlobalDomain",
	"com.apple.dock",
	"com.apple.finder",
	"com.apple.AppleMultitouchTrackpad",
	"com.apple.driver.AppleBluetoothMultitouch.trackpad",
	"com.apple.HIToolbox",
	"com.apple.screencapture",
	"com.apple.menuextra.clock",
	"com.apple.controlcenter",
	"com.apple.WindowManager",
	"com.apple.spaces",
	"com.apple.symbolichotkeys",
	"com.apple.desktopservices",
}

// noise are the keys macOS changes by itself, by domain ("*" for any), as
// path.Match patterns: never shown as changed.
var noise = map[string][]string{
	"*": {
		"NSWindow Frame *", "NSSplitView Subview Frames *", "NSTableView *", "NSToolbar Configuration *",
		"NSNavPanel*", "NSNavLastRootDirectory", "NSOSPLastRootDirectory", "NSNavRecentPlaces", "*RecentDocuments*", "*LastUsed*",
		"*Timestamp*", "*timestamp*", "*-stamp", "*Date", "*date", "*Heartbeat*",
	},
	"NSGlobalDomain":   {"com.apple.gms.*", "NSLinguisticDataAssets*", "ACDMonthlyAnalyticsLastPosted", "AKLastIDMSEnvironment", "AKLastLocale", "NSPreferredWebServices", "com.apple.springing.*"},
	"com.apple.spaces": {"SpacesDisplayConfiguration"},
	// The menu bar's item while an app uses the microphone or camera, and
	// live activities.
	"com.apple.controlcenter": {"NSStatusItem VisibleCC AudioVideoModule", "LiveActivityState", "missionControlTooltipCount"},
	// Which input source is in use, and the order they were used in.
	"com.apple.HIToolbox": {"AppleCurrent*", "AppleSaved*", "AppleSelected*", "AppleInputSourceHistory"},
	"/Library/Preferences/com.apple.SoftwareUpdate": {
		"Last*", "*Date*", "*Dictionary", "*Count", "RecommendedUpdates", "DDMPersistedErrorKey",
		"PostSuccessful*", "PrimaryLanguages", "SplatEnabled",
	},
	"com.apple.dock": {"persistent-apps", "persistent-others", "recent-apps", "mod-count", "trash-full", "lastShowIndicatorTime", "region", "loc", "workspaces-*"},
	"com.apple.finder": {
		"FXRecentFolders", "GoToField*", "FXDesktopVolumePositions", "FXConnectToBounds", "FXConnectToLastURL",
		"TrashViewSettings", "SearchRecentsSavedViewStyle*", "ComputerViewSettings", "FK_*", "LastTrashState", "FXSidebarUpgradedTo*",
		"RecentMoveAndCopyDestinations", "SearchRecentsViewSettings", "ICloudViewSettings", "NetworkViewSettings",
		// The toolbar buttons sync apps' Finder extensions add by themselves.
		"FXSyncExtensionToolbarItems*",
		// Where its windows last were, how wide the sidebar was, and the
		// version of the Downloads folder's view.
		"*WindowLocation", "*Window.Location", "SidebarWidth2", "DownloadsFolderListViewSettingsVersion",
	},
}

// chosen are keys noise's patterns catch that are the person's choices, by
// domain: never noise.
var chosen = map[string][]string{
	// Save panels shown expanded.
	"NSGlobalDomain": {"NSNavPanelExpandedStateForSaveMode", "NSNavPanelExpandedStateForSaveMode2"},
	// The date in the menu bar's clock.
	"com.apple.menuextra.clock": {"ShowDate"},
}

// macOSEntries says, of each setting that's a list macOS adds entries of its
// own to, and takes them out of, which those are: never compared.
var macOSEntries = map[string]func(entry map[string]any) bool{
	// The palettes beside the keyboard layouts and input methods turned on:
	// the character viewer, a held key's accents, the Touch Bar's emoji.
	"com.apple.HIToolbox:AppleEnabledInputSources": func(entry map[string]any) bool {
		return entry["InputSourceKind"] == "Non Keyboard Input Method"
	},
}

// same reports whether a and b are the same value of the setting name, but
// for the entries macOS keeps in it.
func same(name string, a, b any) bool {
	return plist.Equal(withoutMacOSs(name, a), withoutMacOSs(name, b))
}

// onlyMacOSs reports whether the setting name's values is and was, as XML,
// differ in nothing but the entries macOS keeps in it: never when either
// doesn't read, as one not set.
func onlyMacOSs(name, is, was string) bool {
	if macOSEntries[name] == nil {
		return false
	}
	a, err := plist.ReadValue(is)
	if err != nil {
		return false
	}
	b, err := plist.ReadValue(was)
	return err == nil && same(name, a, b)
}

// withoutMacOSs is v, a value of the setting name, without the entries macOS
// keeps in it.
func withoutMacOSs(name string, v any) any {
	list, ok := v.([]any)
	macOSs := macOSEntries[name]
	if !ok || macOSs == nil {
		return v
	}
	return slices.DeleteFunc(slices.Clone(list), func(e any) bool {
		entry, ok := e.(map[string]any)
		return ok && macOSs(entry)
	})
}

// Defaults is macOS settings, driven through defaults.
type Defaults struct {
	run      runner.Runner
	stateDir string
	// declared are the declared values, by name.
	declared map[string]declaredValue
	// diverged are the declared settings changed on the Mac since kit saw
	// them as declared, as its last look found them, under mu: a wait
	// looks while the kind's step compares.
	diverged map[string]bool
	mu       sync.Mutex
	// prefsKeeps reports whether kit prefs keeps a key of a domain, as a
	// [prefs keys] line does: nil for none.
	prefsKeeps func(domain, key string) bool
	admin      func(ctx context.Context) bool
}

// declaredValue is a setting as declared: where it is, and its value.
type declaredValue struct {
	setting config.Setting
	value   any
	// words are the value as defaults write takes it, after the key.
	words []string
}

// kindName names the kind.
const kindName = "defaults"

// Descriptor is macOS settings' kind, as kit's shared code knows it.
var Descriptor = kind.Descriptor{
	Name:    kindName,
	Label:   "macOS settings",
	Group:   kind.Settings,
	Section: config.Section{Kind: kindName, Header: "macos settings", Form: config.Defaults, Sorted: true, FromMac: true},
	Help: &kind.Help{
		What:   "macOS settings, in defaults write's form",
		Add:    "Declare macOS settings as this Mac has them",
		Remove: "Unset macOS settings, macOS's default coming back, and undeclare them",
	},
	Row:        "Mac settings",
	Installing: kind.Words{Label: "Set", Does: "set it", Doing: "setting", Done: "set"},
	Removing:   kind.Words{Label: "Unset", Does: "unset it: macOS's default back", Doing: "unsetting", Done: "unset"},
	New:        func(d *kind.Deps) kind.Kind { return New(d.Run, d.StateDir, d.PrefsKeeps) },
}

// New returns macOS settings, driven through run, with kit's records in
// stateDir, leaving the keys kit prefs keeps (prefsKeeps, nil for none) to
// it.
func New(run runner.Runner, stateDir string, prefsKeeps func(domain, key string) bool) *Defaults {
	return &Defaults{run: run, stateDir: stateDir, declared: map[string]declaredValue{}, prefsKeeps: prefsKeeps}
}

func (d *Defaults) Name() string    { return kindName }
func (d *Defaults) Program() string { return "defaults" }

// Verb says a setting as declared is set.
func (d *Defaults) Verb() string { return "set" }

// Diverges reports whether a setting set otherwise was changed on purpose:
// whether kit has seen it as declared before, and the Mac has changed since
// kit last saw it so. One never seen so (a new Mac, a newly declared line),
// or whose line has changed while the Mac kept what kit last saw declared,
// is set as declared by applying.
func (d *Defaults) Diverges(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.diverged[name]
}

// Values reads each setting's declared value.
func (d *Defaults) Values(list config.List) (config.List, error) {
	d.declared = make(map[string]declaredValue, len(list.Entries))
	for _, e := range list.Entries {
		v, err := readDeclared(e)
		if err != nil {
			return list, fmt.Errorf("%s: %s: %w", e.Pos(), e.Name, err)
		}
		d.declared[e.Name] = v
	}
	return list, nil
}

// readDeclared reads an entry's setting and value.
func readDeclared(e config.Entry) (declaredValue, error) {
	s, err := config.ParseSetting(e.Name)
	if err != nil {
		return declaredValue{}, err
	}
	words, err := config.Words(e.Value)
	if err != nil {
		return declaredValue{}, err
	}
	if len(words) == 2 && words[0] == "-dict-add" {
		// A dict's entry: its key is the name's last part.
		colon := strings.LastIndex(s.Key, ":")
		if colon <= 0 {
			return declaredValue{}, errors.New("-dict-add sets a dict's entry, named as in domain:key:entry")
		}
		s.Key, s.Entry = s.Key[:colon], s.Key[colon+1:]
		words = []string{words[0], s.Entry, words[1]}
	}
	dv := declaredValue{setting: s, words: words}
	last := words[len(words)-1]
	switch words[0] {
	case "-bool", "-boolean":
		switch strings.ToLower(last) {
		case "true", "yes", "1":
			dv.value = true
		case "false", "no", "0":
			dv.value = false
		default:
			return dv, fmt.Errorf("%q isn't true or false", last)
		}
	case "-int", "-integer":
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil {
			return dv, fmt.Errorf("%q isn't a whole number", last)
		}
		dv.value = n
	case "-float":
		f, err := strconv.ParseFloat(last, 64)
		if err != nil {
			return dv, fmt.Errorf("%q isn't a number", last)
		}
		dv.value = f
	case "-string":
		dv.value = last
	default:
		v, err := plist.ReadValue(last)
		if err != nil {
			return dv, fmt.Errorf("its XML doesn't read: %w", err)
		}
		dv.value = v
	}
	return dv, nil
}

// domainID names a domain as exported: currentHost: first for one of this
// host.
func domainID(currentHost bool, domain string) string {
	if currentHost {
		return "currentHost:" + domain
	}
	return domain
}

// export reads a domain's settings.
func (d *Defaults) export(ctx context.Context, currentHost bool, domain string) (map[string]any, error) {
	args := []string{"export", domain, "-"}
	if currentHost {
		args = append([]string{"-currentHost"}, args...)
	}
	res, err := d.run.Run(ctx, runner.Command{Name: "defaults", Args: args})
	if err != nil {
		return nil, err
	}
	v, err := plist.Decode(res.Stdout)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", domainID(currentHost, domain), err)
	}
	m, _ := v.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// look is what a run of the kind has read: each domain's settings, by
// export.
type look struct {
	domains map[string]map[string]any
}

// read reads the declared domains and the watched ones.
func (d *Defaults) read(ctx context.Context) (look, error) {
	l := look{domains: map[string]map[string]any{}}
	ids := map[string]config.Setting{}
	for _, dv := range d.declared {
		ids[domainID(dv.setting.CurrentHost, dv.setting.Domain)] = dv.setting
	}
	for _, domain := range Watched {
		ids[domain] = config.Setting{Domain: domain}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		s := ids[id]
		m, err := d.export(ctx, s.CurrentHost, s.Domain)
		if err != nil {
			return l, err
		}
		l.domains[id] = m
	}
	return l, nil
}

// actual is a setting's value on the Mac, and whether it's set.
func (l look) actual(s config.Setting) (any, bool) {
	v, ok := l.domains[domainID(s.CurrentHost, s.Domain)][s.Key]
	if !ok || s.Entry == "" {
		return v, ok
	}
	m, _ := v.(map[string]any)
	v, ok = m[s.Entry]
	return v, ok
}

// Installed lists the settings on the Mac kit compares: each declared one
// that's set, or that kit has seen as declared before (one unset since then
// was unset on the Mac); and each watched one changed since kit took its
// value, not declared, and not kept by kit prefs.
func (d *Defaults) Installed(ctx context.Context) ([]kind.Installed, error) {
	if !runner.Has(d.run, d.Program()) {
		return nil, fmt.Errorf("defaults: %w", runner.ErrNotFound)
	}
	l, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	own := macOSOwn(d.neverList(ctx))
	var out []kind.Installed
	err = state.Update(d.stateDir, recordName, func(rec *record) {
		if rec.Seen == nil {
			rec.Seen = map[string]bool{}
		}
		if rec.Domains == nil {
			rec.Domains = map[string]bool{}
		}
		if rec.SeenAs == nil {
			rec.SeenAs = map[string]string{}
		}
		if rec.Baseline == nil {
			rec.Baseline = map[string]string{}
		}
		diverged := map[string]bool{}
		for _, name := range slices.Sorted(maps.Keys(d.declared)) {
			dv := d.declared[name]
			v, set := l.actual(dv.setting)
			if set && same(name, v, dv.value) {
				rec.Seen[name], rec.SeenAs[name] = true, plist.XML(v)
			}
			diverged[name] = rec.Seen[name] && (!set || !asSeen(name, v, rec.SeenAs[name]))
			if set || rec.Seen[name] {
				out = append(out, kind.Installed{Name: name, Explicit: true})
			}
		}
		d.mu.Lock()
		d.diverged = diverged
		d.mu.Unlock()
		out = append(out, d.changed(l, rec, own)...)
	})
	return out, err
}

// asSeen reports whether v, the declared setting name's value on the Mac, is
// as kit last saw it declared, seen, as XML: never when kit hasn't kept
// that, as a kit before it didn't.
func asSeen(name string, v any, seen string) bool {
	if seen == "" {
		return false
	}
	was, err := plist.ReadValue(seen)
	return err == nil && same(name, v, was)
}

// watchedSettings are a domain's settings as kit watches them, by name,
// each value as XML (settingsOf).
func (d *Defaults) watchedSettings(id string, m map[string]any) map[string]string {
	out := map[string]string{}
	for s, v := range d.settingsOf(id, m) {
		out[s.Name()] = plist.XML(v)
	}
	return out
}

// settingsOf are the settings m, the domain id's as exported, holds, noise
// and the keys kit prefs keeps aside: a key's value, or, for a key some of
// whose entries are declared, each entry's.
func (d *Defaults) settingsOf(id string, m map[string]any) map[config.Setting]any {
	s, _ := config.ParseSetting(id + ":x")
	byEntry := map[string]bool{}
	for _, dv := range d.declared {
		if dv.setting.Entry != "" && domainID(dv.setting.CurrentHost, dv.setting.Domain) == id {
			byEntry[dv.setting.Key] = true
		}
	}
	out := map[config.Setting]any{}
	for key, v := range m {
		if isNoise(s.Domain, key) || d.keeps(s.CurrentHost, s.Domain, key) {
			continue
		}
		at := config.Setting{CurrentHost: s.CurrentHost, Domain: s.Domain, Key: key}
		if entries, ok := v.(map[string]any); ok && byEntry[key] {
			for entry, ev := range entries {
				at.Entry = entry
				out[at] = ev
			}
			continue
		}
		out[at] = v
	}
	return out
}

// changed are the watched settings changed since kit took their values, and
// not declared, nor macOS's own as own says: set, changed, or removed. A
// domain kit hasn't watched before has its values taken now, with nothing
// changed.
func (d *Defaults) changed(l look, rec *record, own func(name, value string) bool) []kind.Installed {
	var out []kind.Installed
	for _, id := range slices.Sorted(maps.Keys(l.domains)) {
		now := d.watchedSettings(id, l.domains[id])
		takeChosen(id, now, rec)
		if !rec.Domains[id] {
			rec.Domains[id] = true
			maps.Copy(rec.Baseline, now)
			continue
		}
		out = append(out, d.changedIn(id, now, rec, own)...)
	}
	slices.SortFunc(out, func(a, b kind.Installed) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(out, func(a, b kind.Installed) bool { return a.Name == b.Name })
}

// takeChosen takes, quietly, the values of the keys of the domain id, now
// as now has them, that kit watched as noise before they were chosen, the
// first time it sees them since, so a choice made back then shows as
// changed only once it changes.
func takeChosen(id string, now map[string]string, rec *record) {
	s, _ := config.ParseSetting(id + ":x")
	for _, key := range chosen[s.Domain] {
		name := id + ":" + key
		if rec.Chosen[name] {
			continue
		}
		if rec.Chosen == nil {
			rec.Chosen = map[string]bool{}
		}
		rec.Chosen[name] = true
		if v, ok := now[name]; ok {
			if _, known := rec.Baseline[name]; !known {
				rec.Baseline[name] = v
			}
		}
	}
}

// changedIn are the watched settings of the domain id, now as now has them,
// changed since kit took their values, and not declared, nor macOS's own,
// by its value now, or, removed, its value as taken: those own says are
// have their values taken quietly, so one shows, should own ever leave it
// out no more, only once it changes.
func (d *Defaults) changedIn(id string, now map[string]string, rec *record, own func(name, value string) bool) []kind.Installed {
	var out []kind.Installed
	for name, was := range rec.Baseline {
		if !strings.HasPrefix(name, id+":") {
			continue
		}
		is, set := now[name]
		value := is
		if !set {
			value = was
		}
		switch {
		case isNoiseSetting(name):
			// Taken before kit knew it for noise.
			delete(rec.Baseline, name)
		case d.keptByPrefs(name):
			// kit prefs' while a line keeps it: its value stays, for when
			// none does.
		case own(name, value):
			takeQuietly(rec, name, is, set)
		case is != was && !d.isDeclared(name) && !onlyMacOSs(name, is, was):
			out = append(out, kind.Installed{Name: name, Explicit: true, Removed: !set})
		}
	}
	for name, is := range now {
		if _, known := rec.Baseline[name]; known || d.isDeclared(name) {
			continue
		}
		if own(name, is) {
			rec.Baseline[name] = is
			continue
		}
		out = append(out, kind.Installed{Name: name, Explicit: true})
	}
	return out
}

// takeQuietly takes the watched setting name's value now, is, or that it's
// not set, without showing it as changed.
func takeQuietly(rec *record, name, is string, set bool) {
	if set {
		rec.Baseline[name] = is
		return
	}
	delete(rec.Baseline, name)
}

// isNoiseSetting reports whether the watched setting name is noise, a
// value macOS keeps for itself.
func isNoiseSetting(name string) bool {
	s, err := config.ParseSetting(name)
	return err == nil && isNoise(s.Domain, firstKey(s.Key))
}

// keptByPrefs reports whether kit prefs keeps the setting name (keeps).
func (d *Defaults) keptByPrefs(name string) bool {
	s, err := config.ParseSetting(name)
	return err == nil && d.keeps(s.CurrentHost, s.Domain, firstKey(s.Key))
}

// keeps reports whether kit prefs keeps key, of domain, as a [prefs keys]
// line does, which names a domain, never this host's copy.
func (d *Defaults) keeps(currentHost bool, domain, key string) bool {
	return d.prefsKeeps != nil && !currentHost && d.prefsKeeps(domain, key)
}

// firstKey is a setting's key, without a dict entry's key after it.
func firstKey(key string) string {
	k, _, _ := strings.Cut(key, ":")
	return k
}

// isDeclared reports whether name, a setting's, is declared.
func (d *Defaults) isDeclared(name string) bool {
	_, ok := d.declared[name]
	return ok
}

// isNoise reports whether key, in domain, is one macOS changes by itself.
func isNoise(domain, key string) bool {
	if slices.Contains(chosen[domain], key) {
		return false
	}
	for _, pattern := range slices.Concat(noise["*"], noise[domain]) {
		if ok, _ := path.Match(pattern, key); ok {
			return true
		}
	}
	return false
}

// Differs says, of the declared settings it compares, how each changed since
// kit saw it as declared is set now.
func (d *Defaults) Differs(ctx context.Context, names []string) (map[string]string, error) {
	l, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, name := range names {
		dv := d.declared[name]
		v, set := l.actual(dv.setting)
		switch {
		case !set:
			out[name] = "not set: macOS's default"
		case !same(name, v, dv.value):
			out[name] = "set to " + show(v)
		}
	}
	return out, nil
}

// show is a value, briefly, as a person reads it.
func show(v any) string {
	switch x := v.(type) {
	case bool, int64:
		return fmt.Sprint(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return strconv.Quote(x)
	}
	if s := plist.XML(v); len(s) <= 60 {
		return s
	}
	return "a new value"
}

// Value is a setting's value as it's set, as its declared line takes it.
func (d *Defaults) Value(ctx context.Context, name string) (string, error) {
	s, err := d.settingNamed(name)
	if err != nil {
		return "", err
	}
	v, ok, err := d.valueOf(ctx, s)
	switch {
	case err != nil:
		return "", err
	case !ok:
		return "", fmt.Errorf("%s isn't set", name)
	}
	return valueWords(v, s.Entry != ""), nil
}

// Missed finds which of names, not declared, are set on the Mac after all:
// a watched setting set before kit took its domain's values, and unchanged
// since, isn't listed, yet adding it declares it as it's set. A declared
// one Installed has read already; one kit prefs keeps is its, never a
// setting to declare.
func (d *Defaults) Missed(ctx context.Context, names []string) ([]kind.Installed, error) {
	var out []kind.Installed
	for _, name := range names {
		if d.isDeclared(name) || d.keptByPrefs(name) {
			continue
		}
		s, err := d.settingNamed(name)
		if err != nil {
			// Not a setting's name, as a package's, so not a setting.
			continue
		}
		_, set, err := d.valueOf(ctx, s)
		if err != nil {
			return nil, err
		}
		if set {
			out = append(out, kind.Installed{Name: name, Explicit: true})
		}
	}
	return out, nil
}

// settingNamed is the setting name names: a declared one's as declared,
// else a dict's entry when the dict is declared by its entries.
func (d *Defaults) settingNamed(name string) (config.Setting, error) {
	if dv, ok := d.declared[name]; ok {
		return dv.setting, nil
	}
	s, err := config.ParseSetting(name)
	if err != nil {
		return s, err
	}
	if colon := strings.LastIndex(s.Key, ":"); colon > 0 && d.entryKey(s.Domain, s.Key[:colon]) {
		s.Key, s.Entry = s.Key[:colon], s.Key[colon+1:]
	}
	return s, nil
}

// valueWords is v, a setting's value, as its declared line takes it after
// the key, each word quoted where it needs it: an entry's, of a dict, by
// -dict-add.
func valueWords(v any, entry bool) string {
	var words []string
	switch x := v.(type) {
	case bool:
		words = []string{"-bool", strconv.FormatBool(x)}
	case int64:
		words = []string{"-int", strconv.FormatInt(x, 10)}
	case float64:
		words = []string{"-float", strconv.FormatFloat(x, 'g', -1, 64)}
	case string:
		words = []string{"-string", x}
	default:
		words = []string{plist.XML(v)}
	}
	if entry {
		words = []string{"-dict-add", plist.XML(v)}
	}
	for i, w := range words {
		words[i] = config.Quote(w)
	}
	return strings.Join(words, " ")
}

// entryKey reports whether key, in domain, is declared by its entries.
func (d *Defaults) entryKey(domain, key string) bool {
	for _, dv := range d.declared {
		if dv.setting.Domain == domain && dv.setting.Key == key && dv.setting.Entry != "" {
			return true
		}
	}
	return false
}

// valueOf is a setting's value on the Mac, read now.
func (d *Defaults) valueOf(ctx context.Context, s config.Setting) (any, bool, error) {
	m, err := d.export(ctx, s.CurrentHost, s.Domain)
	if err != nil {
		return nil, false, err
	}
	v, ok := look{domains: map[string]map[string]any{domainID(s.CurrentHost, s.Domain): m}}.actual(s)
	return v, ok, nil
}

// system reports whether domain is the system's, a file under /Library,
// which only an administrator can write.
func system(domain string) bool {
	return strings.HasPrefix(domain, "/Library/")
}

// NeedsAdmin finds the settings, of names, in the system's domains.
func (d *Defaults) NeedsAdmin(_ context.Context, names []string) ([]string, error) {
	var out []string
	for _, name := range names {
		if s, err := config.ParseSetting(name); err == nil && system(s.Domain) {
			out = append(out, name)
		}
	}
	return out, nil
}

// SetAdmin is how the kind finds out whether an administrator's password is
// at hand.
func (d *Defaults) SetAdmin(held func(ctx context.Context) bool) { d.admin = held }

// adminWait says why a system setting is held up.
const adminWait = "waiting for an administrator's password: kit apply at a terminal asks for it"

// Blocked holds up the system settings missing while kit has no
// administrator's password.
func (d *Defaults) Blocked(ctx context.Context, missing map[string]string, _ []kind.Installed) (map[string]kind.Block, error) {
	blocked := map[string]kind.Block{}
	if d.admin == nil || d.admin(ctx) {
		return blocked, nil
	}
	for name := range missing {
		if s, err := config.ParseSetting(name); err == nil && system(s.Domain) {
			blocked[name] = kind.Block{Why: adminWait}
		}
	}
	return blocked, nil
}

// defaults runs defaults with args for s: through sudo for a system domain,
// with -currentHost for one of this host.
func (d *Defaults) defaults(ctx context.Context, s config.Setting, args ...string) error {
	if s.CurrentHost {
		args = append([]string{"-currentHost"}, args...)
	}
	if !system(s.Domain) {
		_, err := d.run.Run(ctx, runner.Command{Name: "defaults", Args: args})
		return err
	}
	return kind.AdminAgain(ctx, func() error {
		_, err := d.run.Run(ctx, runner.Command{Name: "sudo", Args: append([]string{"-n", "defaults"}, args...)})
		return err
	})
}

// Install writes each declared setting, then has the apps that read their
// domains take them up. One kit has seen as declared is seen as it's
// written, as reconcile's putting it back has no look after; one never
// seen waits for a look to find the write took, as an app can write its
// own value back. An undeclared one, which adding asks for only when the
// Mac hasn't it, isn't written.
func (d *Defaults) Install(ctx context.Context, names []string) error {
	var errs []error
	var domains, written []string
	for _, name := range names {
		dv, ok := d.declared[name]
		if !ok {
			errs = append(errs, d.cantAdd(ctx, name))
			continue
		}
		args := slices.Concat([]string{"write", dv.setting.Domain, dv.setting.Key}, dv.words)
		if err := d.defaults(ctx, dv.setting, args...); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		domains, written = append(domains, dv.setting.Domain), append(written, name)
	}
	if len(written) > 0 {
		errs = append(errs, state.Update(d.stateDir, recordName, func(rec *record) {
			if rec.SeenAs == nil {
				rec.SeenAs = map[string]string{}
			}
			for _, name := range written {
				if rec.Seen[name] {
					rec.SeenAs[name] = plist.XML(d.declared[name].value)
				}
			}
		}))
	}
	return errors.Join(append(errs, d.takeUp(ctx, domains))...)
}

// cantAdd says why name, not declared and not found set, can't be added:
// it isn't a setting's name; kit prefs keeps it; it's an entry of a dict,
// which kit adds whole; or this Mac hasn't it set, so there's no value to
// declare.
func (d *Defaults) cantAdd(ctx context.Context, name string) error {
	s, err := config.ParseSetting(name)
	switch {
	case err != nil:
		return fmt.Errorf("couldn't declare it: %w", err)
	case d.keptByPrefs(name):
		return errors.New("couldn't declare it: kit prefs keeps it, by its [prefs keys] line")
	}
	if dict, _, ok := strings.Cut(s.Key, ":"); ok {
		whole := config.Setting{CurrentHost: s.CurrentHost, Domain: s.Domain, Key: dict}
		if v, _, err := d.valueOf(ctx, whole); err == nil {
			if _, isDict := v.(map[string]any); isDict {
				return fmt.Errorf("couldn't declare it: kit adds a dictionary whole: add %s", whole.Name())
			}
		}
	}
	return errors.New("couldn't declare it: it isn't set on this Mac: set it first, then add it")
}

// Remove unsets each setting: macOS's default comes back, and kit forgets
// having seen it as declared, so a line declaring it again is set.
func (d *Defaults) Remove(ctx context.Context, names []string) error {
	var errs []error
	var domains, unset []string
	for _, name := range names {
		if err := d.write(ctx, name, nil, false); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		s, _ := config.ParseSetting(name)
		domains, unset = append(domains, s.Domain), append(unset, name)
	}
	if len(unset) > 0 {
		errs = append(errs, state.Update(d.stateDir, recordName, func(rec *record) {
			for _, name := range unset {
				delete(rec.Seen, name)
				delete(rec.SeenAs, name)
			}
		}))
	}
	return errors.Join(append(errs, d.takeUp(ctx, domains))...)
}

// Revert puts a watched setting changed on the Mac back as kit last
// accepted it: its old value, or unset when it wasn't set.
func (d *Defaults) Revert(ctx context.Context, name string) error {
	rec, err := state.Load[record](d.stateDir, recordName)
	if err != nil {
		return err
	}
	was, set := rec.Baseline[name]
	var v any
	if set {
		if v, err = plist.ReadValue(was); err != nil {
			return err
		}
	}
	if err := d.write(ctx, name, v, set); err != nil {
		return err
	}
	s, _ := config.ParseSetting(name)
	return d.takeUp(ctx, []string{s.Domain})
}

// Accept takes a watched setting removed from the Mac as gone: kit forgets
// the value it last accepted, so it's no longer shown.
func (d *Defaults) Accept(_ context.Context, name string) error {
	return state.Update(d.stateDir, recordName, func(rec *record) { delete(rec.Baseline, name) })
}

// write sets the setting name to v, or unsets it when set is false: a
// dict's entry by writing the dict whole.
func (d *Defaults) write(ctx context.Context, name string, v any, set bool) error {
	s, err := d.settingNamed(name)
	if err != nil {
		return err
	}
	if s.Entry == "" {
		if !set {
			err := d.defaults(ctx, s, "delete", s.Domain, s.Key)
			if _, unset := errors.AsType[*runner.ExitError](err); unset {
				// It wasn't set.
				return nil
			}
			return err
		}
		return d.defaults(ctx, s, "write", s.Domain, s.Key, plist.XML(v))
	}
	whole, _, err := d.valueOf(ctx, config.Setting{CurrentHost: s.CurrentHost, Domain: s.Domain, Key: s.Key})
	if err != nil {
		return err
	}
	m, _ := whole.(map[string]any)
	m = maps.Clone(m)
	if m == nil {
		m = map[string]any{}
	}
	if set {
		m[s.Entry] = v
	} else {
		delete(m, s.Entry)
	}
	return d.defaults(ctx, s, "write", s.Domain, s.Key, plist.XML(m))
}

// takeUp has the apps that read domains take their new settings up: the
// Dock, Finder, Control Center and the menu bar restarted, keyboard
// shortcuts reloaded.
func (d *Defaults) takeUp(ctx context.Context, domains []string) error {
	restart := map[string]string{
		"com.apple.dock":            "Dock",
		"com.apple.spaces":          "Dock",
		"com.apple.WindowManager":   "Dock",
		"com.apple.finder":          "Finder",
		"com.apple.controlcenter":   "ControlCenter",
		"com.apple.menuextra.clock": "ControlCenter",
		"com.apple.screencapture":   "SystemUIServer",
	}
	var apps []string
	reload := false
	for _, domain := range domains {
		if app, ok := restart[domain]; ok {
			apps = append(apps, app)
		}
		reload = reload || domain == "com.apple.symbolichotkeys"
	}
	slices.Sort(apps)
	var errs []error
	for _, app := range slices.Compact(apps) {
		// Not running is no matter: it reads the setting when it starts.
		_, _ = d.run.Run(ctx, runner.Command{Name: "killall", Args: []string{app}})
	}
	if reload {
		if _, err := d.run.Run(ctx, runner.Command{Name: activateSettings, Args: []string{"-u"}}); err != nil {
			errs = append(errs, fmt.Errorf("reload keyboard shortcuts: %w", err))
		}
	}
	return errors.Join(errs...)
}

// activateSettings has macOS take up keyboard shortcuts' settings.
const activateSettings = "/System/Library/PrivateFrameworks/SystemAdministration.framework/Resources/activateSettings"

var _ interface {
	kind.Kind
	kind.Valued
	kind.Diverger
	kind.Misser
	kind.Admin
	kind.Blocker
	kind.Reverter
	kind.Accepter
} = (*Defaults)(nil)
