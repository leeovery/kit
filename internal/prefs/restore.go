package prefs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/apps"
	"github.com/leeovery/kit/internal/look"
	"github.com/leeovery/kit/internal/plist"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/tilde"
	"github.com/leeovery/kit/internal/whole"
	"github.com/leeovery/kit/internal/wildmatch"
)

// RestoreOptions are what to restore: everything from this Mac's folder
// unless From names another Mac's; Domains, just those; Pending, what
// waits; At, the store as it was then; As, one domain into a scratch
// domain, testing a restore without touching the app; DryRun, only say
// what would be done. Unattended, with Pending, is the hourly pass, with no
// one there: it leaves what failed otherwise for the person to try again.
type RestoreOptions struct {
	From       string
	Domains    []string
	Pending    bool
	Unattended bool
	At         string
	As         string
	DryRun     bool
}

// RestoreReport is what a restore did, or would do.
type RestoreReport struct {
	From string
	// At is the date of the store's history restored from, and Commit its
	// commit; both empty for its latest.
	At, Commit string
	Restored   []string
	Files      int
	// Waiting are the domains left pending, each with why: their apps
	// running, or a windowless helper's folder not come yet. Kept, those
	// whose apps aren't installed, kept till they are. ToOpen, those whose
	// sandboxed apps the person opens once, for their settings folders,
	// each with why.
	Waiting, Kept, ToOpen map[string]string
	// Failed are the domains that failed otherwise, each with why;
	// FilesFailed, the settings files, by their paths from ~ (or /), each
	// with why.
	Failed, FilesFailed map[string]string
	// Apps are the apps of the domains not restored, where kit found them.
	Apps map[string]App
	// Held are the domains kept by their keys that left items out, each
	// among Kept (LeftOutWhy), with what it left out and wrote. Rearranged
	// are those held so that changed since, left as they are, held no more.
	Held       map[string]KeysHeld
	Rearranged []string
	// Saved is where the live settings replaced were saved.
	Saved  string
	DryRun bool
	// As is the scratch domain a domain was restored into.
	As string
}

// Summary is what the restore did, or would, in a line, as prefsync's.
func (r RestoreReport) Summary() string { return strings.Join(r.Says(), "; ") }

// Says is what the restore did, or would, in parts.
func (r RestoreReport) Says() []string {
	if r.As != "" {
		if r.DryRun {
			return []string{fmt.Sprintf("would import %s as %s", r.Restored[0], r.As)}
		}
		return []string{fmt.Sprintf("imported %s as %s", r.Restored[0], r.As)}
	}
	verb := "restored"
	if r.DryRun {
		verb = "would restore"
	}
	s := fmt.Sprintf("%s %d %s and %d %s from %s", verb, len(r.Restored), look.Plural(len(r.Restored), "domain", "domains"), r.Files, look.Plural(r.Files, "file", "files"), r.From)
	if len(r.Restored)+r.Files == 0 {
		s = "nothing to restore from " + r.From
	}
	if r.At != "" {
		s += " as it was at " + r.At
	}
	says := []string{s}
	if len(r.Waiting) > 0 {
		says = append(says, fmt.Sprintf("%d waiting for their apps", len(r.Waiting)))
	}
	if n := len(r.Kept) - len(r.Held); n > 0 {
		says = append(says, fmt.Sprintf("%d kept for apps not installed", n))
	}
	if len(r.ToOpen) > 0 {
		says = append(says, fmt.Sprintf("%d to open once", len(r.ToOpen)))
	}
	if n := r.Failures(); n > 0 {
		says = append(says, fmt.Sprintf("%d failed", n))
	}
	if n := len(r.Held); n > 0 {
		says = append(says, ItemsWaiting(n))
	}
	if n := len(r.Rearranged); n > 0 {
		says = append(says, fmt.Sprintf("%d changed since kit restored %s, left as %s", n, look.Plural(n, "it", "them"), look.Plural(n, "it is", "they are")))
	}
	if r.Saved != "" {
		says = append(says, "previous settings saved in "+r.Saved)
	}
	return says
}

