package prefs

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/apps"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/tilde"
	"github.com/leeovery/kit/internal/wildmatch"
)

// KeysTiedTo says why the [prefs keys] line e is there for app alone: the
// domain it keeps keys of is the app's, or a helper's inside it, by its
// bundle id.
func KeysTiedTo(app apps.App, e config.Entry) string {
	switch {
	case app.IsOwn(e.Name):
		return "keeps " + app.Name() + "'s settings"
	case app.IsHelper(e.Name):
		return "keeps the settings of a helper inside " + app.Name()
	}
	return ""
}

// AppsTiedTo says why the [prefs apps] line e is there for app alone: the
// app it says owns its domains is the app, or a helper inside it, by its
// bundle id.
func AppsTiedTo(app apps.App, e config.Entry) string {
	words, err := config.Words(e.Value)
	switch {
	case err != nil || len(words) != 1:
		return ""
	case app.IsOwn(words[0]):
		return "says whose settings are " + app.Name() + "'s"
	case app.IsHelper(words[0]):
		return "says whose settings are a helper's inside " + app.Name()
	}
	return ""
}

// FileTiedTo says why the [prefs files] line e is there for app alone, its
// path in home: it's in the app's container, a group container named for
// it, or its Application Support folder (by its bundle id, or its name), or
// it's the app's preferences file; each of those its helpers' too, by their
// bundle ids. A wildcard in the folder that would say so leaves it untied.
func FileTiedTo(home string, app apps.App, e config.Entry) string {
	rel, err := filepath.Rel(filepath.Join(home, "Library"), filepath.Clean(tilde.Expand(home, e.Name)))
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 2 || wildmatch.HasWildcards(parts[1]) {
		return ""
	}
	folder, ids := parts[1], app.IDs()
	is := func(id string) bool { return strings.EqualFold(folder, id) }
	switch {
	case parts[0] == "Containers" && slices.ContainsFunc(ids, is):
		return "in " + app.Name() + "'s container"
	case parts[0] == "Group Containers" && slices.ContainsFunc(ids, func(id string) bool { return namedFor(folder, id) }):
		return "in " + app.Name() + "'s group container"
	case parts[0] == "Application Support" && (slices.ContainsFunc(ids, is) || strings.EqualFold(folder, app.Name())):
		return "in " + app.Name() + "'s Application Support folder"
	case parts[0] == "Preferences" && len(parts) == 2 && slices.ContainsFunc(ids, func(id string) bool { return strings.EqualFold(folder, id+".plist") }):
		return app.Name() + "'s preferences file"
	}
	return ""
}

// namedFor reports whether a group container's folder, as in
// group.com.example.app or TEAMID.com.example.app.shared, is named for the
// bundle id id: id whole, between dots or the name's ends, case aside.
func namedFor(folder, id string) bool {
	return id != "" && strings.Contains("."+strings.ToLower(folder)+".", "."+strings.ToLower(id)+".")
}
