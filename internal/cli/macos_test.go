package cli_test

import (
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/kind/defaults"
)

// exports scripts defaults export for domain as a dict of body.
func (w *world) exports(domain, body string) {
	w.fake.On("defaults", "export", domain, "-").Prints("<?xml version=\"1.0\"?>\n<plist version=\"1.0\">\n<dict>" + body + "</dict>\n</plist>\n")
}

// macosWorld is laptopWorld on macOS 26 with the Dock's size declared,
// every watched domain empty but the Dock's.
func macosWorld(t *testing.T, dock string) *world {
	t.Helper()
	w := laptopWorld(t)
	w.writeSection(t, "shared", "macos settings", "# Dock\ncom.apple.dock tilesize -int 60\n")
	w.fake.On("sw_vers", "-productVersion").Prints("26.1\n")
	for _, domain := range defaults.Watched {
		w.exports(domain, "")
	}
	w.exports("com.apple.dock", dock)
	return w
}

func TestReconcileAdoptsAndPutsBackSettings(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	w.run(t, "status")
	w.exports("com.apple.dock", "<key>tilesize</key><integer>48</integer><key>autohide</key><true/>")
	w.expectSync(t, []string{"shared/declarations"}, "kit reconcile (laptop): adopt defaults:com.apple.dock:tilesize")
	if out, _, code := w.run(t, "reconcile", "defaults:com.apple.dock:tilesize", "--adopt"); code != 0 || !strings.Contains(out, "declared as it is now, in shared") {
		t.Errorf("kit reconcile --adopt printed\n%s exit %d", out, code)
	}
	if got := w.readSection(t, "shared", "macos settings"); got != "# Dock\ncom.apple.dock tilesize -int 48\n" {
		t.Errorf("[macos settings] = %q", got)
	}
	w.fake.On("defaults", "delete", "com.apple.dock", "autohide")
	w.fake.On("killall", "Dock")
	out, _, code := w.run(t, "reconcile", "defaults:com.apple.dock:autohide", "--revert")
	if code != 0 || !strings.Contains(out, "put back as it was") {
		t.Errorf("kit reconcile --revert printed\n%s exit %d", out, code)
	}
}

func TestReconcileAdoptsASettingNeverSeenAsDeclared(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>48</integer>")
	out, _, _ := w.run(t, "reconcile", "--json")
	if !strings.Contains(out, `"id": "defaults:com.apple.dock:tilesize"`) || !strings.Contains(out, `"install",`) || !strings.Contains(out, `"adopt",`) {
		t.Errorf("kit reconcile --json printed\n%s\nwant the size to set or adopt", out)
	}
	w.expectSync(t, []string{"shared/declarations"}, "kit reconcile (laptop): adopt defaults:com.apple.dock:tilesize")
	if out, _, code := w.run(t, "reconcile", "defaults:com.apple.dock:tilesize", "--adopt"); code != 0 {
		t.Errorf("kit reconcile --adopt printed\n%s exit %d", out, code)
	}
	if got := w.readSection(t, "shared", "macos settings"); got != "# Dock\ncom.apple.dock tilesize -int 48\n" {
		t.Errorf("[macos settings] = %q", got)
	}
}

// removedWorld is macosWorld with the Dock's autohide there at kit's first
// look, and gone since.
func removedWorld(t *testing.T) *world {
	t.Helper()
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer><key>autohide</key><true/>")
	w.run(t, "status")
	w.exports("com.apple.dock", "<key>tilesize</key><integer>60</integer>")
	return w
}