// Failures counts the domains and settings files that failed.
func (r RestoreReport) Failures() int {
	return len(r.Failed) + len(r.FilesFailed)
}

// installedApps are the apps installed, by bundle id: in each app folder and
// a folder below, and the helper apps inside them (Keyboard Maestro's
// Engine, login items). The first found of a bundle id is kept.
func (p *Prefs) installedApps() map[string]string {
	byID := map[string]string{}
	for _, app := range apps.Installed(p.AppDirs) {
		for _, b := range apps.WithHelpers(app) {
			if id := apps.BundleID(b); id != "" {
				if _, seen := byID[id]; !seen {
					byID[id] = b
				}
			}
		}
	}
	return byID
}

// groupPrefix is a group container's or team's prefix on a domain.
var groupPrefix = regexp.MustCompile(`^(group\.|[A-Z0-9]{10}\.)`)

// owningApps are the installed apps using a domain: a [prefs apps] entry's;
// the app whose bundle id it is; the app it's a sub-domain of
// (<bundle id>.something), the longest; or every app sharing it, as
// com.stairways.keyboardmaestro is the editor's and the engine's. A group
// container's or team's prefix is looked past.
func (p *Prefs) owningApps(domain string, apps map[string]string) []string {
	for _, pair := range p.Lists.Apps {
		if wildmatch.Match(pair[0], domain) {
			if _, ok := apps[pair[1]]; ok {
				return []string{pair[1]}
			}
		}
	}
	names := []string{domain}
	if bare := groupPrefix.ReplaceAllString(domain, ""); bare != domain {
		names = append(names, bare)
	}
	for _, name := range names {
		if _, ok := apps[name]; ok {
			return []string{name}
		}
		parent := ""
		for id := range apps {
			if strings.HasPrefix(name, id+".") && len(id) > len(parent) {
				parent = id
			}
		}
		if parent != "" {
			return []string{parent}
		}
		var children []string
		for id := range apps {
			if strings.HasPrefix(id, name+".") {
				children = append(children, id)
			}
		}
		if len(children) > 0 {
			slices.Sort(children)
			return children
		}
	}
	return nil
}

// running reports whether the app of a bundle id is running.
func (p *Prefs) running(ctx context.Context, id string) bool {
	res, err := p.Run.Run(ctx, runner.Command{Name: "osascript", Args: []string{"-e", fmt.Sprintf("application id %q is running", id)}})
	return err == nil && strings.TrimSpace(string(res.Stdout)) == "true"
}

// errNotOpened is why a sandboxed app's settings wait: its container,
// where it reads them, is there only once it's been opened.
var errNotOpened = errors.New("it has no settings folder till it's opened once")

// ensureContainer reports whether the app at app, of bundle id id, has
// where it reads its settings: a sandboxed app's container exists only
// once it has run, which kit leaves the person to do.
func (p *Prefs) ensureContainer(ctx context.Context, id, app string) error {
	if p.hasFolder(id) || !p.sandboxed(ctx, app) {
		return nil
	}
	return errNotOpened
}

// sandboxed reports whether the app at app is sandboxed: its entitlements,
// as codesign reads them, turn com.apple.security.app-sandbox on. An app can
// declare it off, and then macOS makes it no container: its settings are in
// its domain, as any app's.
func (p *Prefs) sandboxed(ctx context.Context, app string) bool {
	res, _ := p.Run.Run(ctx, runner.Command{Name: "codesign", Args: []string{"-d", "--entitlements", "-", "--xml", app}})
	v, _ := plist.Decode(res.Stdout)
	entitlements, _ := v.(map[string]any)
	on, _ := entitlements["com.apple.security.app-sandbox"].(bool)
	return on
}

