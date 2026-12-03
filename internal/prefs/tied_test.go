package prefs_test

import (
	"testing"

	"github.com/leeovery/kit/internal/apps"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/prefs"
)

// monitor is an app with a helper, as removing its cask finds it.
var monitor = apps.App{Path: "/Applications/Example Monitor.app", ID: "com.example.monitor", Helpers: []string{"com.example.monitor.helper"}}

// A [prefs keys] line is tied to an app when its domain is the app's, or a
// helper's, case aside: never another's that starts the same.
func TestKeysTiedToAnApp(t *testing.T) {
	for domain, want := range map[string]string{
		"com.example.monitor":        "keeps Example Monitor's settings",
		"COM.example.Monitor":        "keeps Example Monitor's settings",
		"com.example.monitor.helper": "keeps the settings of a helper inside Example Monitor",
		"com.example.monitor-pro":    "",
		"com.example.monitor.other":  "",
		"com.apple.dock":             "",
	} {
		if got := prefs.KeysTiedTo(monitor, config.Entry{Name: domain, Value: "Shown"}); got != want {
			t.Errorf("KeysTiedTo(%s) = %q, want %q", domain, got, want)
		}
	}
}

// A [prefs files] line is tied to an app when it's in the app's container,
// a group container named for it, its Application Support folder, by its
// bundle id or its name, or it's its preferences file, each a helper's
// too: never a vendor's group container the app shares, a folder named for
// another app that starts the same, a folder a wildcard names, nor a file
// elsewhere.
func TestFilesTiedToAnApp(t *testing.T) {
	const home = "/Users/someone"
	for path, want := range map[string]string{
		"~/Library/Containers/com.example.monitor/Data/Library/Preferences/x.plist": "in Example Monitor's container",
		"~/Library/Containers/com.example.monitor.helper":                           "in Example Monitor's container",
		"/Users/someone/Library/Containers/com.example.monitor/Data":                "in Example Monitor's container",
		"~/Library/Group Containers/group.com.example.monitor/settings.json":        "in Example Monitor's group container",
		"~/Library/Group Containers/ABCDE12345.com.example.monitor.shared/db":       "in Example Monitor's group container",
		"~/Library/Application Support/com.example.monitor/config.json":             "in Example Monitor's Application Support folder",
		"~/Library/Application Support/Example Monitor/config.json":                 "in Example Monitor's Application Support folder",
		"~/Library/Application Support/example monitor":                             "in Example Monitor's Application Support folder",
		"~/Library/Preferences/com.example.monitor.plist":                           "Example Monitor's preferences file",
		"~/Library/Preferences/com.example.monitor.helper.plist":                    "Example Monitor's preferences file",
		"~/Library/Group Containers/ABCDE12345.com.example":                         "",
		"~/Library/Group Containers/group.com.example.monitor-pro":                  "",
		"~/Library/Containers/com.example.monitorpro":                               "",
		"~/Library/Containers/com.example.monitor*":                                 "",
		"~/Library/Application Support/Example Monitor Pro/config.json":             "",
		"~/Library/Application Support/*/config.json":                               "",
		"~/Library/Preferences/ByHost/com.example.monitor.0000.plist":               "",
		"~/Library/Preferences/com.example.monitor-pro.plist":                       "",
		"~/Library/Containers":                                     "",
		"~/.config/monitor/config.json":                            "",
		"/Library/Application Support/Example Monitor/config.json": "",
	} {
		if got := prefs.FileTiedTo(home, monitor, config.Entry{Name: path}); got != want {
			t.Errorf("FileTiedTo(%s) = %q, want %q", path, got, want)
		}
	}
}

// A [prefs apps] line is tied to an app when the app it says owns its
// domains is the app, or a helper inside it, case aside: never another app
// whose id starts the same, nor a line that doesn't read as one id.
func TestAppsLinesTiedToAnApp(t *testing.T) {
	for _, tt := range []struct{ domain, app, want string }{
		{"com.example.shared", "com.example.monitor", "says whose settings are Example Monitor's"},
		{"group.example.*", "Com.Example.Monitor", "says whose settings are Example Monitor's"},
		{"com.example.agent", "com.example.monitor.helper", "says whose settings are a helper's inside Example Monitor"},
		{"com.example.monitor", "com.example.monitor-pro", ""},
		{"com.example.monitor", "com.example.monitor.other", ""},
		{"com.example.monitor", "com.example.monitor com.example.other", ""},
		{"com.example.monitor", `"com.example.monitor`, ""},
	} {
		if got := prefs.AppsTiedTo(monitor, config.Entry{Name: tt.domain, Value: tt.app}); got != tt.want {
			t.Errorf("AppsTiedTo(%s %s) = %q, want %q", tt.domain, tt.app, got, tt.want)
		}
	}
}