func TestReconcileAcceptsARemovedSetting(t *testing.T) {
	w := removedWorld(t)
	out, _, _ := w.run(t, "reconcile")
	if !strings.Contains(out, "defaults:com.apple.dock:autohide removed:new: --adopt, --revert or --snooze\n") {
		t.Errorf("kit reconcile printed\n%s\nwant autohide removed, to accept or put back", out)
	}
	out, _, _ = w.run(t, "reconcile", "--json")
	if !strings.Contains(out, `"state": "removed"`) {
		t.Errorf("kit reconcile --json printed\n%s\nwant autohide removed", out)
	}
	if out, _, code := w.run(t, "reconcile", "defaults:com.apple.dock:autohide", "--adopt"); code != 0 || !strings.Contains(out, "accepted as removed") {
		t.Errorf("kit reconcile --adopt printed\n%s exit %d", out, code)
	}
	if got := w.readSection(t, "shared", "macos settings"); got != "# Dock\ncom.apple.dock tilesize -int 60\n" {
		t.Errorf("[macos settings] = %q; want nothing declared", got)
	}
	if out, _, _ := w.run(t, "reconcile"); strings.Contains(out, "autohide") {
		t.Errorf("kit reconcile printed\n%s\nwant autohide no longer shown", out)
	}
}

func TestReconcilePutsBackARemovedSetting(t *testing.T) {
	w := removedWorld(t)
	w.fake.On("defaults", "write", "com.apple.dock", "autohide", "<true/>")
	w.fake.On("killall", "Dock")
	out, _, code := w.run(t, "reconcile", "defaults:com.apple.dock:autohide", "--revert")
	if code != 0 || !strings.Contains(out, "put back as it was") {
		t.Errorf("kit reconcile --revert printed\n%s exit %d", out, code)
	}
	if calls := strings.Join(w.fake.Calls(), "\n"); !strings.Contains(calls, "defaults write com.apple.dock autohide '<true/>'") {
		t.Errorf("ran\n%s\nwant autohide written back", calls)
	}
}

// kit defaults add declares a setting as the Mac has it, set before kit
// took its domain's values and unchanged since, and writes nothing.
func TestAddDeclaresASettingSetBeforeKitWatched(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	w.exports("com.apple.WindowManager", "<key>StandardHideWidgets</key><true/>")
	w.run(t, "status")
	w.expectSync(t, []string{"laptop/declarations"}, "kit defaults add com.apple.WindowManager:StandardHideWidgets (laptop)")
	out, errOut, code := w.run(t, "defaults", "add", "com.apple.WindowManager:StandardHideWidgets")
	if code != 0 || ran(w, "defaults write") {
		t.Errorf("kit defaults add printed\n%s%s exit %d, ran %q; want it declared, nothing written", out, errOut, code, w.fake.Calls())
	}
	if got := w.readSection(t, "laptop", "macos settings"); !strings.Contains(got, "com.apple.WindowManager StandardHideWidgets -bool true\n") {
		t.Errorf("[macos settings] = %q", got)
	}
}

// With kit prefs on, a key a [prefs keys] line keeps is kit prefs': kit
// reconcile never offers it as a setting, beside one that is.
func TestReconcileLeavesKeysKitPrefsKeeps(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	w.writeSection(t, "laptop", "features", "prefs\n")
	w.writeSection(t, "laptop", "prefs keys", "com.apple.finder FXPreferredViewStyle --restart Finder\n")
	w.run(t, "status")
	w.exports("com.apple.finder", "<key>FXPreferredViewStyle</key><string>icnv</string><key>ShowPathbar</key><true/>")
	out, _, _ := w.run(t, "reconcile")
	if strings.Contains(out, "FXPreferredViewStyle") || !strings.Contains(out, "defaults:com.apple.finder:ShowPathbar") {
		t.Errorf("kit reconcile printed\n%s\nwant ShowPathbar offered, the kept view style not", out)
	}
}

// kit why of a package or a file, with macOS settings declared, says it's
// neither declared nor installed: no kind fails on a name not its own.
func TestWhyOfANameThatIsntASetting(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	for _, name := range []string{"ripgrep", "~/.zshrc"} {
		out, errOut, code := w.run(t, "why", name)
		if want := "kit: " + name + " isn't declared for any Mac, nor installed here\n"; out != "" || errOut != want || code != 0 {
			t.Errorf("kit why %s printed %q, %q, exit %d; want %q", name, out, errOut, code, want)
		}
	}
}

