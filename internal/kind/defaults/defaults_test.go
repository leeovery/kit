package defaults_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/kind/defaults"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

// mac is macOS settings on a made-up Mac: each domain's settings as XML
// dict bodies, by export, every watched domain empty unless given.
type mac struct {
	t     *testing.T
	fake  *runnertest.Fake
	d     *defaults.Defaults
	state string
}

func newMac(t *testing.T) *mac {
	m := &mac{t: t, fake: runnertest.New(t), state: t.TempDir()}
	m.d = defaults.New(m.fake, m.state, nil)
	for _, domain := range defaults.Watched {
		m.set(domain, "")
	}
	m.macOS("26.1")
	return m
}

// macOS scripts sw_vers giving version as the Mac's macOS's.
func (m *mac) macOS(version string) {
	m.fake.On("sw_vers", "-productVersion").Prints(version + "\n")
}

// set scripts defaults export for id (currentHost: first for one of this
// host) as a dict of body.
func (m *mac) set(id, body string) {
	args := []string{"export", strings.TrimPrefix(id, "currentHost:"), "-"}
	if strings.HasPrefix(id, "currentHost:") {
		args = append([]string{"-currentHost"}, args...)
	}
	m.fake.On("defaults", args...).Prints("<?xml version=\"1.0\"?>\n<plist version=\"1.0\">\n<dict>" + body + "</dict>\n</plist>\n")
}

// declare declares lines, each a setting's name and value.
func (m *mac) declare(pairs ...string) config.List {
	m.t.Helper()
	var list config.List
	for i := 0; i < len(pairs); i += 2 {
		list.Entries = append(list.Entries, config.Entry{Name: pairs[i], Value: pairs[i+1], Scope: "shared", Line: i + 2})
	}
	l, err := m.d.Values(list)
	if err != nil {
		m.t.Fatal(err)
	}
	return l
}

// items are a comparison's items, each its name, state, detail and action.
func (m *mac) items(list config.List) []string {
	var out []string
	for _, it := range kind.Compare(m.t.Context(), m.d, list).Items {
		out = append(out, strings.Join(slices.DeleteFunc([]string{it.Name, it.State, it.Detail, it.Action}, func(s string) bool { return s == "" }), " "))
	}
	return out
}

func TestANewMacGetsWhatsDeclared(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.dock:tilesize", "-int 60")
	m.set("com.apple.dock", "<key>tilesize</key><integer>48</integer>")
	if got := m.items(list); !slices.Equal(got, []string{"com.apple.dock:tilesize changed set to 48 install"}) {
		t.Errorf("items = %q; want it changed, never seen as declared, so set by applying", got)
	}
	m.fake.On("defaults", "write", "com.apple.dock", "tilesize", "-int", "60")
	m.fake.On("killall", "Dock")
	if err := m.d.Install(t.Context(), []string{"com.apple.dock:tilesize"}); err != nil {
		t.Fatal(err)
	}
	if calls := strings.Join(m.fake.Calls(), "\n"); !strings.Contains(calls, "defaults write com.apple.dock tilesize -int 60\nkillall Dock") {
		t.Errorf("ran\n%s", calls)
	}
}

func TestASettingChangedOnTheMacIsLeftToReconcile(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.dock:tilesize", "-int 60", "com.apple.dock:autohide", "-bool true")
	m.set("com.apple.dock", "<key>tilesize</key><integer>60</integer><key>autohide</key><integer>1</integer>")
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("items = %q; want none, as declared (1 is true)", got)
	}
	m.set("com.apple.dock", "<key>tilesize</key><integer>48</integer>")
	want := []string{"com.apple.dock:autohide diverged not set: macOS's default", "com.apple.dock:tilesize diverged set to 48"}
	if got := m.items(list); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	if v, err := m.d.Value(t.Context(), "com.apple.dock:tilesize"); err != nil || v != "-int 48" {
		t.Errorf("Value() = %q, %v", v, err)
	}
}

func TestAWatchedSettingChangedShowsUp(t *testing.T) {
	m := newMac(t)
	list := m.declare()
	m.set("NSGlobalDomain", "<key>AppleInterfaceStyle</key><string>Dark</string><key>NSWindow Frame Main</key><string>1 2 3 4</string>")
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("first look = %q; want the values taken, nothing changed", got)
	}
	m.set("NSGlobalDomain", "<key>NSWindow Frame Main</key><string>5 6 7 8</string><key>AppleShowAllExtensions</key><true/>")
	want := []string{"NSGlobalDomain:AppleShowAllExtensions extra", "NSGlobalDomain:AppleInterfaceStyle removed"}
	if got := m.items(list); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q (a window's frame is macOS's own)", got, want)
	}
	if v, err := m.d.Value(t.Context(), "NSGlobalDomain:AppleShowAllExtensions"); err != nil || v != "-bool true" {
		t.Errorf("Value() = %q, %v", v, err)
	}
	m.fake.On("defaults", "write", "NSGlobalDomain", "AppleInterfaceStyle", "<string>Dark</string>")
	m.fake.On("defaults", "delete", "NSGlobalDomain", "AppleShowAllExtensions")
	for _, name := range []string{"NSGlobalDomain:AppleInterfaceStyle", "NSGlobalDomain:AppleShowAllExtensions"} {
		if err := m.d.Revert(t.Context(), name); err != nil {
			t.Errorf("Revert(%s) = %v", name, err)
		}
	}
}