// appName is the app at app by the name its bundle has, as the Finder shows
// it; a helper inside another app named no more than its bundle id, as
// Fantastical's is, by the app it's in: Fantastical's helper.
func appName(app string) string {
	name := strings.TrimSuffix(filepath.Base(app), ".app")
	if outer, ok := insideOf(app); ok && name == apps.BundleID(app) {
		return appName(outer) + "'s helper"
	}
	return name
}

// insideOf is the app the helper app at app is inside, if it's in one.
func insideOf(app string) (string, bool) {
	i := strings.LastIndex(app, ".app/Contents/")
	if i < 0 {
		return "", false
	}
	return app[:i+len(".app")], true
}

// restoreDomain replaces a domain's live settings (target's, when testing
// into a scratch domain) with its stored copy, through cfprefsd: the stored
// copy checked first, the live settings saved, then read back and compared.
func (p *Prefs) restoreDomain(ctx context.Context, stored, target, saved string) error {
	data, err := os.ReadFile(stored)
	if err != nil {
		return errors.New("its saved copy couldn't be read")
	}
	v, err := plist.Decode(data)
	wanted, _ := v.(map[string]any)
	if err != nil || len(wanted) == 0 {
		return errors.New("its saved copy is empty")
	}
	current, err := p.export(ctx, target)
	if err != nil {
		return errors.New("its live settings couldn't be read, to save them first")
	}
	if err := p.saveLive(target, current, saved); err != nil {
		return err
	}
	// Import merges: deleted first, for an exact restore.
	_, _ = p.Run.Run(ctx, runner.Command{Name: "defaults", Args: []string{"delete", target}})
	if _, err := p.Run.Run(ctx, runner.Command{Name: "defaults", Args: []string{"import", target, stored}}); err != nil {
		return errors.New("macOS didn't take them")
	}
	back, err := p.export(ctx, target)
	if err != nil || !plist.Equal(stripVolatile(back), stripVolatile(wanted)) {
		return errors.New("macOS took them, but they read back different")
	}
	return nil
}

// saveLive saves a domain's live settings, current, in saved, before a
// restore changes them: nothing, for none.
func (p *Prefs) saveLive(domain string, current map[string]any, saved string) error {
	if len(current) == 0 {
		return nil
	}
	backup, err := plist.Encode(current)
	if err == nil {
		err = writeIfChanged(filepath.Join(saved, domain+".plist"), backup)
	}
	if err != nil {
		return errors.New("its live settings couldn't be saved first")
	}
	return nil
}

