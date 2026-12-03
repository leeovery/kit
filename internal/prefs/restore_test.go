package prefs_test

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/prefs"
)

// app makes an app bundle in dir whose Info.plist names id, with helper
// apps inside it.
func (w *world) app(t *testing.T, dir, name, id string, helpers ...[2]string) string {
	t.Helper()
	path := filepath.Join(dir, name+".app")
	w.write(t, filepath.Join(path, "Contents", "Info.plist"), stored(t, map[string]any{"CFBundleIdentifier": id}))
	for _, h := range helpers {
		w.write(t, filepath.Join(path, "Contents", "Library", "LoginItems", h[0]+".app", "Contents", "Info.plist"), stored(t, map[string]any{"CFBundleIdentifier": h[1]}))
	}
	return path
}

// sandboxedApp is codesign's entitlements of a sandboxed app, as it prints
// them.
const sandboxedApp = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>com.apple.security.app-sandbox</key><true/></dict></plist>`

// closed scripts each app of ids as not running.
func (w *world) closed(ids ...string) {
	for _, id := range ids {
		w.fake.On("osascript", "-e", `application id "`+id+`" is running`).Prints("false\n")
	}
}

// imports scripts restoring domain: its live settings, the delete and the
// import of the stored copy, and the settings read back.
func (w *world) imports(t *testing.T, domain, from string, live, after map[string]any) {
	t.Helper()
	file := filepath.Join(w.clone, from, "domains", domain+".plist")
	w.exports(t, domain, live)
	w.fake.On("defaults", "delete", domain)
	w.fake.On("defaults", "import", domain, file).Does(func() { w.exports(t, domain, after) })
}

func TestRestoreFindsEachAppAndWaitsForTheRest(t *testing.T) {
	w := newWorld(t, prefs.Lists{
		Apps:         [][2]string{{"com.vendor.updater", "com.vendor.app"}},
		MachineBound: []string{"io.tailnet.*", "~/.config/tool/local.json"},
	})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "owner"), "hardware HW-THIS\n")
	theme := map[string]any{"Theme": "dark"}
	for _, d := range []string{"com.example.app", "com.example.app.helper", "com.vendor.updater", "group.com.shared", "ABCDE12345.com.example.app", "com.example.running", "com.example.missing", "io.tailnet.client"} {
		w.write(t, filepath.Join(store, "domains", d+".plist"), stored(t, theme))
	}
	w.write(t, filepath.Join(store, "files", ".config", "tool", "settings.json"), "new settings")
	w.write(t, filepath.Join(store, "files", ".config", "tool", "same.json"), "same")
	w.write(t, filepath.Join(store, "files", ".config", "tool", "local.json"), "this Mac's")
	w.write(t, filepath.Join(store, "files", ".config", "tool", ".hidden"), "a dot-file's settings")
	w.write(t, filepath.Join(w.home, ".config", "tool", "settings.json"), "old settings")
	w.write(t, filepath.Join(w.home, ".config", "tool", "same.json"), "same")
	w.write(t, filepath.Join(w.home, ".config", "tool", "local.json"), "this Mac's")

	w.app(t, w.apps, "Example", "com.example.app")
	w.app(t, w.apps, "Vendor", "com.vendor.app")
	w.app(t, w.apps, "Shared One", "com.shared.one")
	w.app(t, w.apps, "Shared Two", "com.shared.two")
	w.app(t, w.apps, "Running", "com.example.running")
	w.app(t, w.apps, "Tailnet", "io.tailnet.client")
	w.closed("com.example.app", "com.vendor.app", "com.shared.one", "com.shared.two", "io.tailnet.client")
	w.fake.On("osascript", "-e", `application id "com.example.running" is running`).Prints("true\n")
	for _, id := range []string{"com.example.app", "com.vendor.app", "com.shared.one", "com.shared.two", "io.tailnet.client"} {
		w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", w.p.AppDirs[0]+"/"+map[string]string{"com.example.app": "Example", "com.vendor.app": "Vendor", "com.shared.one": "Shared One", "com.shared.two": "Shared Two", "io.tailnet.client": "Tailnet"}[id]+".app").Prints("<plist><dict/></plist>")
	}
	for _, d := range []string{"com.example.app", "com.example.app.helper", "com.vendor.updater", "group.com.shared", "ABCDE12345.com.example.app", "io.tailnet.client"} {
		w.imports(t, d, "laptop", map[string]any{"Theme": "light"}, theme)
	}
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(report.Restored)
	if want := []string{"ABCDE12345.com.example.app", "com.example.app", "com.example.app.helper", "com.vendor.updater", "group.com.shared", "io.tailnet.client"}; !slices.Equal(report.Restored, want) {
		t.Errorf("restored %q, want %q (this Mac's own folder, so its machine-bound settings too)", report.Restored, want)
	}
	if report.Waiting["com.example.running"] != "Running is running" || report.Kept["com.example.missing"] != "kept till its app is installed" || len(report.Waiting) != 1 || len(report.Failed) > 0 {
		t.Errorf("waiting %v, kept %v, failed %v; want the running app's waiting, the one not installed kept", report.Waiting, report.Kept, report.Failed)
	}
	if report.Files != 2 || w.read(t, filepath.Join(w.home, ".config", "tool", "settings.json")) != "new settings" || w.read(t, filepath.Join(w.home, ".config", "tool", ".hidden")) != "a dot-file's settings" {
		t.Errorf("files %d; settings.json = %q", report.Files, w.read(t, filepath.Join(w.home, ".config", "tool", "settings.json")))
	}
	if got := w.read(t, filepath.Join(report.Saved, "files", ".config", "tool", "settings.json")); got != "old settings" {
		t.Errorf("the live file saved as %q", got)
	}
	if got := w.read(t, filepath.Join(report.Saved, "com.example.app.plist")); got != stored(t, map[string]any{"Theme": "light"}) {
		t.Errorf("the live settings saved as %q", got)
	}
	rec, _ := w.p.Load()
	if rec.On == "" || rec.Restored == nil || rec.Restored.Commit != "abc123" || rec.Pending == nil || !slices.Equal(rec.Pending.Domains, []string{"com.example.missing", "com.example.running"}) {
		t.Errorf("record = %+v, pending %+v", rec, rec.Pending)
	}
	if got, want := report.Summary(), "restored 6 domains and 2 files from laptop; 1 waiting for their apps; 1 kept for apps not installed; previous settings saved in "+report.Saved; got != want {
		t.Errorf("Summary() = %q, want %q", got, want)
	}
}

// Onto other hardware, as a replacement Mac given the same name, or from
// another Mac's folder, settings bound to one Mac stay behind.
func TestRestoreLeavesMachineBoundSettingsOnOtherHardware(t *testing.T) {
	for _, c := range []struct{ name, from, owner string }{
		{"a replacement Mac with the same name", "laptop", "HW-OLD"},
		{"another Mac's folder", "studio", "HW-THIS"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, prefs.Lists{MachineBound: []string{"io.tailnet.*", "~/.config/tool/local.json"}})
			store := filepath.Join(w.clone, c.from)
			w.write(t, filepath.Join(store, "owner"), "hardware "+c.owner+"\n")
			w.write(t, filepath.Join(store, "domains", "io.tailnet.client.plist"), stored(t, map[string]any{"Node": "old"}))
			w.write(t, filepath.Join(store, "files", ".config", "tool", "local.json"), "the old Mac's")
			w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
			report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{From: c.from})
			if err != nil || len(report.Restored) != 0 || report.Files != 0 {
				t.Errorf("Restore() = %+v, %v; want Tailscale's identity and the local file left", report, err)
			}
			if _, err := os.Stat(filepath.Join(w.home, ".config", "tool", "local.json")); !os.IsNotExist(err) {
				t.Error("the machine-bound file was restored")
			}
		})
	}
}

// A domain named is restored even without its app; one that reads back
// different fails, its live settings saved.
func TestRestoreNamedDomains(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "domains", "com.example.loose.plist"), stored(t, map[string]any{"A": int64(1)}))
	w.write(t, filepath.Join(store, "domains", "com.example.stubborn.plist"), stored(t, map[string]any{"A": int64(1)}))
	w.imports(t, "com.example.loose", "laptop", map[string]any{}, map[string]any{"A": int64(1)})
	w.imports(t, "com.example.stubborn", "laptop", map[string]any{"A": int64(2)}, map[string]any{"A": int64(2)})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Domains: []string{"com.example.loose", "com.example.stubborn"}})
	if err != nil || !slices.Equal(report.Restored, []string{"com.example.loose"}) || report.Failed["com.example.stubborn"] != "macOS took them, but they read back different" {
		t.Errorf("Restore() = %+v, %v", report, err)
	}
	if rec, _ := w.p.Load(); rec.On != "" {
		t.Error("restoring named domains switched capture on: only a full restore does")
	}
	if _, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Domains: []string{"com.example.absent"}}); err == nil || !strings.Contains(err.Error(), "not in the store: com.example.absent") {
		t.Errorf("Restore(absent) = %v", err)
	}
}

// Domains named that wait for their apps, running, or to be opened once,
// are held, as a full restore holds them, so the next capture leaves their
// stored copies be, even gone from the Mac; one that failed otherwise isn't.
func TestANamedRestoreHoldsWhatWaits(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	writeRecord(t, w.state, `{"on": "started fresh"}`)
	store := filepath.Join(w.clone, "laptop")
	theme := stored(t, map[string]any{"Theme": "dark"})
	for _, d := range []string{"com.example.running", "com.example.boxed", "com.example.stubborn"} {
		w.write(t, filepath.Join(store, "domains", d+".plist"), theme)
	}
	w.app(t, w.apps, "Running", "com.example.running")
	w.fake.On("osascript", "-e", `application id "com.example.running" is running`).Prints("true\n")
	boxed := w.app(t, w.apps, "Boxed", "com.example.boxed")
	w.closed("com.example.boxed")
	w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", boxed).Prints(sandboxedApp)
	w.imports(t, "com.example.stubborn", "laptop", map[string]any{"Theme": "light"}, map[string]any{"Theme": "light"})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Domains: []string{"com.example.running", "com.example.boxed", "com.example.stubborn"}})
	if err != nil || report.Waiting["com.example.running"] == "" || report.ToOpen["com.example.boxed"] == "" || report.Failed["com.example.stubborn"] == "" {
		t.Fatalf("Restore() = %+v, %v; want one waiting, one to open, one failed", report, err)
	}
	rec, _ := w.p.Load()
	if rec.Pending == nil || rec.Pending.From != "laptop" || !slices.Equal(rec.Pending.Domains, []string{"com.example.boxed", "com.example.running"}) || rec.Pending.Open["com.example.boxed"].ID != "com.example.boxed" {
		t.Fatalf("pending = %+v; want the running app's and the one to open held, the failed one not", rec.Pending)
	}

	w.fake.On("defaults", "domains").Prints("com.example.other, com.example.stubborn\n")
	w.exports(t, "com.example.other", map[string]any{"Theme": "dark"})
	w.pushes(t, "Capture 2026-10-06 03:00: 1 changed, 1 new\n\nnew: com.example.other\nchanged: com.example.stubborn\nclaimed: the folder, for this Mac's hardware",
		"?? laptop/.gitignore\x00?? laptop/domains/com.example.other.plist\x00 M laptop/domains/com.example.stubborn.plist\x00?? laptop/owner\x00",
		[]string{"laptop/.gitignore", "laptop/domains/com.example.other.plist", "laptop/domains/com.example.stubborn.plist", "laptop/owner"},
		[]string{"laptop/.gitignore", "laptop/domains/com.example.other.plist", "laptop/owner"})
	if _, err := w.p.Capture(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"com.example.running", "com.example.boxed"} {
		if got := w.read(t, filepath.Join(store, "domains", d+".plist")); got != theme {
			t.Errorf("after a capture, %s's stored copy = %q; want it kept, held, though gone from the Mac", d, got)
		}
	}
}

// A domain whose live settings can't be read, to save them first, fails
// before they're deleted: nothing's lost should the import then fail.
func TestRestoreNeverDeletesWhatItCouldntSave(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	w.write(t, filepath.Join(w.clone, "laptop", "domains", "com.example.app.plist"), stored(t, map[string]any{"A": true}))
	w.fake.On("defaults", "export", "com.example.app", "-").Exits(1)
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Domains: []string{"com.example.app"}})
	if err != nil || report.Failed["com.example.app"] != "its live settings couldn't be read, to save them first" {
		t.Errorf("Restore() = %+v, %v; want it failed, saying why", report, err)
	}
	for _, c := range w.fake.Calls() {
		if strings.HasPrefix(c, "defaults delete") || strings.HasPrefix(c, "defaults import") {
			t.Errorf("ran %s: want nothing deleted or imported", c)
		}
	}
}

// A settings file that can't be put back fails alone, named with why: the
// rest of the restore goes on, capture's switched on, the restore recorded,
// and the file held aside with the domains waiting, each with why, till
// --pending puts it back.
func TestRestoreHoldsAFailedFileAside(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "domains", "com.example.missing.plist"), stored(t, map[string]any{"A": true}))
	w.write(t, filepath.Join(store, "files", ".config", "tool", "settings.json"), "saved settings")
	w.write(t, filepath.Join(store, "files", ".config", "other.json"), "other settings")
	// A file where its folder should be: the settings file can't go there.
	w.write(t, filepath.Join(w.home, ".config", "tool"), "in the way")
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	if err != nil || report.Files != 1 || report.FilesFailed["~/.config/tool/settings.json"] != "it couldn't be put in place" {
		t.Errorf("Restore() = %+v, %v; want the other file back, this one failed, with why", report, err)
	}
	if got := report.Summary(); !strings.HasSuffix(got, "; 1 kept for apps not installed; 1 failed") {
		t.Errorf("Summary() = %q, want the failed file counted", got)
	}
	rec, _ := w.p.Load()
	want := &prefs.Pending{From: "laptop", Domains: []string{"com.example.missing"}, Files: []string{"~/.config/tool/settings.json"},
		Why: map[string]string{"com.example.missing": "kept till its app is installed", "~/.config/tool/settings.json": "it couldn't be put in place"}}
	if rec.On == "" || rec.Restored == nil || !reflect.DeepEqual(rec.Pending, want) {
		t.Errorf("record = %+v, pending %+v; want capture on, the restore recorded, and pending %+v", rec, rec.Pending, want)
	}

	if err := os.Remove(filepath.Join(w.home, ".config", "tool")); err != nil {
		t.Fatal(err)
	}
	report, err = w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true})
	if err != nil || report.Files != 1 || len(report.FilesFailed) != 0 || w.read(t, filepath.Join(w.home, ".config", "tool", "settings.json")) != "saved settings" {
		t.Errorf("Restore(--pending) = %+v, %v; want the held file put back", report, err)
	}
	if rec, _ := w.p.Load(); rec.Pending == nil || len(rec.Pending.Files) != 0 || !reflect.DeepEqual(rec.Pending.Why, map[string]string{"com.example.missing": "kept till its app is installed"}) {
		t.Errorf("pending = %+v, want the file off it, the domain left with why", rec.Pending)
	}
}

// A store holding settings files alone, as a Mac declaring [prefs files]
// and no app's settings saves, is restored from; one holding nothing at all
// is refused.
func TestAStoreOfSettingsFilesAloneIsRestored(t *testing.T) {
	w := newWorld(t, prefs.Lists{Files: files("~/.config/tool/settings.json")})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	if _, err := w.p.Restore(t.Context(), prefs.RestoreOptions{}); err == nil || err.Error() != "no settings stored for laptop" {
		t.Errorf("Restore() from an empty store = %v, want it refused", err)
	}
	w.write(t, filepath.Join(w.clone, "laptop", "files", ".config", "tool", "settings.json"), "saved settings")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	if err != nil || report.Files != 1 || w.read(t, filepath.Join(w.home, ".config", "tool", "settings.json")) != "saved settings" {
		t.Errorf("Restore() = %+v, %v; want the file put back", report, err)
	}
}

// A sandboxed app with its container, as one opened once has, is restored
// as any app is, nothing opened.
func TestRestoreRestoresASandboxedAppWithItsContainer(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "domains", "com.example.boxed.plist"), stored(t, map[string]any{"A": true}))
	w.write(t, filepath.Join(w.home, "Library", "Containers", "com.example.boxed", ".made"), "")
	w.app(t, w.apps, "Boxed", "com.example.boxed")
	w.closed("com.example.boxed")
	w.imports(t, "com.example.boxed", "laptop", map[string]any{}, map[string]any{"A": true})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	if err != nil || !slices.Equal(report.Restored, []string{"com.example.boxed"}) || len(w.opened()) != 0 {
		t.Errorf("Restore() = %+v, %v, opened %q; want it restored, nothing opened", report, err, w.opened())
	}
}

// entitled is codesign's entitlements of an app declaring sandbox, as it
// prints them: the app sandbox's key set to it, or none, for "".
func entitled(sandbox string) string {
	key := ""
	if sandbox != "" {
		key = "<key>com.apple.security.app-sandbox</key><" + sandbox + "/>"
	}
	return `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "https://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` +
		key + `<key>com.apple.security.network.client</key><true/></dict></plist>`
}

