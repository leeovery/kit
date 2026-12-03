package login_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/leeovery/kit/internal/apps"
	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/hold"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/kind/login"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

const items = `[{"name":"Dropbox","path":"/Applications/Dropbox.app","id":"com.getdropbox.dropbox"},` +
	`{"name":"Keyboard Maestro Engine","path":"/Applications/Keyboard Maestro.app/Contents/MacOS/Keyboard Maestro Engine.app","id":"com.stairways.keyboardmaestro.engine"},` +
	`{"name":"Gone Helper","path":"","id":""}]`

// osascript is osascript's arguments for script, given args.
func osascript(script string, args ...string) []string {
	return append([]string{"-l", "JavaScript", "-e", script}, args...)
}

func declared(names ...string) config.List {
	l := config.List{Kind: "login"}
	for _, n := range names {
		l.Entries = append(l.Entries, config.Entry{Name: n, File: "login"})
	}
	return l
}

func TestInstalled(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.ReadScript)...).Prints(items)
	got, err := login.New(fake, "/home").Installed(t.Context())
	want := []kind.Installed{{Name: "com.getdropbox.dropbox", Explicit: true}, {Name: "com.stairways.keyboardmaestro.engine", Explicit: true}, {Name: "Gone-Helper", Explicit: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Installed() = %+v, %v; want %+v", got, err, want)
	}
}

// timedOut is what osascript says when System Events didn't answer in
// time, as while macOS asks whether the terminal may control it.
const timedOut = "execution error: Error: Error: AppleEvent timed out. (-1712)"

// Without macOS's permission to control System Events, refused or never
// answered, the login items need the person at the Mac: their step says
// what isn't allowed and where to allow it, and doesn't fail.
func TestWithoutTheAutomationPermission(t *testing.T) {
	for name, answer := range map[string]func(*runnertest.Script){
		"refused": func(s *runnertest.Script) {
			s.Exits(1).PrintsToStderr("execution error: Not authorized to send Apple events to System Events. (-1743)")
		},
		"never answered": func(s *runnertest.Script) { s.Exits(1).PrintsToStderr(timedOut) },
	} {
		t.Run(name, func(t *testing.T) {
			fake := runnertest.New(t)
			answer(fake.On("osascript", osascript(login.ReadScript)...))
			got := kind.Compare(t.Context(), login.New(fake, "/home"), declared("com.getdropbox.dropbox"))
			want := check.Item{
				ID: "login-item:allowed", Name: "macOS hasn't let the terminal control System Events", State: check.NotAllowed,
				Detail: "System Settings › Privacy & Security › Automation",
			}
			if got.State != check.Attention || len(got.Items) != 1 || got.Items[0] != want {
				t.Errorf("Compare() = %+v, want it needing you: %+v", got, want)
			}
			if calls := fake.Calls(); len(calls) != 1 {
				t.Errorf("ran osascript %d times, want once: nothing was asked meanwhile", len(calls))
			}
		})
	}
}

// What osascript says is on its execution error line: a line the script
// logged above it, mentioning the permission, is no permission refused.
// What osascript prints is what it does.
func TestOsascriptSaysWhyOnItsErrorLine(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.ReadScript)...).Exits(1).
		PrintsToStderr("System Events said (-1743) Not authorized before\n61:85: execution error: the login item is gone (-2700)\n")
	_, err := login.New(fake, "/home").Installed(t.Context())
	if err == nil || !strings.Contains(err.Error(), "the login item is gone (-2700)") {
		t.Errorf("Installed() error = %v, want osascript's", err)
	}
}

// While macOS asks whether the terminal may control System Events, as kit's
// watch for its windows holds the run's time limits, System Events not
// answering in time isn't a failure: it's asked again, while the question's
// up, and once it's been answered.
func TestTheAutomationPermissionAnsweredLate(t *testing.T) {
	var asking atomic.Bool
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.ReadScript)...).
		Does(func() { asking.Store(true) }).Exits(1).PrintsToStderr(timedOut).Then().
		Exits(1).PrintsToStderr(timedOut).Then().
		Does(func() { asking.Store(false) }).Prints(items)
	got, err := login.New(fake, "/home").Installed(hold.With(t.Context(), asking.Load))
	if err != nil || len(got) != 3 {
		t.Errorf("Installed() = %+v, %v; want the login items, once the question was answered", got, err)
	}
	if calls := fake.Calls(); len(calls) != 3 {
		t.Errorf("ran osascript %d times, want 3: twice while macOS asked, then once it was answered", len(calls))
	}
}