func TestADictsEntries(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.symbolichotkeys:AppleSymbolicHotKeys:60", `-dict-add "<dict><key>enabled</key><false/></dict>"`)
	hotkeys := func(sixty, sixtyOne string) string {
		return "<key>AppleSymbolicHotKeys</key><dict><key>60</key><dict><key>enabled</key>" + sixty + "</dict><key>61</key><dict><key>enabled</key>" + sixtyOne + "</dict></dict>"
	}
	m.set("com.apple.symbolichotkeys", hotkeys("<true/>", "<true/>"))
	if got := m.items(list); !slices.Equal(got, []string{"com.apple.symbolichotkeys:AppleSymbolicHotKeys:60 changed set to <dict><key>enabled</key><true/></dict> install"}) {
		t.Fatalf("items = %q", got)
	}
	m.set("com.apple.symbolichotkeys", hotkeys("<false/>", "<false/>"))
	if got := m.items(list); !slices.Equal(got, []string{"com.apple.symbolichotkeys:AppleSymbolicHotKeys:61 extra"}) {
		t.Errorf("items = %q; want the entry changed alone", got)
	}
	if v, err := m.d.Value(t.Context(), "com.apple.symbolichotkeys:AppleSymbolicHotKeys:61"); err != nil || v != `-dict-add "<dict><key>enabled</key><false/></dict>"` {
		t.Errorf("Value() = %q, %v", v, err)
	}
	m.fake.On("defaults", "write", "com.apple.symbolichotkeys", "AppleSymbolicHotKeys", "-dict-add", "60", "<dict><key>enabled</key><false/></dict>")
	m.fake.On("/System/Library/PrivateFrameworks/SystemAdministration.framework/Resources/activateSettings", "-u")
	if err := m.d.Install(t.Context(), []string{"com.apple.symbolichotkeys:AppleSymbolicHotKeys:60"}); err != nil {
		t.Errorf("Install() = %v", err)
	}
}

func TestThisHostsAndTheSystemsSettings(t *testing.T) {
	m := newMac(t)
	list := m.declare(
		"currentHost:NSGlobalDomain:com.apple.mouse.tapBehavior", "-int 1",
		"/Library/Preferences/com.apple.loginwindow:autoLoginUser", "-string someone",
	)
	m.set("currentHost:NSGlobalDomain", "")
	m.set("/Library/Preferences/com.apple.loginwindow", "")
	if got := m.items(list); len(got) != 2 {
		t.Fatalf("items = %q", got)
	}
	names := []string{"currentHost:NSGlobalDomain:com.apple.mouse.tapBehavior", "/Library/Preferences/com.apple.loginwindow:autoLoginUser"}
	if admin, _ := m.d.NeedsAdmin(t.Context(), names); !slices.Equal(admin, names[1:]) {
		t.Errorf("NeedsAdmin() = %q", admin)
	}
	m.fake.On("defaults", "-currentHost", "write", "NSGlobalDomain", "com.apple.mouse.tapBehavior", "-int", "1")
	m.fake.On("sudo", "-n", "defaults", "write", "/Library/Preferences/com.apple.loginwindow", "autoLoginUser", "-string", "someone")
	if err := m.d.Install(t.Context(), names); err != nil {
		t.Errorf("Install() = %v", err)
	}
}

func TestDeclaredValuesRead(t *testing.T) {
	d := defaults.New(runnertest.New(t), t.TempDir(), nil)
	for _, value := range []string{"-bool maybe", "-int sixty", `-dict-add "<integer>sixty</integer>"`, "<foo/>", "'<dict><key>a</key><bar/></dict>'", "<date>2026-01-01T00:00:00.5Z</date>", "<array><string>a</string><strng>b</strng></array>", "<data>QUJD!!</data>", "<date>2026-01-01Z</date>"} {
		list := config.List{Entries: []config.Entry{{Name: "com.apple.dock:x:y", Value: value, Scope: "shared", Line: 2}}}
		if !strings.HasPrefix(value, "-dict-add") {
			list.Entries[0].Name = "com.apple.dock:x"
		}
		if _, err := d.Values(list); err == nil || !strings.Contains(err.Error(), "shared/declarations:2:") {
			t.Errorf("Values(%s) error = %v", value, err)
		}
	}
}

// defaults write takes a date only to the second, in UTC, ending Z: one
// with an offset, +00:00 too, or finer than the second, it can't parse, as
// macOS's own defaults showed, so a line holding one is refused.
func TestADateDefaultsWriteTakes(t *testing.T) {
	d := defaults.New(runnertest.New(t), t.TempDir(), nil)
	for value, want := range map[string]string{
		"<date>2026-01-01T00:00:00Z</date>":      "",
		"<date>2026-01-01T00:00:00+01:00</date>": `"2026-01-01T00:00:00+01:00" isn't a date`,
		"<date>2026-01-01T00:00:00+00:00</date>": `"2026-01-01T00:00:00+00:00" isn't a date`,
		"<date>2026-01-01T00:00:00-05:00</date>": `"2026-01-01T00:00:00-05:00" isn't a date`,
		"<date>2026-01-01T00:00:00.5Z</date>":    `"2026-01-01T00:00:00.5Z" isn't a date`,
	} {
		_, err := d.Values(config.List{Entries: []config.Entry{{Name: "com.apple.dock:x", Value: value, Scope: "shared", Line: 2}}})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("Values(%s) error = %v, want %q", value, err, want)
		}
	}
}