// An app is sandboxed only when its entitlements turn the app sandbox on:
// one with no container yet is held for the person to open, kit opening
// nothing; one declaring it off, as some do, or not at all, or unsigned,
// has no container to wait for, and its settings are restored straight to
// its domain, none to open.
func TestRestoreTakesAnAppAsSandboxedOnlyWhenItsEntitlementIsOn(t *testing.T) {
	for _, tt := range []struct {
		name, entitlements string
		sandboxed          bool
	}{
		{"on", entitled("true"), true},
		{"off", entitled("false"), false},
		{"not declared", entitled(""), false},
		{"unsigned", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, prefs.Lists{})
			w.write(t, filepath.Join(w.clone, "laptop", "domains", "com.example.monitor.plist"), stored(t, map[string]any{"A": true}))
			app := w.app(t, w.apps, "Monitor", "com.example.monitor")
			w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", app).Prints(tt.entitlements)
			w.closed("com.example.monitor")
			w.imports(t, "com.example.monitor", "laptop", map[string]any{}, map[string]any{"A": true})
			w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")

			report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
			rec, _ := w.p.Load()
			switch {
			case err != nil:
				t.Fatalf("Restore() error = %v", err)
			case tt.sandboxed && (len(w.opened()) != 0 || report.ToOpen["com.example.monitor"] == "" || len(w.p.ToOpen(t.Context(), rec)) != 1):
				t.Errorf("Restore() = %+v, opened %q; want nothing opened, the app held to open", report, w.opened())
			case !tt.sandboxed && (!slices.Equal(report.Restored, []string{"com.example.monitor"}) || len(w.opened()) != 0 || len(report.ToOpen) != 0 || rec.Pending != nil):
				t.Errorf("Restore() = %+v, opened %q, pending %+v; want its settings restored to its domain, no app opened, nothing held", report, w.opened(), rec.Pending)
			}
		})
	}
}