// kit why of a setting set before kit watched points at kit defaults add,
// as kit reconcile has nothing to settle of it.
func TestWhyOfASettingSetBeforeKitWatched(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	w.exports("com.apple.WindowManager", "<key>StandardHideWidgets</key><true/>")
	w.run(t, "status")
	out, _, _ := w.run(t, "why", "com.apple.WindowManager:StandardHideWidgets")
	if !strings.Contains(out, "not declared for this Mac: kit defaults add com.apple.WindowManager:StandardHideWidgets\n") {
		t.Errorf("kit why printed\n%s\nwant it pointing at kit defaults add", out)
	}
}

// kit defaults add refuses a name that isn't a setting's, and one this Mac
// hasn't set, each alone, saying why, and declares the rest.
func TestAddRefusesWhatIsntSetAlone(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer><key>autohide</key><true/>")
	w.expectSync(t, []string{"laptop/declarations"}, "kit defaults add com.apple.dock:autohide (laptop)")
	out, errOut, code := w.run(t, "defaults", "add", "autohide", "com.apple.dock:magnification", "com.apple.dock:autohide")
	for _, want := range []string{`isn't a setting's name`, "com.apple.dock:magnification failed couldn't declare it: it isn't set on this Mac: set it first, then add it"} {
		if !strings.Contains(out+errOut, want) {
			t.Errorf("kit defaults add printed\n%s%s\nwant it saying %q", out, errOut, want)
		}
	}
	if code == 0 || ran(w, "defaults write") {
		t.Errorf("kit defaults add exit %d, ran %q; want it failing, nothing written", code, w.fake.Calls())
	}
	if got := w.readSection(t, "laptop", "macos settings"); got != "com.apple.dock autohide -bool true\n" {
		t.Errorf("[macos settings] = %q; want autohide alone declared", got)
	}
}

// kit why of another kind's name that reads as a setting's, as power's
// charger:sleep, a domain the Mac hasn't, says it's neither declared nor
// installed: defaults export prints an empty dict for such a domain.
func TestWhyOfANameInADomainTheMacHasnt(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	w.exports("charger", "")
	out, errOut, code := w.run(t, "why", "charger:sleep")
	if want := "kit: charger:sleep isn't declared for any Mac, nor installed here\n"; out != "" || errOut != want || code != 0 {
		t.Errorf("kit why charger:sleep printed %q, %q, exit %d; want %q", out, errOut, code, want)
	}
}

// With kit prefs on, kit why never points a key it keeps at kit defaults
// add, and adding it is refused, naming its [prefs keys] line.
func TestAKeyKitPrefsKeepsIsntAdded(t *testing.T) {
	w := macosWorld(t, "<key>tilesize</key><integer>60</integer>")
	w.writeSection(t, "laptop", "features", "prefs\n")
	w.writeSection(t, "laptop", "prefs keys", "com.apple.finder FXPreferredViewStyle --restart Finder\n")
	w.exports("com.apple.finder", "<key>FXPreferredViewStyle</key><string>icnv</string>")
	if out, _, _ := w.run(t, "why", "com.apple.finder:FXPreferredViewStyle"); strings.Contains(out, "kit defaults add") {
		t.Errorf("kit why printed\n%s\nwant no kit defaults add", out)
	}
	out, errOut, code := w.run(t, "defaults", "add", "com.apple.finder:FXPreferredViewStyle")
	if code == 0 || !strings.Contains(out+errOut, "couldn't declare it: kit prefs keeps it, by its [prefs keys] line") || ran(w, "defaults write") {
		t.Errorf("kit defaults add printed\n%s%s exit %d, ran %q; want it refused, nothing written", out, errOut, code, w.fake.Calls())
	}
}