// Restore puts settings from the store back on the Mac: every stored domain
// whose app is installed and closed (the rest wait, pending), then each
// domain's kept keys merged into it (restoreKeys), then the settings files
// that differ, each live copy saved first, then the process a line names
// of each it changed restarted, once (restartAll). A full
// restore switches capture on, what it couldn't restore held aside, so capture
// leaves it be: kept till its app is installed; waiting for its app to
// quit; its app for the person to open once; or, failed otherwise, for kit
// prefs restore --pending. Domains named are held as they wait, kept, or
// their apps to open, as a full restore holds them, what failed otherwise
// failing alone, unless held already; but from another Mac than the one
// what's held is from. Never quits an app but a windowless helper,
// which it opens and quits itself, starting it again if it was running.
// From another Mac's folder, or onto other hardware, the settings bound to
// one Mac are left out.
func (p *Prefs) Restore(ctx context.Context, opts RestoreOptions) (RestoreReport, error) {
	report := RestoreReport{From: opts.From, DryRun: opts.DryRun, As: opts.As, Waiting: map[string]string{}, Kept: map[string]string{}, ToOpen: map[string]string{}, Failed: map[string]string{}, FilesFailed: map[string]string{}, Apps: map[string]App{}, Held: map[string]KeysHeld{}}
	if report.From == "" {
		report.From = p.Mac
	}
	rec, err := p.Load()
	if err != nil {
		return report, err
	}
	named := slices.Clone(opts.Domains)
	full := len(named) == 0 && !opts.Pending
	var files map[string]bool
	before := heldIn(rec.Pending)
	if opts.Unattended && !opts.Pending {
		return report, errors.New("an unattended restore restores what's waiting alone")
	}
	if opts.Pending {
		if len(named) > 0 || opts.As != "" || opts.At != "" {
			return report, errors.New("--pending restores what's waiting: no domains, --as or --at with it")
		}
		if rec.Pending == nil || len(rec.Pending.Domains)+len(rec.Pending.Files) == 0 {
			return report, nil
		}
		if opts.Unattended && !before.anyToTry(p.readyIn(rec.Pending)) {
			return report, nil
		}
	}
	if !opts.DryRun && !p.HasFullDiskAccess() {
		return report, ErrNoAccess
	}
	unlock, err := p.lockCapture(ctx)
	if err != nil {
		return report, err
	}
	defer unlock()
	// Read again under the lock, as a pass that ran meanwhile may have
	// changed what's held.
	if rec, err = p.Load(); err != nil {
		return report, err
	}
	before = heldIn(rec.Pending)
	if opts.Pending {
		if rec.Pending == nil {
			return report, nil
		}
		report.From, named = rec.Pending.From, slices.Clone(rec.Pending.Domains)
		if !opts.Unattended {
			files = maps.Clone(before.files)
		}
	}
	if err := p.ensureClone(ctx); err != nil {
		return report, err
	}
	// Offline, or refused, the clone's restored from as it is.
	_ = p.repo().Pull(ctx)
	store := filepath.Join(p.Clone, report.From)
	if opts.At != "" {
		dir, commit, date, cleanup, err := p.snapshot(ctx, report.From, opts.At)
		if err != nil {
			return report, err
		}
		defer cleanup()
		store, report.Commit, report.At = dir, commit, date
	}
	domainsDir, keyedDir, filesDir := filepath.Join(store, "domains"), filepath.Join(store, keysDir), filepath.Join(store, "files")
	stored, storedKeyed := storedIn(domainsDir), storedIn(keyedDir)
	if len(stored)+len(storedKeyed)+len(storedFiles(filesDir)) == 0 {
		return report, fmt.Errorf("no settings stored for %s", report.From)
	}
	saved := filepath.Join(p.State, backupsDir, p.Now().Format("2006-01-02-150405"))

	if opts.As != "" {
		if len(named) != 1 || !slices.Contains(stored, named[0]) {
			return report, errors.New("--as takes exactly one stored domain")
		}
		report.Restored = named
		if opts.DryRun {
			return report, nil
		}
		err := p.restoreDomain(ctx, filepath.Join(domainsDir, named[0]+".plist"), opts.As, saved)
		report.Saved = savedIfAny(saved)
		return report, err
	}

	bound, err := p.machineBound(ctx, report.From, store)
	if err != nil {
		return report, err
	}
	domains, keyed := p.byKeys(named)
	switch {
	case full:
		domains, keyed = p.allStored(stored, storedKeyed, bound)
	case !opts.Pending:
		if missing := notStored(domains, keyed, stored, storedKeyed); len(missing) > 0 {
			return report, fmt.Errorf("not in the store: %s", strings.Join(missing, ", "))
		}
	case opts.Unattended:
		keyed = slices.DeleteFunc(keyed, func(k Keys) bool { return before.failed[k.Domain] })
	}

	installed, containers, restart := p.installedApps(), map[string]error{}, map[string]bool{}
	for _, domain := range domains {
		if opts.Unattended && before.failed[domain] {
			continue
		}
		if !slices.Contains(stored, domain) {
			report.Failed[domain] = "not in the store"
			continue
		}
		// A domain named by hand is restored even without an app; pending
		// ones are kept until their app is installed.
		owners := p.owningApps(domain, installed)
		if len(owners) == 0 && (full || opts.Pending) {
			report.Kept[domain] = keptWhy
			continue
		}
		p.restoreOwned(ctx, &report, domain, owners, installed, restoring{
			stored: filepath.Join(domainsDir, domain+".plist"), saved: saved, dryRun: opts.DryRun, containers: containers, restart: restart,
		})
	}
	p.restartHelpers(ctx, restart)
	how := merging{dir: keyedDir, saved: saved, dryRun: opts.DryRun}
	if opts.Pending {
		how.held = before.keyed
	}
	processes := map[string]bool{}
	p.restoreKeys(ctx, &report, keyed, how, processes)

	if full || len(files) > 0 {
		report.Files, report.FilesFailed = p.restoreFiles(filesDir, bound, files, saved, opts.DryRun, processes)
	}
	p.restartAll(ctx, processes)
	report.Saved = savedIfAny(saved)
	if opts.DryRun || opts.At != "" {
		return report, nil
	}
	commit := p.head(ctx)
	return report, p.update(func(r *Record) {
		switch {
		case full:
			r.Pending = report.held(heldIn(nil), true, true, true).pending(report.From)
			r.Restored = &Restored{From: report.From, Commit: commit, At: p.Now()}
			r.On, r.OnAt = "restored from "+report.From+" "+p.Now().Format("2006-01-02 15:04"), p.Now()
		case r.Pending == nil || r.Pending.From == report.From:
			r.Pending = report.held(heldIn(r.Pending), !opts.Pending, false, files != nil).pending(report.From)
		}
	})
}