// An app held to open that isn't sandboxed, as kit once took an app
// declaring its sandbox off to be, is no app to open: it never gets a
// settings folder. The next pass restores its settings to its domain.
func TestAnAppHeldToOpenThatIsntSandboxedIsRestored(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	writeRecord(t, w.state, `{"on": "restored", "pending": {"from": "laptop", "domains": ["com.example.monitor"],
		"open": {"com.example.monitor": {"id": "com.example.monitor", "name": "Monitor"}},
		"why": {"com.example.monitor": "opened once, it still has no settings folder"}}}`)
	w.write(t, filepath.Join(w.clone, "laptop", "domains", "com.example.monitor.plist"), stored(t, map[string]any{"A": true}))
	app := w.app(t, w.apps, "Monitor", "com.example.monitor")
	w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", app).Prints(entitled("false"))
	w.closed("com.example.monitor")
	rec, _ := w.p.Load()
	if got := w.p.ToOpen(t.Context(), rec); len(got) != 0 {
		t.Errorf("ToOpen() = %+v; want no app to open", got)
	}
	w.imports(t, "com.example.monitor", "laptop", map[string]any{}, map[string]any{"A": true})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true, Unattended: true})
	if err != nil || !slices.Equal(report.Restored, []string{"com.example.monitor"}) {
		t.Errorf("the next pass = %+v, %v; want its settings restored", report, err)
	}
	if rec, _ := w.p.Load(); rec.Pending != nil {
		t.Errorf("pending = %+v, want nothing held", rec.Pending)
	}
}