// A declared login item whose app isn't installed is held up, saying so.
func TestCompare(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.ReadScript)...).Prints(items)
	fake.On("osascript", osascript(login.IdentifyScript, "com.example.notyet", "com.manytricks.moom")...).
		Prints(`[{"id":"","name":"","path":""},{"id":"com.manytricks.Moom","name":"Moom.app","path":"/Applications/Moom.app"}]`)
	l := login.New(fake, "/home")
	l.AppDirs = []string{t.TempDir()}
	got := kind.Compare(t.Context(), l, declared("Com.GetDropbox.Dropbox", "com.manytricks.moom", "com.example.notyet"))
	want := []check.Item{
		{ID: "login-item:com.example.notyet", Name: "com.example.notyet", State: kind.Missing, Detail: "not installed: install the app, or open the app it comes with"},
		{ID: "login-item:com.manytricks.moom", Name: "com.manytricks.moom", State: kind.Missing, Action: kind.Install},
		{ID: "login-item:Gone-Helper", Name: "Gone-Helper", State: kind.Extra},
		{ID: "login-item:com.stairways.keyboardmaestro.engine", Name: "com.stairways.keyboardmaestro.engine", State: kind.Extra},
	}
	if got.Summary != "3 declared, 1 installed" || !slices.Equal(got.Items, want) {
		t.Errorf("Compare() = %+v\nwant items %+v", got, want)
	}
}