// held is what h holds once this restore's done: what it restored taken
// off; what it couldn't, of what h held, put on as it found it, as is, of
// all it tried, what waits, is kept, or has its app to open, when waits
// says, and what failed otherwise, when failed says; but an app to open
// that's running, open still, as it stays to be quit; and, when it tried
// them (files), the settings files that failed in place of those held. A
// domain kept by its keys that left items out is put on whatever it was
// tried by, with what was written of it; one changed since, taken off.
func (r RestoreReport) held(h held, waits, failed, files bool) held {
	for _, d := range slices.Concat(r.Restored, r.Rearranged) {
		h.drop(d)
	}
	for d, why := range r.waits() {
		app, toOpen := h.open[d]
		switch {
		case toOpen && running(why):
			h.toOpen(d, app, why)
		case waits || h.domains[d] || why == LeftOutWhy:
			h.hold(d, why)
		}
	}
	for d, kh := range r.Held {
		if h.domains[d] {
			h.keyed[d] = kh
		}
	}
	for d, why := range r.ToOpen {
		if waits || h.domains[d] {
			h.toOpen(d, r.Apps[d], why)
		}
	}
	for d, why := range r.Failed {
		if failed || h.domains[d] {
			h.fail(d, why)
		}
	}
	if files {
		for f := range h.files {
			h.drop(f)
		}
		for f, why := range r.FilesFailed {
			h.failFile(f, why)
		}
	}
	return h
}

// waits are the domains r left waiting for their apps, or kept till
// they're installed, each with why.
func (r RestoreReport) waits() map[string]string {
	all := make(map[string]string, len(r.Waiting)+len(r.Kept))
	maps.Copy(all, r.Waiting)
	maps.Copy(all, r.Kept)
	return all
}

// RestoreInstalled restores what's held for apps installed since, as the
// hourly pass does, for kit apply to run once it's installed apps, before
// they're first opened: nothing at all, but when capture's on and a
// domain kept till its app is installed has its app now, or one kept by
// its keys has a file of what its restore left out here now (keysReady).
func (p *Prefs) RestoreInstalled(ctx context.Context) (RestoreReport, error) {
	rec, err := p.Load()
	if err != nil || rec.On == "" || rec.Pending == nil {
		return RestoreReport{}, err
	}
	if len(p.keptFor(rec.Pending, nil)) == 0 {
		return RestoreReport{}, nil
	}
	return p.Restore(ctx, RestoreOptions{Pending: true, Unattended: true})
}