// A helper inside an app, named no more than its bundle id, as some are,
// team prefix and all, is named by the app it's in, as its to-do says it;
// one with a name of its own keeps it.
func TestAHelperIsNamedByItsApp(t *testing.T) {
	for _, tt := range []struct {
		helper, want string
	}{
		{"ABCDE12345.com.example.cal.helper", "Calendar Pro's helper"},
		{"Calendar Engine", "Calendar Engine"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			w := newWorld(t, prefs.Lists{})
			id := "ABCDE12345.com.example.cal.helper"
			w.write(t, filepath.Join(w.clone, "laptop", "domains", id+".plist"), stored(t, map[string]any{"A": true}))
			app := w.app(t, w.apps, "Calendar Pro", "com.example.cal", [2]string{tt.helper, id})
			helper := filepath.Join(app, "Contents", "Library", "LoginItems", tt.helper+".app")
			w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", helper).Prints(sandboxedApp)
			w.closed(id)
			w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
			report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
			if err != nil || report.Apps[id].Name != tt.want {
				t.Errorf("Restore() = %+v, %v; want the app named %s", report, err, tt.want)
			}
		})
	}
}

// An app installed is named as its bundle is; one that isn't, by its id.
func TestAppName(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	w.app(t, w.apps, "Example Editor", "com.example.editor")
	for id, want := range map[string]string{"com.example.editor": "Example Editor", "com.example.gone": "com.example.gone"} {
		if got := w.p.AppName(id); got != want {
			t.Errorf("AppName(%s) = %q, want %q", id, got, want)
		}
	}
}

