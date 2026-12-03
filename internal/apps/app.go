package apps

import (
	"path/filepath"
	"slices"
	"strings"
)

// App is an app on the Mac, as removing what installed it finds the lines
// kit-config has for it alone: where it is, its bundle id, and those of the
// apps inside it that come with it (WithHelpers), each as its Info.plist
// says.
type App struct {
	Path    string
	ID      string
	Helpers []string
}

// Read reads the app at path: its bundle id and its helpers', those that
// have one.
func Read(path string) App {
	app := App{Path: filepath.Clean(path), ID: BundleID(path)}
	for _, helper := range WithHelpers(path)[1:] {
		if id := BundleID(helper); id != "" {
			app.Helpers = append(app.Helpers, id)
		}
	}
	return app
}

// Name is the app's name, as its bundle's: Example for Example.app.
func (a App) Name() string {
	return strings.TrimSuffix(filepath.Base(a.Path), ".app")
}

// IsOwn reports whether id is the app's own bundle id, case aside, as macOS
// matches them.
func (a App) IsOwn(id string) bool {
	return a.ID != "" && strings.EqualFold(a.ID, id)
}

// IsHelper reports whether id is the bundle id of an app inside it that
// comes with it, case aside.
func (a App) IsHelper(id string) bool {
	return slices.ContainsFunc(a.Helpers, func(h string) bool { return strings.EqualFold(h, id) })
}

// IDs are its bundle id, then its helpers', those it has.
func (a App) IDs() []string {
	if a.ID == "" {
		return a.Helpers
	}
	return append([]string{a.ID}, a.Helpers...)
}

// Holds reports whether path is inside the app.
func (a App) Holds(path string) bool {
	rel, err := filepath.Rel(a.Path, filepath.Clean(path))
	return err == nil && rel != "." && filepath.IsLocal(rel)
}