// RestoreKept restores the domains kept till their apps were installed
// that belong to the apps of ids, installed since, alone, for kit to run
// straight after it installs them, before they're first opened: nothing at
// all, but when capture's on and one has a domain kept. The rest held stay
// as they are.
func (p *Prefs) RestoreKept(ctx context.Context, ids []string) (RestoreReport, error) {
	rec, err := p.Load()
	if err != nil || rec.On == "" || rec.Pending == nil || len(ids) == 0 {
		return RestoreReport{}, err
	}
	domains := p.keptFor(rec.Pending, ids)
	if len(domains) == 0 {
		return RestoreReport{}, nil
	}
	return p.Restore(ctx, RestoreOptions{From: rec.Pending.From, Domains: domains})
}

// keptFor are the domains held kept till their apps are installed whose
// apps are installed now: of the apps of ids alone, given any. Given none,
// those held for what their restores left out, something of it here now,
// too (keysReady): a restore of named domains merges them whatever's
// changed since, which only the pass of what's held looks at.
func (p *Prefs) keptFor(held *Pending, ids []string) []string {
	installed, ready := p.installedApps(), keysReady(held)
	var domains []string
	for _, d := range held.Domains {
		switch held.Why[d] {
		case keptWhy:
			owners := p.owningApps(d, installed)
			if len(owners) > 0 && (ids == nil || slices.ContainsFunc(owners, func(id string) bool { return slices.Contains(ids, id) })) {
				domains = append(domains, d)
			}
		case LeftOutWhy:
			if ids == nil && ready(d) {
				domains = append(domains, d)
			}
		}
	}
	return domains
}

// owned reports whether an installed app uses a domain.
func (p *Prefs) owned() func(domain string) bool {
	installed := p.installedApps()
	return func(d string) bool { return len(p.owningApps(d, installed)) > 0 }
}

// readyIn reports whether a domain held kept, as held has it, could come
// back now: its app installed (owned), or something its restore left out
// on this Mac (keysReady).
func (p *Prefs) readyIn(held *Pending) func(domain string) bool {
	owned, ready := p.owned(), keysReady(held)
	return func(d string) bool { return owned(d) || ready(d) }
}

// AppName is the installed app whose bundle id is id, by the name its
// bundle has, as the Finder shows it: id, when none is installed.
func (p *Prefs) AppName(id string) string {
	if app, ok := p.installedApps()[id]; ok {
		return appName(app)
	}
	return id
}

// Apps are the bundle ids of the apps installed, sorted.
func (p *Prefs) Apps() []string {
	return slices.Sorted(maps.Keys(p.installedApps()))
}

// restoring is how a domain is restored: from its stored copy, the live
// settings saved first in saved; dryRun, only saying it would be.
// containers are whether each app has its container, by bundle id, in
// this restore, so an app with several domains is looked at once; restart,
// whether each windowless helper kit quit was running before.
type restoring struct {
	stored, saved string
	dryRun        bool
	containers    map[string]error
	restart       map[string]bool
}

// restoreOwned restores domain, whose apps are owners, of those installed,
// into report: waiting while an app of its own is running; then, its
// windowless helpers readied, while one's running still, or its folder
// hasn't come; its app to open when its settings folder isn't there;
// failed, as restoreDomain fails; else restored.
func (p *Prefs) restoreOwned(ctx context.Context, report *RestoreReport, domain string, owners []string, installed map[string]string, how restoring) {
	app := func(id string) App { return App{ID: id, Name: appName(installed[id])} }
	runs := func(helpers bool) bool {
		i := slices.IndexFunc(owners, func(id string) bool { return windowless(installed[id]) == helpers && p.running(ctx, id) })
		if i >= 0 {
			report.Waiting[domain], report.Apps[domain] = app(owners[i]).Name+" is running", app(owners[i])
		}
		return i >= 0
	}
	if runs(false) {
		return
	}
	if !how.dryRun {
		p.readyHelpers(ctx, owners, installed, how)
	}
	if runs(true) {
		return
	}
	if how.dryRun {
		report.Restored = append(report.Restored, domain)
		return
	}
	for _, id := range owners {
		err, made := how.containers[id]
		if !made {
			err = p.ensureContainer(ctx, id, installed[id])
			how.containers[id] = err
		}
		if err == nil {
			continue
		}
		held := report.ToOpen
		if errors.Is(err, errNoFolderYet) {
			held = report.Waiting
		}
		held[domain], report.Apps[domain] = err.Error(), app(id)
		return
	}
	if err := p.restoreDomain(ctx, how.stored, domain, how.saved); err != nil {
		report.Failed[domain] = err.Error()
		if len(owners) > 0 {
			report.Apps[domain] = app(owners[0])
		}
		return
	}
	report.Restored = append(report.Restored, domain)
}