// opened is the calls of w's fake that opened an app.
func (w *world) opened() []string {
	var out []string
	for _, c := range w.fake.Calls() {
		if strings.HasPrefix(c, "open ") {
			out = append(out, c)
		}
	}
	return out
}

// A sandboxed app with no settings folder is held for the person to open
// once, for all its domains, named, with why, kit opening nothing; a full
// restore switches capture on all the same. The hourly pass opens nothing:
// with no folder yet it leaves the app held, and once the folder's there
// and the app's closed, it brings its settings back.
func TestRestoreHoldsAnAppToOpenTillItsFolderIsThere(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	for _, d := range []string{"com.example.boxed", "com.example.boxed.extra", "com.example.later"} {
		w.write(t, filepath.Join(store, "domains", d+".plist"), stored(t, map[string]any{"A": true}))
	}
	app := w.app(t, w.apps, "Boxed App", "com.example.boxed")
	w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", app).Prints(sandboxedApp)
	w.closed("com.example.boxed")
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	why := "it has no settings folder till it's opened once"

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	boxed := prefs.App{ID: "com.example.boxed", Name: "Boxed App"}
	if err != nil || len(report.Restored) != 0 || report.ToOpen["com.example.boxed"] != why || report.Apps["com.example.boxed"] != boxed {
		t.Errorf("Restore() = %+v, %v; want the app to open, named, with why", report, err)
	}
	rec, _ := w.p.Load()
	if rec.On == "" || rec.Pending == nil || !slices.Equal(rec.Pending.Domains, []string{"com.example.boxed", "com.example.boxed.extra", "com.example.later"}) || rec.Pending.Open["com.example.boxed"] != boxed || rec.Pending.Why["com.example.boxed"] != why {
		t.Errorf("record = %+v, pending %+v; want capture on, the app held to open with the one waiting, with why", rec, rec.Pending)
	}
	if got := w.p.ToOpen(t.Context(), rec); !slices.Equal(got, []prefs.App{boxed}) {
		t.Errorf("ToOpen() = %+v, want the app", got)
	}

	hourly := prefs.RestoreOptions{Pending: true, Unattended: true}
	if report, err := w.p.Restore(t.Context(), hourly); err != nil || len(report.Restored) != 0 || len(report.ToOpen) != 2 {
		t.Errorf("the hourly pass, no folder yet = %+v, %v; want the app left to open", report, err)
	}
	if rec, _ := w.p.Load(); rec.Pending.Open["com.example.boxed"] != boxed || rec.Pending.Why["com.example.boxed"] != why {
		t.Errorf("pending = %+v, want the app still held to open", rec.Pending)
	}

	w.write(t, filepath.Join(w.home, "Library", "Containers", "com.example.boxed", ".made"), "")
	w.imports(t, "com.example.boxed", "laptop", map[string]any{}, map[string]any{"A": true})
	w.imports(t, "com.example.boxed.extra", "laptop", map[string]any{}, map[string]any{"A": true})
	if report, err := w.p.Restore(t.Context(), hourly); err != nil || !slices.Equal(report.Restored, []string{"com.example.boxed", "com.example.boxed.extra"}) {
		t.Errorf("the hourly pass, its folder there = %+v, %v; want its settings back", report, err)
	}
	rec, _ = w.p.Load()
	if rec.Pending == nil || !slices.Equal(rec.Pending.Domains, []string{"com.example.later"}) || len(rec.Pending.Open) != 0 || len(w.p.ToOpen(t.Context(), rec)) != 0 {
		t.Errorf("pending = %+v, want com.example.later left", rec.Pending)
	}
	if got := w.opened(); len(got) != 0 {
		t.Errorf("the restores ran %q; want them to open nothing", got)
	}
}