func TestNoiseKitTookBeforeKnowingItIsForgotten(t *testing.T) {
	m := newMac(t)
	list := m.declare()
	// kit's record from before the noise list held the heartbeat's key.
	record := `{"domains": {"com.apple.controlcenter": true}, "baseline": {"com.apple.controlcenter:LastHeartbeatDateString.daily": "<string>yesterday</string>"}}`
	if err := os.WriteFile(filepath.Join(m.state, "settings.json"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	m.set("com.apple.controlcenter", "<key>NSStatusItem Visible WiFi</key><true/>")
	if got := m.items(list); !slices.Equal(got, []string{"com.apple.controlcenter:NSStatusItem Visible WiFi extra"}) {
		t.Errorf("items = %q; want the noise forgotten, the new setting found", got)
	}
}

// Any change to a baseline shows, compared as XML, and leaves the baseline
// as it was: a string's outer spaces or a key's; a number or a boolean
// changed, even by a little or for one macOS reads the same; a key beside
// one it's the same as once trimmed.
func TestEveryChangeToABaselineShows(t *testing.T) {
	cases := []struct{ name, was, now string }{
		{"a string gaining a newline", "<string>Dark</string>", "<string>Dark\n</string>"},
		{"a string gaining a space", "<string>omw</string>", "<string>omw </string>"},
		{"an array's string gaining a space", "<array><string>x</string></array>", "<array><string>x </string></array>"},
		{"a dict's key gaining a space", "<dict><key>a</key><string>x</string></dict>", "<dict><key> a</key><string>x</string></dict>"},
		{"an integer changed", "<integer>1760000000</integer>", "<integer>1760001000</integer>"},
		{"1 become true", "<integer>1</integer>", "<true/>"},
		{"0 become false", "<integer>0</integer>", "<false/>"},
		{"a real changed a little", "<real>0.5</real>", "<real>0.5000001</real>"},
		{"a key beside one the same once trimmed", "<dict><key>a</key><string>x</string></dict>", "<dict><key>a</key><string>x</string><key> a</key><string>x</string></dict>"},
		{"a value with its spaces, now without", "<string>Light&#xA;</string>", "<string>Light</string>"},
	}
	for _, c := range cases {
		// A dict's keys are read in no set order: each, many times.
		for range 20 {
			m := newMac(t)
			list := m.declare()
			record, err := json.Marshal(map[string]any{"domains": map[string]bool{"NSGlobalDomain": true}, "baseline": map[string]string{"NSGlobalDomain:K": c.was}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(m.state, "settings.json"), record, 0o600); err != nil {
				t.Fatal(err)
			}
			m.set("NSGlobalDomain", "<key>K</key>"+c.now)
			if got, want := m.items(list), []string{"NSGlobalDomain:K extra"}; !slices.Equal(got, want) {
				t.Fatalf("%s: items = %q, want %q", c.name, got, want)
			}
			if rec := m.record(); rec.Baseline["NSGlobalDomain:K"] != c.was {
				t.Fatalf("%s: record = %+v; want the baseline %q", c.name, rec, c.was)
			}
		}
	}
}

// record is kit's record of the watched settings' baselines.
func (m *mac) record() (rec struct{ Baseline map[string]string }) {
	m.t.Helper()
	data, err := os.ReadFile(filepath.Join(m.state, "settings.json"))
	if err == nil {
		err = json.Unmarshal(data, &rec)
	}
	if err != nil {
		m.t.Fatal(err)
	}
	return rec
}

// What macOS keeps for itself never shows as changed: only a setting a
// person changed, beside it, does.
func TestMacOSsOwnBookkeepingIsNoise(t *testing.T) {
	cases := []struct{ name, domain, noise, setting string }{
		{"Finder's record of sync apps' toolbar buttons", "com.apple.finder", "FXSyncExtensionToolbarItemsPendingAdd", "ShowPathbar"},
		{"the folders last moved or copied to", "com.apple.finder", "RecentMoveAndCopyDestinations", "ShowPathbar"},
		{"the search window's layout", "com.apple.finder", "SearchRecentsViewSettings", "StandardViewSettings"},
		{"how iCloud's window was last viewed", "com.apple.finder", "ICloudViewSettings", "StandardViewSettings"},
		{"how the network's window was last viewed", "com.apple.finder", "NetworkViewSettings", "StandardViewSettings"},
		{"the folder an open or save panel last showed", "NSGlobalDomain", "NSOSPLastRootDirectory", "AppleShowAllExtensions"},
		{"the microphone and camera item", "com.apple.controlcenter", "NSStatusItem VisibleCC AudioVideoModule", "NSStatusItem Visible Bluetooth"},
		{"live activities", "com.apple.controlcenter", "LiveActivityState", "NSStatusItem Visible Bluetooth"},
		{"when the accounts' monthly analytics were last sent", "NSGlobalDomain", "ACDMonthlyAnalyticsLastPosted", "AppleShowAllExtensions"},
		{"the locale Apple's account last saw", "NSGlobalDomain", "AKLastLocale", "AppleShowAllExtensions"},
		{"the input source in use", "com.apple.HIToolbox", "AppleSelectedInputSources", "AppleEnabledInputSources"},
		{"the input sources' history", "com.apple.HIToolbox", "AppleInputSourceHistory", "AppleEnabledInputSources"},
		{"the keyboard layout in use", "com.apple.HIToolbox", "AppleCurrentKeyboardLayoutInputSourceID", "AppleEnabledInputSources"},
		{"the input source saved as in use", "com.apple.HIToolbox", "AppleSavedCurrentInputSource", "AppleEnabledInputSources"},
		{"Mission Control's tooltips shown", "com.apple.controlcenter", "missionControlTooltipCount", "NSStatusItem Visible Bluetooth"},
		{"where the Bin's progress window was", "com.apple.finder", "EmptyTrashProgressWindowLocation", "ShowPathbar"},
		{"where the view options window was", "com.apple.finder", "ViewOptionsWindow.Location", "ShowPathbar"},
		{"where the copy window was", "com.apple.finder", "CopyProgressWindowLocation", "ShowPathbar"},
		{"where the preferences window was", "com.apple.finder", "FXPreferencesWindow.Location", "ShowPathbar"},
		{"the sidebar's width", "com.apple.finder", "SidebarWidth2", "ShowPathbar"},
		{"the version of the Downloads folder's view", "com.apple.finder", "DownloadsFolderListViewSettingsVersion", "ShowPathbar"},
	}
	for _, c := range cases {
		m := newMac(t)
		list := m.declare()
		if err := os.WriteFile(filepath.Join(m.state, "settings.json"), []byte(`{"domains": {"`+c.domain+`": true}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		m.set(c.domain, "<key>"+c.noise+"</key><dict/><key>"+c.setting+"</key><true/>")
		if got, want := m.items(list), []string{c.domain + ":" + c.setting + " extra"}; !slices.Equal(got, want) {
			t.Errorf("%s: items = %q, want %q", c.name, got, want)
		}
	}
}

// A setting both declared and noise is compared as declared: noise only
// keeps what isn't declared from showing.
func TestADeclaredSettingThatsNoiseIsComparedAsDeclared(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.controlcenter:LiveActivityState", "-int 1")
	m.set("com.apple.controlcenter", "<key>LiveActivityState</key><integer>1</integer>")
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("items = %q; want none, as declared", got)
	}
	m.set("com.apple.controlcenter", "<key>LiveActivityState</key><integer>2</integer>")
	if got, want := m.items(list), []string{"com.apple.controlcenter:LiveActivityState diverged set to 2"}; !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	if got := m.items(m.declare()); len(got) != 0 {
		t.Errorf("undeclared, items = %q; want none, as noise", got)
	}
}

// inputSources is the list of input sources turned on: the keyboard layouts
// named, then macOS's own palettes, by bundle id.
func inputSources(layouts, palettes []string) string {
	var b strings.Builder
	b.WriteString("<array>")
	for _, l := range layouts {
		b.WriteString("<dict><key>InputSourceKind</key><string>Keyboard Layout</string><key>KeyboardLayout Name</key><string>" + l + "</string></dict>")
	}
	for _, p := range palettes {
		b.WriteString("<dict><key>Bundle ID</key><string>" + p + "</string><key>InputSourceKind</key><string>Non Keyboard Input Method</string></dict>")
	}
	b.WriteString("</array>")
	return b.String()
}

// macOS adds palettes of its own to the list of input sources turned on, and
// takes them out: only the keyboard layouts and input methods in it are the
// person's, declared or watched.
func TestMacOSsOwnInputSourcesArentCompared(t *testing.T) {
	const name = "com.apple.HIToolbox:AppleEnabledInputSources"
	british := []string{"British"}
	before := inputSources(british, []string{"com.apple.CharacterPaletteIM", "com.apple.inputmethod.EmojiFunctionRowItem"})
	cases := []struct {
		name, now         string
		declared, watched []string
	}{
		{"a palette added and one gone", inputSources(british, []string{"com.apple.CharacterPaletteIM", "com.apple.PressAndHold"}), nil, nil},
		{"no palettes", inputSources(british, nil), nil, nil},
		{"a layout added", inputSources([]string{"British", "U.S."}, nil), []string{name + " diverged set to a new value"}, []string{name + " extra"}},
		{"an input method added", strings.Replace(before, "<array>", "<array><dict><key>Bundle ID</key><string>com.apple.inputmethod.Kotoeri.RomajiTyping</string><key>InputSourceKind</key><string>Keyboard Input Method</string></dict>", 1), []string{name + " diverged set to a new value"}, []string{name + " extra"}},
		{"the layout changed", inputSources([]string{"U.S."}, []string{"com.apple.CharacterPaletteIM"}), []string{name + " diverged set to a new value"}, []string{name + " extra"}},
	}
	for _, c := range cases {
		for _, how := range []struct {
			name  string
			pairs []string
			want  []string
		}{
			{"declared", []string{name, "'" + before + "'"}, c.declared},
			{"watched", nil, c.watched},
		} {
			t.Run(c.name+", "+how.name, func(t *testing.T) {
				m := newMac(t)
				list := m.declare(how.pairs...)
				m.set("com.apple.HIToolbox", "<key>AppleEnabledInputSources</key>"+before)
				if got := m.items(list); len(got) != 0 {
					t.Fatalf("items = %q; want none yet", got)
				}
				m.set("com.apple.HIToolbox", "<key>AppleEnabledInputSources</key>"+c.now)
				if got := m.items(list); !slices.Equal(got, how.want) {
					t.Errorf("items = %q, want %q", got, how.want)
				}
				const palette = "Non Keyboard Input Method"
				if v, err := m.d.Value(t.Context(), name); err != nil || strings.Count(v, palette) != strings.Count(c.now, palette) {
					t.Errorf("Value() = %q, %v; want it whole, macOS's palettes too", v, err)
				}
			})
		}
	}
}

// Every setting a Mac on macOS 26 had in the watched domains, and their
// currentHost copies, set after kit took their values: what's macOS's own,
// as the snapshot judges it, or noise, never shows, the person's choices
// beside it do. kit reads a currentHost copy only once a setting in it is
// declared, so one is, in each, as the Mac has it.
func TestMacOSsOwnStateIsntAnExtra(t *testing.T) {
	data, err := os.ReadFile("testdata/macos-26.tsv")
	if err != nil {
		t.Fatal(err)
	}
	const declared = "<key>Declared</key><true/>"
	bodies := map[string]string{}
	var pairs, want []string
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		domain := fields[2]
		if _, seen := bodies[domain]; !seen && strings.HasPrefix(domain, "currentHost:") {
			bodies[domain] = declared
			pairs = append(pairs, domain+":Declared", "-bool true")
		}
		bodies[domain] += "<key>" + fields[3] + "</key>" + placeholders[fields[1]]
		if fields[0] == "kept" {
			want = append(want, domain+":"+fields[3]+" extra")
		}
	}
	m := newMac(t)
	list := m.declare(pairs...)
	for domain := range bodies {
		if strings.HasPrefix(domain, "currentHost:") {
			m.set(domain, declared)
		}
	}
	m.items(list)
	for domain, body := range bodies {
		m.set(domain, body)
	}
	slices.Sort(want)
	if got := m.items(list); !slices.Equal(got, want) {
		for _, item := range got {
			if !slices.Contains(want, item) {
				t.Errorf("shown %s, which is macOS's own", item)
			}
		}
		for _, item := range want {
			if !slices.Contains(got, item) {
				t.Errorf("left out %s, the person's choice", item)
			}
		}
	}
	if !slices.ContainsFunc(want, func(item string) bool { return strings.HasPrefix(item, "currentHost:") }) {
		t.Error("no currentHost choice replayed")
	}
}

// A setting both declared and macOS's own is compared as declared: the
// never list only keeps what isn't declared from showing.
func TestADeclaredSettingThatsMacOSsOwnIsComparedAsDeclared(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.finder:FXPreferredSearchViewStyleVersion", "-string a")
	m.set("com.apple.finder", "<key>FXPreferredSearchViewStyleVersion</key><string>a</string>")
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("items = %q; want none, as declared", got)
	}
	m.set("com.apple.finder", "<key>FXPreferredSearchViewStyleVersion</key><string>b</string>")
	if got, want := m.items(list), []string{`com.apple.finder:FXPreferredSearchViewStyleVersion diverged set to "b"`}; !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	if got := m.items(m.declare()); len(got) != 0 {
		t.Errorf("undeclared, items = %q; want none, as macOS's own", got)
	}
}

// What status leaves out is the list of the newest macOS at or below the
// Mac's: a new macOS carries the last list forward, and one older than
// every list takes the oldest.
func TestStatusLeavesOutTheNewestListAtOrBelowTheMacsMacOS(t *testing.T) {
	defer defaults.SetNever(map[int]map[string][]string{
		15: {"*": {"OldState"}},
		26: {"com.apple.dock": {"NewState"}},
	})()
	for _, tt := range []struct{ version, shown string }{
		{"26.1", "OldState"},
		{"27.0", "OldState"},
		{"15.7.2", "NewState"},
		{"14.6", "NewState"},
	} {
		m := newMac(t)
		m.macOS(tt.version)
		list := m.declare()
		m.items(list)
		m.set("com.apple.dock", "<key>OldState</key><true/><key>NewState</key><true/>")
		if got, want := m.items(list), []string{"com.apple.dock:" + tt.shown + " extra"}; !slices.Equal(got, want) {
			t.Errorf("macOS %s: items = %q, want %q", tt.version, got, want)
		}
	}
}

// Without the Mac's macOS version, status leaves out no never list; what it
// left out as macOS's own before had its value taken quietly, so it shows
// only once it changes.
func TestWithoutMacOSsVersionTheNeverListIsntLeftOut(t *testing.T) {
	m := newMac(t)
	list := m.declare()
	m.items(list)
	for _, v := range []string{"a", "b"} {
		m.set("com.apple.finder", "<key>FXPreferredSearchViewStyleVersion</key><string>"+v+"</string>")
		if got := m.items(list); len(got) != 0 {
			t.Fatalf("set to %s, items = %q; want none, as macOS's own", v, got)
		}
	}
	m.fake.On("sw_vers", "-productVersion").Exits(1)
	if got := m.items(list); len(got) != 0 {
		t.Errorf("without the version, items = %q; want none, its value taken before", got)
	}
	m.set("com.apple.finder", "<key>FXPreferredSearchViewStyleVersion</key><string>c</string><key>SidebarZoneOrder1</key><array/><key>FXRecentFolders</key><array/>")
	want := []string{"com.apple.finder:FXPreferredSearchViewStyleVersion extra", "com.apple.finder:SidebarZoneOrder1 extra"}
	if got := m.items(list); !slices.Equal(got, want) {
		t.Errorf("without the version, items = %q, want %q (noise left out alone)", got, want)
	}
}

// A setting whose value holds a date, as a snapshot never declares, never
// shows while it does, with or without the Mac's macOS version, its value
// taken quietly: once it holds none, it shows as changed. Declared, it's
// compared as declared.
func TestASettingHoldingADateIsntAnExtra(t *testing.T) {
	at := func(day string) string {
		return "<key>Shown</key><dict><key>at</key><date>2026-01-" + day + "T00:00:00Z</date></dict>"
	}
	m := newMac(t)
	list := m.declare()
	m.items(list)
	m.set("com.apple.dock", at("01"))
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("items = %q; want none, its value holding a date", got)
	}
	m.fake.On("sw_vers", "-productVersion").Exits(1)
	m.set("com.apple.dock", at("02"))
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("without the version, items = %q; want none, its value holding a date", got)
	}
	m.set("com.apple.dock", "<key>Shown</key><string>never</string>")
	if got, want := m.items(list), []string{"com.apple.dock:Shown extra"}; !slices.Equal(got, want) {
		t.Errorf("holding no date, items = %q, want %q", got, want)
	}

	m = newMac(t)
	list = m.declare("com.apple.dock:Shown", `"<dict><key>at</key><date>2026-01-01T00:00:00Z</date></dict>"`)
	m.set("com.apple.dock", at("01"))
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("declared, items = %q; want none, as declared", got)
	}
	m.set("com.apple.dock", at("02"))
	if got := m.items(list); len(got) != 1 || !strings.HasPrefix(got[0], "com.apple.dock:Shown diverged") {
		t.Errorf("declared, items = %q; want it diverged", got)
	}
}

// A watched setting removed since kit took its value shows as removed;
// accepting it forgets it, and reverting writes it back.
func TestAWatchedSettingRemovedShowsAsRemoved(t *testing.T) {
	m := newMac(t)
	list := m.declare()
	m.set("com.apple.dock", "<key>autohide</key><true/>")
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("first look = %q; want the values taken, nothing changed", got)
	}
	m.set("com.apple.dock", "")
	if got, want := m.items(list), []string{"com.apple.dock:autohide removed"}; !slices.Equal(got, want) {
		t.Fatalf("items = %q, want %q", got, want)
	}
	m.fake.On("defaults", "write", "com.apple.dock", "autohide", "<true/>")
	m.fake.On("killall", "Dock")
	if err := m.d.Revert(t.Context(), "com.apple.dock:autohide"); err != nil {
		t.Errorf("Revert() = %v", err)
	}
	if calls := strings.Join(m.fake.Calls(), "\n"); !strings.Contains(calls, "defaults write com.apple.dock autohide '<true/>'") {
		t.Errorf("ran\n%s\nwant the value written back", calls)
	}
	if err := m.d.Accept(t.Context(), "com.apple.dock:autohide"); err != nil {
		t.Fatal(err)
	}
	if rec := m.record(); rec.Baseline["com.apple.dock:autohide"] != "" {
		t.Errorf("record = %+v; want the setting forgotten", rec)
	}
	if got := m.items(list); len(got) != 0 {
		t.Errorf("accepted, items = %q; want none", got)
	}
}

// Status reads a defaults export as it's printed, laid out over lines, the
// same as before: a string as declared is as declared; and a string's
// spaces, which defaults write keeps, count.
func TestAnExportsStringsReadExactly(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.finder:FXPreferredViewStyle", "-string Nlsv", "com.apple.finder:Padded", "-string ' a '")
	m.set("com.apple.finder", "\n\t<key>FXPreferredViewStyle</key>\n\t<string>Nlsv</string>\n\t<key>Padded</key>\n\t<string> a </string>\n")
	if got := m.items(list); len(got) != 0 {
		t.Errorf("items = %q; want none, both as declared", got)
	}
	m.set("com.apple.finder", "\n\t<key>FXPreferredViewStyle</key>\n\t<string>Nlsv</string>\n\t<key>Padded</key>\n\t<string>a</string>\n")
	if got := m.items(list); len(got) != 1 || !strings.HasPrefix(got[0], "com.apple.finder:Padded") {
		t.Errorf("items = %q; want Padded alone set otherwise", got)
	}
}

// A declared setting set otherwise is judged against kit's record of its
// value as kit last saw it declared: the Mac still so, its line has changed,
// and applying sets it; the Mac changed since, by hand, it's diverged, left
// to kit reconcile; with no such record, as a kit before it kept, diverged.
func TestAChangedLineIsSetAndAChangedMacIsLeft(t *testing.T) {
	const name = "com.apple.finder:FXPreferredViewStyle"
	style := func(v string) string { return "<key>FXPreferredViewStyle</key><string>" + v + "</string>" }
	cases := []struct {
		name string
		// record, when given, is kit's record before the look; else kit
		// first sees the Mac with list view as declared.
		record, mac, declared string
		want                  []string
	}{
		{"the line changed, the Mac as kit last saw it", "", "Nlsv", "icnv", []string{name + ` changed set to "Nlsv" install`}},
		{"the Mac changed by hand", "", "clmv", "Nlsv", []string{name + ` diverged set to "clmv"`}},
		{"both changed", "", "clmv", "icnv", []string{name + ` diverged set to "clmv"`}},
		{"the Mac's setting removed by hand", "", "", "icnv", []string{name + " diverged not set: macOS's default"}},
		{"no record of the value seen", `{"seen": {"` + name + `": true}}`, "Nlsv", "icnv", []string{name + ` diverged set to "Nlsv"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMac(t)
			if c.record != "" {
				if err := os.WriteFile(filepath.Join(m.state, "settings.json"), []byte(c.record), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				m.set("com.apple.finder", style("Nlsv"))
				if got := m.items(m.declare(name, "-string Nlsv")); len(got) != 0 {
					t.Fatalf("first look = %q; want none, as declared", got)
				}
			}
			body := ""
			if c.mac != "" {
				body = style(c.mac)
			}
			m.set("com.apple.finder", body)
			if got := m.items(m.declare(name, "-string "+c.declared)); !slices.Equal(got, c.want) {
				t.Errorf("items = %q, want %q", got, c.want)
			}
		})
	}
}

// Once applying sets a changed line's value, kit's record follows it: the
// Mac changed by hand after that is diverged.
func TestTheRecordFollowsTheValueApplied(t *testing.T) {
	const name = "com.apple.dock:tilesize"
	m := newMac(t)
	m.set("com.apple.dock", "<key>tilesize</key><integer>60</integer>")
	m.items(m.declare(name, "-int 60"))
	list := m.declare(name, "-int 64")
	if got, want := m.items(list), []string{name + " changed set to 60 install"}; !slices.Equal(got, want) {
		t.Fatalf("line changed, items = %q, want %q", got, want)
	}
	m.set("com.apple.dock", "<key>tilesize</key><integer>64</integer>")
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("applied, items = %q; want none", got)
	}
	m.set("com.apple.dock", "<key>tilesize</key><integer>60</integer>")
	if got, want := m.items(list), []string{name + " diverged set to 60"}; !slices.Equal(got, want) {
		t.Errorf("changed by hand, items = %q, want %q", got, want)
	}
}

// A watched setting set before kit took its domain's values, unchanged
// since, isn't listed as installed, yet is found set when named, so adding
// it declares it as the Mac has it: unset, or not a setting's name, as a
// package's, it isn't found, and nothing fails.
func TestASettingSetBeforeKitWatchedIsFoundWhenNamed(t *testing.T) {
	const name = "com.apple.WindowManager:StandardHideWidgets"
	m := newMac(t)
	m.set("com.apple.WindowManager", "<key>StandardHideWidgets</key><true/>")
	list := m.declare()
	if got := m.items(list); len(got) != 0 {
		t.Fatalf("first look = %q; want the values taken, nothing changed", got)
	}
	found, err := kind.InstalledOf(t.Context(), m.d, []string{name, "com.apple.WindowManager:HideDesktop"})
	if err != nil || len(found) != 1 || found[0].Name != name {
		t.Errorf("InstalledOf() = %+v, %v; want %s alone", found, err, name)
	}
	if v, err := m.d.Value(t.Context(), name); err != nil || v != "-bool true" {
		t.Errorf("Value() = %q, %v", v, err)
	}
	for _, other := range []string{"ripgrep", "~/.zshrc"} {
		if found, err := kind.InstalledOf(t.Context(), m.d, []string{other}); err != nil || len(found) != 0 {
			t.Errorf("InstalledOf(%s) = %+v, %v; want nothing found, no error", other, found, err)
		}
	}
}

// Installing a setting that isn't declared, as adding one the Mac hasn't
// asks for, writes nothing and says why: not a setting's name; kept by kit
// prefs; an entry of a dict, which kit adds whole; or not set on this Mac.
func TestInstallingAnUndeclaredSettingSaysWhy(t *testing.T) {
	cases := []struct{ name, want string }{
		{"StandardHideWidgets", `couldn't declare it: "StandardHideWidgets" isn't a setting's name: a domain, a colon and a key`},
		{"com.apple.finder:FXPreferredViewStyle", "couldn't declare it: kit prefs keeps it, by its [prefs keys] line"},
		{"com.apple.symbolichotkeys:AppleSymbolicHotKeys:64", "couldn't declare it: kit adds a dictionary whole: add com.apple.symbolichotkeys:AppleSymbolicHotKeys"},
		{"com.apple.WindowManager:HideDesktop", "couldn't declare it: it isn't set on this Mac: set it first, then add it"},
	}
	for _, c := range cases {
		m := newMac(t)
		m.d = defaults.New(m.fake, m.state, func(domain, key string) bool {
			return domain == "com.apple.finder" && key == "FXPreferredViewStyle"
		})
		m.set("com.apple.symbolichotkeys", "<key>AppleSymbolicHotKeys</key><dict><key>60</key><dict/></dict>")
		m.declare()
		if err := m.d.Install(t.Context(), []string{c.name}); err == nil || err.Error() != c.want {
			t.Errorf("Install(%s) = %v; want %q", c.name, err, c.want)
		}
		if calls := strings.Join(m.fake.Calls(), "\n"); strings.Contains(calls, "defaults write") {
			t.Errorf("Install(%s) ran\n%s\nwant nothing written", c.name, calls)
		}
	}
}

// A write to a line kit has never seen as declared that doesn't stick, as
// the Dock keeps its size within bounds, is still changed, for applying to
// try again: never diverged, as if the person changed it.
func TestAWriteThatDoesntStickIsntThePersons(t *testing.T) {
	const name = "com.apple.dock:tilesize"
	m := newMac(t)
	m.set("com.apple.dock", "<key>tilesize</key><integer>48</integer>")
	list := m.declare(name, "-int 600")
	m.fake.On("defaults", "write", "com.apple.dock", "tilesize", "-int", "600")
	m.fake.On("killall", "Dock")
	if err := m.d.Install(t.Context(), []string{name}); err != nil {
		t.Fatal(err)
	}
	m.set("com.apple.dock", "<key>tilesize</key><integer>128</integer>")
	if got, want := m.items(list), []string{name + " changed set to 128 install"}; !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
}

// Removing a setting forgets kit saw it as declared: declared again, it's
// set by applying, not diverged.
func TestARemovedSettingDeclaredAgainIsSet(t *testing.T) {
	const name = "com.apple.dock:autohide"
	m := newMac(t)
	m.set("com.apple.dock", "<key>autohide</key><true/>")
	m.items(m.declare(name, "-bool true"))
	m.fake.On("defaults", "delete", "com.apple.dock", "autohide")
	m.fake.On("killall", "Dock")
	if err := m.d.Remove(t.Context(), []string{name}); err != nil {
		t.Fatal(err)
	}
	m.set("com.apple.dock", "")
	if got, want := m.items(m.declare(name, "-bool true")), []string{name + " missing install"}; !slices.Equal(got, want) {
		t.Errorf("declared again, items = %q, want %q", got, want)
	}
}

// Named, a key kit prefs keeps, or a setting of a domain the Mac hasn't
// (defaults export prints an empty dict for it, as macOS's does), isn't
// found.
func TestKeptKeysAndMissingDomainsArentFoundWhenNamed(t *testing.T) {
	m := newMac(t)
	m.d = defaults.New(m.fake, m.state, func(domain, key string) bool {
		return domain == "com.apple.finder" && key == "FXPreferredViewStyle"
	})
	m.set("com.apple.finder", "<key>FXPreferredViewStyle</key><string>icnv</string>")
	m.set("charger", "")
	m.declare()
	found, err := kind.InstalledOf(t.Context(), m.d, []string{"com.apple.finder:FXPreferredViewStyle", "charger:sleep"})
	if err != nil || len(found) != 0 {
		t.Errorf("InstalledOf() = %+v, %v; want nothing found", found, err)
	}
}

// A value kit writes counts as seen declared, with no look after, as
// reconcile's putting back has none: the Mac changed back by hand to the
// old line's value afterwards is diverged, never overwritten.
func TestAWriteCountsAsSeen(t *testing.T) {
	const name = "com.apple.dock:tilesize"
	m := newMac(t)
	m.set("com.apple.dock", "<key>tilesize</key><integer>60</integer>")
	m.items(m.declare(name, "-int 60"))
	list := m.declare(name, "-int 64")
	m.fake.On("defaults", "write", "com.apple.dock", "tilesize", "-int", "64")
	m.fake.On("killall", "Dock")
	if err := m.d.Install(t.Context(), []string{name}); err != nil {
		t.Fatal(err)
	}
	if got, want := m.items(list), []string{name + " diverged set to 60"}; !slices.Equal(got, want) {
		t.Errorf("changed back by hand, items = %q, want %q", got, want)
	}
}

// A wait looks at what's set while the kind's step compares: the two never
// race.
func TestLookingWhileComparingIsSafe(t *testing.T) {
	m := newMac(t)
	list := m.declare("com.apple.dock:tilesize", "-int 60")
	m.set("com.apple.dock", "<key>tilesize</key><integer>48</integer>")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			_, _ = m.d.Installed(t.Context())
		}
	}()
	for range 20 {
		kind.Compare(t.Context(), m.d, list)
	}
	<-done
}

// A key a [prefs keys] line keeps is kit prefs': never shown as a new,
// changed or removed setting, its value kept for when no line does; this
// host's copy of the domain, which kit prefs doesn't keep, still shows.
func TestKeysKitPrefsKeepsArentSettings(t *testing.T) {
	m := newMac(t)
	m.d = defaults.New(m.fake, m.state, func(domain, key string) bool {
		return domain == "com.apple.finder" && key == "FXPreferredViewStyle"
	})
	m.set("com.apple.finder", "<key>FXPreferredViewStyle</key><string>Nlsv</string>")
	if err := os.WriteFile(filepath.Join(m.state, "settings.json"), []byte(`{"domains": {"com.apple.finder": true, "currentHost:com.apple.finder": true}, "baseline": {"com.apple.finder:FXPreferredViewStyle": "<string>Nlsv</string>"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m.set("com.apple.finder", "<key>FXPreferredViewStyle</key><string>icnv</string><key>ShowPathbar</key><true/>")
	m.set("currentHost:com.apple.finder", "<key>FXPreferredViewStyle</key><string>icnv</string>")
	list := m.declare("currentHost:com.apple.finder:Other", "-bool true")
	want := []string{"currentHost:com.apple.finder:Other missing install", "com.apple.finder:ShowPathbar extra", "currentHost:com.apple.finder:FXPreferredViewStyle extra"}
	if got := m.items(list); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	m.set("com.apple.finder", "<key>ShowPathbar</key><true/>")
	if got := m.items(list); slices.ContainsFunc(got, func(it string) bool { return strings.HasPrefix(it, "com.apple.finder:FXPreferredViewStyle") }) {
		t.Errorf("removed, items = %q; want the kept key left out", got)
	}
	if rec := m.record(); rec.Baseline["com.apple.finder:FXPreferredViewStyle"] != "<string>Nlsv</string>" {
		t.Errorf("record = %+v; want the kept key's value kept", rec)
	}
}
