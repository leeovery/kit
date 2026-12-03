package apps_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/kit/internal/apps"
)

// An app read has its bundle id, and those of the apps inside it that come
// with it, by their Info.plists: one without a bundle id is left out.
func TestRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example Monitor.app")
	writeApp(t, path, "com.example.monitor")
	writeApp(t, filepath.Join(path, "Contents", "Library", "LoginItems", "Launcher.app"), "com.example.monitor.launcher")
	writeApp(t, filepath.Join(path, "Contents", "MacOS", "Agent.app"), "")
	app := apps.Read(path)
	if app.Path != path || app.ID != "com.example.monitor" || !slices.Equal(app.Helpers, []string{"com.example.monitor.launcher"}) || app.Name() != "Example Monitor" {
		t.Errorf("Read() = %+v, named %q; want its id, its launcher's, and its name", app, app.Name())
	}
	if want := []string{"com.example.monitor", "com.example.monitor.launcher"}; !slices.Equal(app.IDs(), want) {
		t.Errorf("IDs() = %q, want %q", app.IDs(), want)
	}
}

// An app's bundle ids match case aside, as macOS matches them: its own,
// or a helper's, never another's that starts the same.
func TestAppsIDs(t *testing.T) {
	app := apps.App{Path: "/Applications/Example.app", ID: "com.example.app", Helpers: []string{"com.example.app.Helper"}}
	for _, tt := range []struct {
		id          string
		own, helper bool
	}{
		{"com.example.app", true, false},
		{"COM.Example.App", true, false},
		{"com.example.app.helper", false, true},
		{"com.example.app.other", false, false},
		{"com.example", false, false},
	} {
		if own, helper := app.IsOwn(tt.id), app.IsHelper(tt.id); own != tt.own || helper != tt.helper {
			t.Errorf("IsOwn(%s), IsHelper(%[1]s) = %v, %v; want %v, %v", tt.id, own, helper, tt.own, tt.helper)
		}
	}
	if (apps.App{Path: "/Applications/Example.app"}).IsOwn("") {
		t.Error("IsOwn(\"\") of an app without a bundle id = true")
	}
}

// An app holds what's inside its bundle alone: not itself, nor what's
// beside it, nor a folder named as if it started the same.
func TestAppHolds(t *testing.T) {
	app := apps.App{Path: "/Applications/Example.app"}
	for path, want := range map[string]bool{
		"/Applications/Example.app/Contents/MacOS/example-mcp": true,
		"/Applications/Example.app/Contents/../Contents/x":     true,
		"/Applications/Example.app":                            false,
		"/Applications/Example.app2/Contents/MacOS/x":          false,
		"/Applications/Other.app/Contents/MacOS/x":             false,
		"/Applications/Example.app/../Other.app/x":             false,
		"example-mcp": false,
	} {
		if got := app.Holds(path); got != want {
			t.Errorf("Holds(%s) = %v, want %v", path, got, want)
		}
	}
}