// The app held to open is ready for its settings once it's been opened
// and quit: running, or with no settings folder yet, Opened says which.
func TestOpened(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	w.fake.On("osascript", "-e", `application id "com.example.boxed" is running`).Prints("true\n").Then().Prints("false\n")
	if err := w.p.Opened(t.Context(), "com.example.boxed", "Boxed App"); err == nil || err.Error() != "Boxed App is still running" {
		t.Errorf("running, Opened() = %v", err)
	}
	if err := w.p.Opened(t.Context(), "com.example.boxed", "Boxed App"); err == nil || err.Error() != "Boxed App has no settings folder yet" {
		t.Errorf("quit, no folder, Opened() = %v", err)
	}
	w.write(t, filepath.Join(w.home, "Library", "Containers", "com.example.boxed", ".made"), "")
	if err := w.p.Opened(t.Context(), "com.example.boxed", "Boxed App"); err != nil {
		t.Errorf("quit, its folder there, Opened() = %v", err)
	}
}

// An app held to open that's running still stays to open, with its why,
// till it's quit, though another's settings come back on the same pass, as
// when its to-do, or another app's, settles while it's open.
func TestAnAppToOpenStaysTillItsQuit(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	writeRecord(t, w.state, `{"on": "restored", "pending": {"from": "laptop", "domains": ["com.example.one", "com.example.two"],
		"open": {"com.example.one": {"id": "com.example.one", "name": "One"}, "com.example.two": {"id": "com.example.two", "name": "Two"}},
		"why": {"com.example.one": "opened once, it still has no settings folder", "com.example.two": "opened once, it still has no settings folder"}}}`)
	for _, a := range [][2]string{{"One", "com.example.one"}, {"Two", "com.example.two"}} {
		w.write(t, filepath.Join(store, "domains", a[1]+".plist"), stored(t, map[string]any{"A": true}))
		w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", w.app(t, w.apps, a[0], a[1])).Prints(sandboxedApp)
		w.write(t, filepath.Join(w.home, "Library", "Containers", a[1], ".made"), "")
	}
	w.closed("com.example.one")
	w.fake.On("osascript", "-e", `application id "com.example.two" is running`).Prints("true\n")
	w.imports(t, "com.example.one", "laptop", map[string]any{}, map[string]any{"A": true})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true, Unattended: true})
	if err != nil || !slices.Equal(report.Restored, []string{"com.example.one"}) || report.Waiting["com.example.two"] != "Two is running" {
		t.Errorf("Restore(hourly) = %+v, %v; want One back, Two waiting to be quit", report, err)
	}
	rec, _ := w.p.Load()
	two := prefs.App{ID: "com.example.two", Name: "Two"}
	if rec.Pending == nil || rec.Pending.Open["com.example.two"] != two || rec.Pending.Why["com.example.two"] != "opened once, it still has no settings folder" {
		t.Errorf("pending = %+v; want Two still to open, with its why", rec.Pending)
	}
	if got := w.p.ToOpen(t.Context(), rec); !slices.Equal(got, []prefs.App{two}) {
		t.Errorf("ToOpen() = %+v, want Two till it's quit", got)
	}
}

// The hourly pass opens no app of its own: a sandboxed app installed
// since, with no settings folder yet, is held for the person to open.
func TestTheHourlyPassOpensNothing(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "domains", "com.example.boxed.plist"), stored(t, map[string]any{"A": true}))
	writeRecord(t, w.state, `{"on": "restored", "pending": {"from": "laptop", "domains": ["com.example.boxed"], "why": {"com.example.boxed": "kept till its app is installed"}}}`)
	app := w.app(t, w.apps, "Boxed App", "com.example.boxed")
	w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", app).Prints(sandboxedApp)
	w.closed("com.example.boxed")
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true, Unattended: true})
	if err != nil || report.ToOpen["com.example.boxed"] != "it has no settings folder till it's opened once" {
		t.Errorf("Restore(hourly) = %+v, %v; want the app left for you to open", report, err)
	}
	if got := w.opened(); len(got) != 0 {
		t.Errorf("the hourly pass ran %q; want it to open nothing", got)
	}
	if rec, _ := w.p.Load(); rec.Pending == nil || rec.Pending.Open["com.example.boxed"] != (prefs.App{ID: "com.example.boxed", Name: "Boxed App"}) {
		t.Errorf("pending = %+v, want the app held to open", rec.Pending)
	}
}

