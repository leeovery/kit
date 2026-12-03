package brew_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/kit/internal/apps"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/kind/brew"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

// caskroom has brew --caskroom name a Caskroom holding a folder for each
// of casks, by token, with its install receipt, the artifacts it installed
// as Homebrew writes them: none for "", as a receipt Homebrew didn't write.
func caskroom(t *testing.T, fake *runnertest.Fake, casks map[string]string) {
	t.Helper()
	room := t.TempDir()
	for token, artifacts := range casks {
		receipt := "{}"
		if artifacts != "" {
			receipt = `{"installed_on_request": true, "uninstall_artifacts": ` + artifacts + `}`
		}
		writeFile(t, filepath.Join(room, token, ".metadata", "INSTALL_RECEIPT.json"), receipt)
	}
	fake.On("brew", "--caskroom").Prints(room + "\n")
}

// What the casks put in place is each app their app artifacts name, and
// each folder of apps their suite artifacts do, by the target renaming it
// when there's one, and their uninstall's receipts, one or a list: each as
// its install receipt says, without asking brew, or as brew info does for
// those whose receipt doesn't say.
func TestCasked(t *testing.T) {
	fake := runnertest.New(t)
	caskroom(t, fake, map[string]string{
		"editor":  `[{"app": ["Editor.app"]}, {"zap": [{"trash": "~/.editor"}]}]`,
		"renamed": `[{"app": ["Old Name.app", {"target": "New Name.app"}]}]`,
		"office":  `[{"suite": ["Example Office"]}]`,
		"driver":  `[{"uninstall": [{"pkgutil": ["com.example.driver", "com.example.helper.*"], "quit": "com.example.driver"}]}]`,
		"old":     "",
		"tool":    "",
	})
	fake.On("brew", "info", "--json=v2", "--cask", "old", "tool").Prints(`{"formulae": [], "casks": [
		{"token": "old", "artifacts": [{"app": ["Old.app"]}, {"uninstall": [{"pkgutil": "com.example.old"}]}, {"pkg": ["Old.pkg"]}]},
		{"token": "tool", "artifacts": [{"binary": ["tool"]}]}]}`)
	got, err := brew.New(fake).Casked(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]string{got.Apps, got.Suites, got.Receipts} {
		slices.Sort(list)
	}
	want := brew.Casked{
		Apps:     []string{"Editor.app", "New Name.app", "Old.app"},
		Suites:   []string{"Example Office"},
		Receipts: []string{"com.example.driver", "com.example.helper.*", "com.example.old"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Casked() = %+v\nwant %+v", got, want)
	}
}

// With every receipt saying, brew is asked only where the Caskroom is; with
// no Caskroom, no cask's installed.
func TestCaskedAsksBrewNothingMore(t *testing.T) {
	fake := runnertest.New(t)
	caskroom(t, fake, map[string]string{"editor": `[{"app": ["Editor.app"]}]`})
	if got, err := brew.New(fake).Casked(t.Context()); err != nil || !slices.Equal(got.Apps, []string{"Editor.app"}) || !slices.Equal(fake.Calls(), []string{"brew --caskroom"}) {
		t.Errorf("Casked() = %+v, %v, running %q; want the editor's app, brew asked only where the Caskroom is", got, err, fake.Calls())
	}
	fake = runnertest.New(t)
	fake.On("brew", "--caskroom").Prints(filepath.Join(t.TempDir(), "Caskroom") + "\n")
	if got, err := brew.New(fake).Casked(t.Context()); err != nil || !reflect.DeepEqual(got, brew.Casked{}) {
		t.Errorf("Casked() with no Caskroom = %+v, %v; want nothing", got, err)
	}
}

// The apps a cask installed are those its install receipt names, by the
// target renaming one, in the folder casks install into, each with its
// helpers' bundle ids; brew info says a cask's apps when its receipt
// doesn't; and an app not there, or in another folder, isn't one.
func TestTheAppsACaskInstalled(t *testing.T) {
	fake := runnertest.New(t)
	caskroom(t, fake, map[string]string{
		"monitor": `[{"app": ["Old Monitor.app", {"target": "Example Monitor.app"}, "Gone.app"]}, {"binary": ["monitor"]}]`,
		"other":   "",
	})
	fake.On("brew", "info", "--json=v2", "--cask", "owner/tap/other").Prints(`{"formulae": [], "casks": [{"token": "other", "artifacts": [{"app": ["Other.app"]}]}]}`)
	dir, elsewhere := t.TempDir(), t.TempDir()
	monitor := installApp(t, dir, "Example Monitor.app", "com.example.monitor")
	installApp(t, filepath.Join(monitor, "Contents", "Library", "LoginItems"), "Launcher.app", "com.example.monitor.launcher")
	other := installApp(t, dir, "Other.app", "com.example.other")
	installApp(t, elsewhere, "Gone.app", "com.example.gone")
	k := withApps(fake, dir, elsewhere).Casks().(kind.AppInstaller)

	got, err := k.AppsOf(t.Context(), "monitor")
	want := []apps.App{{Path: monitor, ID: "com.example.monitor", Helpers: []string{"com.example.monitor.launcher"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("AppsOf(monitor) = %+v, %v; want %+v", got, err, want)
	}
	got, err = k.AppsOf(t.Context(), "owner/tap/other")
	if want := []apps.App{{Path: other, ID: "com.example.other"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("AppsOf(owner/tap/other) = %+v, %v; want %+v, as brew info says", got, err, want)
	}
}