// storedIn are the domains with a stored copy in dir, sorted: none when
// there's no dir.
func storedIn(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var stored []string
	for _, e := range entries {
		if d, ok := strings.CutSuffix(e.Name(), ".plist"); ok {
			stored = append(stored, d)
		}
	}
	return stored
}

// savedIfAny is saved when a restore saved anything there, else "".
func savedIfAny(saved string) string {
	if _, err := os.Stat(saved); err == nil {
		return saved
	}
	return ""
}

// machineBound are the settings left out of a restore from store, the
// folder of the Mac from: none when it's this Mac's own folder, owned by
// this hardware; [prefs machine-bound] from another Mac's, or onto other
// hardware (a replacement Mac given the same name).
func (p *Prefs) machineBound(ctx context.Context, from, store string) ([]string, error) {
	if from != p.Mac {
		return p.Lists.MachineBound, nil
	}
	owner, owned, err := readOwner(store)
	if err != nil || !owned {
		return nil, err
	}
	hardware, err := p.Hardware(ctx)
	if err != nil || hardware != owner.Hardware {
		return p.Lists.MachineBound, nil
	}
	return nil, nil
}

// restoreFiles puts back the stored settings files that differ from the
// live ones, saving each live one first, those bound to one Mac left out,
// and, given only, just those, by their paths from ~ (or /), noting in
// restart the process the line of each it put back names: how many it put
// back, and those that failed, each with why.
func (p *Prefs) restoreFiles(files string, bound []string, only map[string]bool, saved string, dryRun bool, restart map[string]bool) (int, map[string]string) {
	var expanded []string
	for _, b := range bound {
		expanded = append(expanded, p.expand(b))
	}
	n, failed := 0, map[string]string{}
	for _, stored := range storedFiles(files) {
		target := p.livePath(files, stored)
		name := tilde.Shown(p.Home, target)
		if matches(target, expanded) || only != nil && !only[name] {
			continue
		}
		back, err := p.restoreFile(files, stored, target, saved, dryRun)
		switch {
		case err != nil:
			failed[name] = err.Error()
		case back:
			n++
			if !dryRun {
				p.restartFor(target, restart)
			}
		}
	}
	return n, failed
}

// restoreFile puts the stored settings file back at target, unless it's the
// same there already, the live one saved first: whether it did, or would.
func (p *Prefs) restoreFile(files, stored, target, saved string, dryRun bool) (bool, error) {
	want, err := os.ReadFile(stored)
	if err != nil {
		return false, errors.New("its saved copy couldn't be read")
	}
	current, err := os.ReadFile(target)
	if err == nil && bytes.Equal(current, want) {
		return false, nil
	}
	if dryRun {
		return true, nil
	}
	mode := fs.FileMode(0o644)
	if err == nil {
		if info, statErr := os.Stat(target); statErr == nil {
			mode = info.Mode().Perm()
		}
		rel, _ := filepath.Rel(files, stored)
		if err := writeIfChanged(filepath.Join(saved, "files", rel), current); err != nil {
			return false, errors.New("its live copy couldn't be saved first")
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return false, errors.New("it couldn't be put in place")
	}
	if err := whole.Write(target, want, mode); err != nil {
		return false, errors.New("it couldn't be put in place")
	}
	return true, nil
}