// An import that failed otherwise is held with why: the hourly pass leaves
// it alone, and kit prefs restore --pending, by hand, tries it again.
func TestAFailedImportWaitsForPendingByHand(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "domains", "com.example.app.plist"), stored(t, map[string]any{"A": true}))
	app := w.app(t, w.apps, "Example", "com.example.app")
	w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", app)
	w.closed("com.example.app")
	w.exports(t, "com.example.app", map[string]any{})
	w.fake.On("defaults", "delete", "com.example.app")
	imported := w.fake.On("defaults", "import", "com.example.app", filepath.Join(store, "domains", "com.example.app.plist")).Exits(1)
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	if err != nil || report.Failed["com.example.app"] != "macOS didn't take them" || report.Apps["com.example.app"].Name != "Example" {
		t.Errorf("Restore() = %+v, %v; want it failed, named, with why", report, err)
	}
	if rec, _ := w.p.Load(); rec.Pending == nil || !slices.Equal(rec.Pending.Failed, []string{"com.example.app"}) || rec.Pending.Why["com.example.app"] != "macOS didn't take them" {
		t.Errorf("pending = %+v, want it held as failed, with why", rec.Pending)
	}
	imports := func() int {
		n := 0
		for _, c := range w.fake.Calls() {
			if strings.HasPrefix(c, "defaults import com.example.app") {
				n++
			}
		}
		return n
	}
	if report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true, Unattended: true}); err != nil || imports() != 1 || report.Failures() != 0 {
		t.Errorf("the hourly pass = %+v, %v, %d imports; want it left alone", report, err, imports())
	}
	imported.Then().Does(func() { w.exports(t, "com.example.app", map[string]any{"A": true}) })
	if report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true}); err != nil || imports() != 2 || !slices.Equal(report.Restored, []string{"com.example.app"}) {
		t.Errorf("--pending by hand = %+v, %v, %d imports; want it tried again, and back", report, err, imports())
	}
	if rec, _ := w.p.Load(); rec.Pending != nil {
		t.Errorf("pending = %+v, want nothing left", rec.Pending)
	}
}

// --pending restores what waits, once installed and closed; --dry-run
// changes nothing; --as imports one domain into a scratch domain.
func TestRestorePendingDryRunAndScratch(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	store := filepath.Join(w.clone, "laptop")
	w.write(t, filepath.Join(store, "domains", "com.example.app.plist"), stored(t, map[string]any{"A": true}))
	w.write(t, filepath.Join(store, "domains", "com.example.later.plist"), stored(t, map[string]any{"A": true}))
	writeRecord(t, w.state, `{"on": "restored", "pending": {"from": "laptop", "domains": ["com.example.app", "com.example.later"]}}`)
	app := w.app(t, w.apps, "Example", "com.example.app")
	w.closed("com.example.app")
	w.fake.On("codesign", "-d", "--entitlements", "-", "--xml", app).Prints("")

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true, DryRun: true})
	if err != nil || !slices.Equal(report.Restored, []string{"com.example.app"}) || report.Kept["com.example.later"] != "kept till its app is installed" {
		t.Errorf("Restore(--pending --dry-run) = %+v, %v", report, err)
	}
	for _, c := range w.fake.Calls() {
		if strings.HasPrefix(c, "defaults import") {
			t.Errorf("--dry-run ran %s", c)
		}
	}

	w.imports(t, "com.example.app", "laptop", map[string]any{}, map[string]any{"A": true})
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
	if _, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Pending: true}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := w.p.Load(); rec.Pending == nil || !slices.Equal(rec.Pending.Domains, []string{"com.example.later"}) {
		t.Errorf("pending = %+v, want com.example.later left", rec.Pending)
	}

	w.exports(t, "scratch.test", map[string]any{})
	w.fake.On("defaults", "delete", "scratch.test")
	w.fake.On("defaults", "import", "scratch.test", filepath.Join(store, "domains", "com.example.later.plist")).Does(func() {
		w.exports(t, "scratch.test", map[string]any{"A": true})
	})
	report, err = w.p.Restore(t.Context(), prefs.RestoreOptions{Domains: []string{"com.example.later"}, As: "scratch.test"})
	if err != nil || report.Summary() != "imported com.example.later as scratch.test" {
		t.Errorf("Restore(--as) = %q, %v", report.Summary(), err)
	}

}

// --at restores the store as it was then, from its history.
func TestRestoreAt(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	old := stored(t, map[string]any{"Theme": "the old one"})
	for name, body := range map[string]string{"laptop/domains/com.example.app.plist": old} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	w.fake.On("git", "-C", w.clone, "rev-list", "-1", "--before=3 days ago", "HEAD").Prints("old123\n")
	w.fake.On("git", "-C", w.clone, "log", "-1", "--date=format:%Y-%m-%d %H:%M", "--format=%ad", "old123").Prints("2026-10-03 03:00\n")
	w.fake.On("git", "-C", w.clone, "archive", "--format=tar", "old123", "laptop").Prints(archive.String())
	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{Domains: []string{"com.example.app"}, At: "3 days ago", DryRun: true})
	if err != nil || report.At != "2026-10-03 03:00" || report.Commit != "old123" || !slices.Equal(report.Restored, []string{"com.example.app"}) {
		t.Errorf("Restore(--at) = %+v, %v", report, err)
	}
	if got := report.Summary(); got != "would restore 1 domain and 0 files from laptop as it was at 2026-10-03 03:00" {
		t.Errorf("Summary() = %q", got)
	}
}