// An app LaunchServices doesn't know yet, as one installed a moment ago, or
// a helper inside another app, as Keyboard Maestro's engine, till that's
// been opened, is looked for in the folders apps live in, and in the
// folders inside each app where its helpers live, each read from its
// bundle: found, its login item can be added. Only what LaunchServices
// missed is looked for, and one found nowhere is held up.
func TestAnAppLaunchServicesDoesntKnowIsLookedFor(t *testing.T) {
	apps, more := t.TempDir(), t.TempDir()
	spaceman := filepath.Join(apps, "Spaceman.app")
	maestro := filepath.Join(apps, "Keyboard Maestro.app")
	engine := filepath.Join(maestro, "Contents/MacOS/Keyboard Maestro Engine.app")
	atLogin, helper := filepath.Join(apps, "DBngin.app/Contents/Library/LoginItems/Login.app"), filepath.Join(more, "Tool.app/Contents/Helpers/Helper.app")
	for _, dir := range []string{spaceman, engine, atLogin, helper, filepath.Join(maestro, "Contents/Resources/Not A Helper.app")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(apps, "notes.app.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.ReadScript)...).Prints("[]")
	none := `{"id":"","name":"","path":""}`
	fake.On("osascript", osascript(login.IdentifyScript, "com.example.gone", "com.manytricks.moom", "com.stairways.keyboardmaestro.engine", "dev.example.spaceman")...).
		Prints(`[` + none + `,{"id":"com.manytricks.Moom","name":"Moom.app","path":"/Applications/Moom.app"},` + none + `,` + none + `]`)
	fake.On("osascript", osascript(login.IdentifyScript, filepath.Join(apps, "DBngin.app"), atLogin, maestro, engine, spaceman, filepath.Join(more, "Tool.app"), helper)...).
		Prints(`[{"id":"com.example.dbngin","name":"DBngin.app","path":"` + filepath.Join(apps, "DBngin.app") + `"},{"id":"com.example.login","name":"Login.app","path":"` + atLogin + `"},` +
			`{"id":"com.stairways.keyboardmaestro.editor","name":"Keyboard Maestro.app","path":"` + maestro + `"},` +
			`{"id":"com.stairways.keyboardmaestro.engine","name":"Keyboard Maestro Engine.app","path":"` + engine + `"},` +
			`{"id":"Dev.Example.Spaceman","name":"Spaceman.app","path":"` + spaceman + `"},` +
			`{"id":"com.example.tool","name":"Tool.app","path":"` + filepath.Join(more, "Tool.app") + `"},` + none + `]`)
	l := login.New(fake, "/home")
	l.AppDirs = []string{apps, filepath.Join(more, "missing"), more}
	got := kind.Compare(t.Context(), l, declared("com.example.gone", "com.manytricks.moom", "com.stairways.keyboardmaestro.engine", "dev.example.spaceman"))
	want := []check.Item{
		{ID: "login-item:com.example.gone", Name: "com.example.gone", State: kind.Missing, Detail: "not installed: install the app, or open the app it comes with"},
		{ID: "login-item:com.manytricks.moom", Name: "com.manytricks.moom", State: kind.Missing, Action: kind.Install},
		{ID: "login-item:com.stairways.keyboardmaestro.engine", Name: "com.stairways.keyboardmaestro.engine", State: kind.Missing, Action: kind.Install},
		{ID: "login-item:dev.example.spaceman", Name: "dev.example.spaceman", State: kind.Missing, Action: kind.Install},
	}
	if !slices.Equal(got.Items, want) {
		t.Errorf("Compare() = %+v\nwant items %+v", got.Items, want)
	}
	fake.On("osascript", osascript(login.IdentifyScript, "com.stairways.keyboardmaestro.engine", "dev.example.spaceman")...).Prints(`[` + none + `,` + none + `]`)
	fake.On("osascript", osascript(login.AddScript, engine, spaceman)...)
	if err := l.Install(t.Context(), []string{"com.stairways.keyboardmaestro.engine", "dev.example.spaceman"}); err != nil {
		t.Errorf("Install() = %v, want the login items added by the paths found", err)
	}
}

func TestInstallAndRemove(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.IdentifyScript, "com.manytricks.Moom")...).
		Prints(`[{"id":"com.manytricks.Moom","name":"Moom.app","path":"/Applications/Moom.app"}]`)
	fake.On("osascript", osascript(login.AddScript, "/Applications/Moom.app")...)
	fake.On("osascript", osascript(login.ReadScript)...).Prints(items)
	fake.On("osascript", osascript(login.DeleteScript, "Keyboard Maestro Engine")...)
	l := login.New(fake, "/home")
	if err := l.Install(t.Context(), []string{"com.manytricks.Moom"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Remove(t.Context(), []string{"com.stairways.keyboardmaestro.engine"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Remove(t.Context(), []string{"com.example.nosuch"}); err == nil {
		t.Error("Remove() of an item there isn't = nil error")
	}
}

func TestDescribe(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("osascript", osascript(login.ReadScript)...).Prints(items)
	fake.On("osascript", osascript(login.IdentifyScript, "com.manytricks.Moom")...).
		Prints(`[{"id":"com.manytricks.Moom","name":"Moom.app","path":"/Applications/Moom.app"}]`)
	l := login.New(fake, "/home")
	for name, want := range map[string]string{"com.getdropbox.dropbox": "Dropbox", "com.manytricks.Moom": "Moom"} {
		if got := l.Describe(t.Context(), name); got != want {
			t.Errorf("Describe(%s) = %q, want %q", name, got, want)
		}
	}
}

// kit add login finds the app from its name, path or bundle id.
func TestFind(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(home, "Applications", "Tiny Tool.app")
	if err := os.MkdirAll(app, 0o700); err != nil {
		t.Fatal(err)
	}
	fake := runnertest.New(t)
	tiny := `[{"id":"com.example.tiny","name":"Tiny Tool.app","path":"` + app + `"}]`
	fake.On("osascript", osascript(login.IdentifyScript, app)...).Prints(tiny)
	fake.On("osascript", osascript(login.IdentifyScript, "com.example.tiny")...).Prints(tiny)
	l := login.New(fake, home)
	want := []kind.Found{{Name: "com.example.tiny", Label: "Tiny Tool (" + app + ")"}}
	for _, typed := range []string{"Tiny Tool", "~/Applications/Tiny Tool.app", app, "com.example.tiny"} {
		if got, err := l.Find(t.Context(), typed); err != nil || !slices.Equal(got, want) {
			t.Errorf("Find(%q) = %+v, %v; want %+v", typed, got, err, want)
		}
	}
	if _, err := l.Find(t.Context(), "Nothing Like It"); err == nil || !strings.Contains(err.Error(), "no app called Nothing Like It") {
		t.Errorf("Find() of no app = %v", err)
	}
}

// A login item is tied to an app when it opens the app, or a helper inside
// it, by its bundle id, case aside: never another app's helper whose id
// starts the same, nor one declared by its name.
func TestLoginItemsTiedToAnApp(t *testing.T) {
	app := apps.App{Path: "/Applications/Example Monitor.app", ID: "com.example.monitor", Helpers: []string{"com.example.monitor.LaunchAtLogin"}}
	l := login.New(runnertest.New(t), "/home")
	for name, want := range map[string]string{
		"com.example.monitor":               "opens Example Monitor at login",
		"com.example.monitor.launchatlogin": "opens a helper inside Example Monitor at login",
		"com.example.monitor-pro":           "",
		"com.example.monitor.agent":         "",
		"com.example":                       "",
		"Example-Monitor":                   "",
	} {
		if got := l.TiedTo(app, config.Entry{Name: name}); got != want {
			t.Errorf("TiedTo(%s) = %q, want %q", name, got, want)
		}
	}
}