// History lists the captures from git's log, each with what it changed:
// in all, or a domain's or a file's diff; none is ErrNoHistory.
func TestHistory(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	format := []string{"-C", w.clone, "log", "--no-color", "-n5", "--format=%x1e%h%x00%aI%x00%s"}
	w.fake.On("git", append(format, "--shortstat", "--", "laptop")...).Prints("\x1eabc1234\x002026-10-06T03:00:00+01:00\x00Capture 2026-10-06 03:00: 1 changed\n\n 1 file changed, 2 insertions(+)\n" +
		"\x1edef5678\x002026-10-05T03:00:00+01:00\x00Capture 2026-10-05 03:00: 2 changed\n\n 2 files changed, 1 deletion(-)\n")
	w.fake.On("git", append(format, "-p", "--", "laptop/domains/com.example.app.plist")...).Prints("\x1eabc1234\x002026-10-06T03:00:00+01:00\x00Capture\n\ndiff --git a/x b/x\n context\n+added\n")
	w.fake.On("git", append(format, "-p", "--", "laptop/files/.config/tool/settings.json")...).Prints("")
	bst := time.FixedZone("", 3600)
	changes, err := w.p.History(t.Context(), "", "", 5)
	want := []prefs.Change{
		{Commit: "abc1234", Date: time.Date(2026, 10, 6, 3, 0, 0, 0, bst), Message: "Capture 2026-10-06 03:00: 1 changed", Changed: "1 file changed, 2 insertions(+)"},
		{Commit: "def5678", Date: time.Date(2026, 10, 5, 3, 0, 0, 0, bst), Message: "Capture 2026-10-05 03:00: 2 changed", Changed: "2 files changed, 1 deletion(-)"},
	}
	if err != nil || len(changes) != 2 {
		t.Fatalf("History() = %+v, %v", changes, err)
	}
	for i := range want {
		if c := changes[i]; c.Commit != want[i].Commit || !c.Date.Equal(want[i].Date) || c.Message != want[i].Message || c.Changed != want[i].Changed {
			t.Errorf("History()[%d] = %+v, want %+v", i, c, want[i])
		}
	}
	changes, err = w.p.History(t.Context(), "", "com.example.app", 5)
	if err != nil || len(changes) != 1 || changes[0].Changed != "diff --git a/x b/x\n context\n+added" {
		t.Errorf("History(domain) = %+v, %v", changes, err)
	}
	if _, err := w.p.History(t.Context(), "", "~/.config/tool/settings.json", 5); !errors.Is(err, prefs.ErrNoHistory) || !strings.Contains(err.Error(), "no history for laptop/files/.config/tool/settings.json") {
		t.Errorf("History(file) = %v", err)
	}
}

// The saves are the store's folders that have been committed, sorted by
// name, each with when it last changed: this Mac's and the others', not a
// folder never committed, nor git's own.
func TestSaves(t *testing.T) {
	w := newWorld(t, prefs.Lists{})
	for _, mac := range []string{"studio", "laptop", "uncommitted"} {
		if err := os.MkdirAll(filepath.Join(w.clone, mac), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.fake.On("git", "-C", w.clone, "log", "-1", "--format=%cI", "--", "laptop").Prints("2026-10-15T03:00:12+01:00\n")
	w.fake.On("git", "-C", w.clone, "log", "-1", "--format=%cI", "--", "studio").Prints("2026-10-26T03:00:00Z\n")
	w.fake.On("git", "-C", w.clone, "log", "-1", "--format=%cI", "--", "uncommitted")
	saves, err := w.p.Saves(t.Context())
	want := []prefs.Save{{Mac: "laptop", At: time.Date(2026, 10, 15, 2, 0, 12, 0, time.UTC)}, {Mac: "studio", At: time.Date(2026, 10, 26, 3, 0, 0, 0, time.UTC)}}
	if err != nil || len(saves) != len(want) || saves[0].Mac != want[0].Mac || !saves[0].At.Equal(want[0].At) || saves[1].Mac != want[1].Mac || !saves[1].At.Equal(want[1].At) {
		t.Errorf("Saves() = %v, %v; want %v", saves, err, want)
	}
}

// Other hardware owning this Mac's folder, this Mac takes it over, the
// owner called by its name, else its model, else its hardware; taking over
// writes this Mac's owner file, its name in it, in the other's place.
// Owned by this hardware, or by none, there's nothing to take over.
func TestTakingOver(t *testing.T) {
	for _, tt := range []struct {
		name, owner, called string
		taking              bool
	}{
		{"named", "hardware HW-OLD\nmodel Mac1,1\nname Studio\nsince 2026-09-28 17:00\n", "Studio", true},
		{"from before names", "hardware HW-OLD\nmodel Mac1,1\nsince 2026-09-28 17:00\n", "Mac1,1", true},
		{"hardware alone", "hardware HW-OLD\n", "HW-OLD", true},
		{"this hardware's", "hardware HW-THIS\nmodel Mac99,1\nsince 2026-09-28 17:00\n", "", false},
		{"no owner", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, prefs.Lists{})
			owner := filepath.Join(w.clone, "laptop", "owner")
			if tt.owner != "" {
				w.write(t, owner, tt.owner)
			}
			got, taking, err := w.p.TakingOver(t.Context())
			if err != nil || taking != tt.taking || got.Called() != tt.called {
				t.Errorf("TakingOver() = %q, %v, %v; want %q, %v", got.Called(), taking, err, tt.called, tt.taking)
			}
			if err := w.p.TakeOver(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := tt.owner
			if tt.taking {
				want = "hardware HW-THIS\nmodel Mac99,1\nname Laptop\nsince 2026-10-06 03:00\n"
			}
			if got, _ := os.ReadFile(owner); string(got) != want {
				t.Errorf("taken over, the owner file says %q, want %q", got, want)
			}
		})
	}
}
