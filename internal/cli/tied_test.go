package cli_test

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/kind/login"
	"github.com/leeovery/kit/internal/render/rendertest"
	"github.com/leeovery/kit/internal/runner"
)

// tiedLoginItems are the login items System Events has: Example App's
// launcher, and another app's.
const tiedLoginItems = `[{"name":"Launcher","path":"/Applications/Example App.app/Contents/Library/LoginItems/Launcher.app","id":"com.example.app.launcher"},` +
	`{"name":"Other","path":"/Applications/Other.app","id":"com.example.other"}]`

// tiedWorld is leavingWorld, its cask's app, Example App, installed, with a
// launcher inside it, and Claude Code installed; laptop declares lines
// only Example App has a use for, among others like them that aren't, as
// lines says, by section.
func tiedWorld(t *testing.T, files bool, lines map[string]string) *world {
	t.Helper()
	w := leavingWorld(t, files)
	w.installApp(t, "Example App", "com.example.app")
	w.installApp(t, filepath.Join("Example App.app", "Contents", "Library", "LoginItems", "Launcher"), "com.example.app.launcher")
	for header, body := range lines {
		w.writeSection(t, "laptop", header, body)
	}
	w.write(t, ".claude.json", `{"mcpServers": {"example": {"type": "stdio", "command": "`+filepath.Join(w.home, "Applications", "Example App.app", "Contents", "MacOS", "example-mcp")+`"}}}`)
	w.fake.On("claude", "--version")
	w.fake.On("osascript", "-l", "JavaScript", "-e", login.ReadScript).Prints(tiedLoginItems)
	return w
}

// exampleLines are a line of each sort only Example App has a use for,
// beside others like them.
var exampleLines = map[string]string{
	"macos login items": "com.example.app.launcher\ncom.example.other\n",
	"claude mcp":        "docs --transport http https://docs.example.com/mcp\nexample -- \"~/Applications/Example App.app/Contents/MacOS/example-mcp\"\n",
	"prefs keys":        "com.example.app Shown\n",
	"prefs files":       "~/.config/other/config.json\n~/Library/Application Support/Example App/config.json\n",
}

// exampleTied are the ids of exampleLines' lines tied to Example App, in
// the order they're taken out, and the question listing them, as asked.
var (
	exampleTied = []string{"login-item:com.example.app.launcher", "claude-mcp:example", "prefs-files:~/Library/Application Support/Example App/config.json", "prefs-keys:com.example.app"}
	exampleAsks = "Example App's lines in kit-config\n\n" + strings.Join([]string{
		"[macos login items] com.example.app.launcher · opens a helper inside Example App at login",
		`[claude mcp] example -- "~/Applications/Example App.app/Contents/MacOS/example-mcp" · runs a program inside Example App`,
		"[prefs files] ~/Library/Application Support/Example App/config.json · in Example App's Application Support folder",
		"[prefs keys] com.example.app Shown · keeps Example App's settings",
	}, "\n")
)

// takesOut scripts taking exampleLines' tied lines off the Mac: the login
// item, then the MCP server.
func takesOut(w *world) {
	w.fake.On("osascript", "-l", "JavaScript", "-e", login.DeleteScript, "Launcher")
	w.fake.On("claude", "mcp", "remove", "-s", "user", "example")
}

// deletedAt is where, among the commands w's kit ran, it deleted the
// launcher's login item: -1 for nowhere.
func deletedAt(w *world) int {
	return slices.IndexFunc(w.fake.Commands(), func(c runner.Command) bool {
		return slices.Equal(c.Args, []string{"-l", "JavaScript", "-e", login.DeleteScript, "Launcher"})
	})
}

// takenOffInTurn checks the app's login item was taken off before the
// app's uninstall, while it's there to say whose it is, and its MCP server
// after, once the app had gone.
func takenOffInTurn(t *testing.T, w *world) {
	t.Helper()
	calls := w.fake.Calls()
	deleted, uninstalled, removed := deletedAt(w), slices.Index(calls, "brew uninstall --cask example-app"), slices.Index(calls, "claude mcp remove -s user example")
	if deleted < 0 || uninstalled < deleted || removed < uninstalled {
		t.Errorf("ran %q, want the login item taken off, then the app uninstalled, then the MCP server removed", calls)
	}
}

// exampleLeft are exampleLines' sections once the tied lines are out.
var exampleLeft = map[string]string{
	"macos login items": "com.example.other\n",
	"claude mcp":        "docs --transport http https://docs.example.com/mcp\n",
	"prefs keys":        "",
	"prefs files":       "~/.config/other/config.json\n",
}

// sections checks laptop's sections are as want says.
func sections(t *testing.T, w *world, want map[string]string) {
	t.Helper()
	for header, lines := range want {
		if got := w.readSection(t, "laptop", header); got != lines {
			t.Errorf("[%s] =\n%s\nwant\n%s", header, got, lines)
		}
	}
}

// Removing a cask finds the lines kit-config has for its app alone, by its
// bundle id, its helpers', its path and its name, read from the app before
// it's uninstalled: a line of this Mac's, or the shared file's with
// --shared, tied plainly. Without a terminal, and without a flag to say
// what becomes of them, they're refused before anything's uninstalled,
// naming them and the flags; with none, nothing changes from before.
func TestRemovingACaskFindsTheLinesForItsAppAlone(t *testing.T) {
	for _, tt := range []struct {
		name          string
		header, lines string
		scope         string
		shared        bool
		tied          []string
	}{
		{name: "its login item", header: "macos login items", lines: "com.example.app\n", tied: []string{"login-item:com.example.app"}},
		{name: "its helper's login item", header: "macos login items", lines: "com.example.app.launcher\n", tied: []string{"login-item:com.example.app.launcher"}},
		{name: "another app's like it", header: "macos login items", lines: "com.example.app-helper\ncom.example.application\nExample-App\n"},
		{name: "an MCP server running inside it", header: "claude mcp", lines: `example -- "~/Applications/Example App.app/Contents/MacOS/example-mcp"` + "\n", tied: []string{"claude-mcp:example"}},
		{name: "a project's", header: "claude mcp ~/Code/site", lines: `example {"type":"stdio","command":"~/Applications/Example App.app/Contents/MacOS/example-mcp"}` + "\n", tied: []string{"claude-mcp:~/Code/site:example"}},
		{name: "an MCP server elsewhere", header: "claude mcp", lines: "example -- /opt/homebrew/bin/example-mcp\n"},
		{name: "its settings' keys", header: "prefs keys", lines: "com.example.app Shown --restart Example\n", tied: []string{"prefs-keys:com.example.app"}},
		{name: "a helper's settings' keys", header: "prefs keys", lines: "com.example.app.launcher Shown\n", tied: []string{"prefs-keys:com.example.app.launcher"}},
		{name: "its settings files", header: "prefs files", lines: "~/Library/Containers/com.example.app/Data/x.json\n~/Library/Preferences/com.example.app.plist\n",
			tied: []string{"prefs-files:~/Library/Containers/com.example.app/Data/x.json", "prefs-files:~/Library/Preferences/com.example.app.plist"}},
		{name: "a vendor's settings files", header: "prefs files", lines: "~/Library/Group Containers/TEAM.com.example/x.json\n~/Library/Application Support/Example App Pro\n"},
		{name: "whose settings it says are its", header: "prefs apps", lines: "com.example.shared com.example.app\n", tied: []string{"prefs-apps:com.example.shared"}},
		{name: "whose settings it says are another app's", header: "prefs apps", lines: "com.example.app com.example.application\n"},
		{name: "the shared file's", scope: "shared", header: "macos login items", lines: "com.example.app\n"},
		{name: "another Mac's", scope: "studio", header: "macos login items", lines: "com.example.app\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := tiedWorld(t, false, nil)
			w.writeSection(t, cmp.Or(tt.scope, "laptop"), tt.header, tt.lines)
			if tt.tied != nil {
				_, errOut, code := w.run(t, "cask", "remove", "example-app")
				want := "kit-config has lines for Example App alone (" + strings.Join(tt.tied, ", ") + "): --remove-lines takes them out too, --keep-lines keeps them"
				if code == 0 || !strings.Contains(errOut, want) || ran(w, "brew uninstall --cask example-app") {
					t.Errorf("kit cask remove printed %q, exit %d, ran %q; want it refused before anything's uninstalled: %q", errOut, code, w.fake.Calls(), want)
				}
				return
			}
			w.fake.On("brew", "uninstall", "--cask", "example-app")
			w.expectSync(t, []string{"laptop/declarations"}, "kit cask remove example-app (laptop)")
			if out, errOut, code := w.run(t, "cask", "remove", "example-app"); code != 0 || !strings.Contains(out, "example-app ok uninstalled; out of laptop\n") {
				t.Errorf("kit cask remove printed\n%s%s exit %d; want it uninstalled as before, its lines left", out, errOut, code)
			}
			if got := w.readSection(t, cmp.Or(tt.scope, "laptop"), tt.header); got != tt.lines {
				t.Errorf("[%s] = %q, want it as it was, %q", tt.header, got, tt.lines)
			}
		})
	}
}

// At a terminal, once it's asked about what the app leaves, removing a cask
// lists the lines kit-config has for its app alone, each with why, and asks
// once whether to take them out too: removing them takes each off the Mac,
// as its kind's remove does, the login item while its app's still there to
// say whose it is, and out of laptop, in one commit with the cask's;
// keeping them leaves them, and the cask's removed as before.
func TestRemovingACaskAsksAboutItsLines(t *testing.T) {
	for _, tt := range []struct {
		name    string
		answer  int
		message string
		left    map[string]string
	}{
		{"remove them", 1, "kit cask remove example-app (laptop), with " + strings.Join(exampleTied, ", "), exampleLeft},
		{"keep them", 0, "kit cask remove example-app (laptop)", exampleLines},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := tiedWorld(t, true, exampleLines)
			w.terminal = true
			var offered [][]string
			w.choose = func(question string, options []string) (int, error) {
				offered = append(offered, options)
				if ran(w, "brew uninstall --cask example-app") {
					t.Error("asked once it had uninstalled")
				}
				if question != exampleAsks {
					return 0, nil
				}
				return tt.answer, nil
			}
			takesOut(w)
			w.fake.On("brew", "uninstall", "--cask", "example-app")
			w.expectSync(t, []string{"laptop/declarations"}, tt.message)
			out, errOut, code := w.run(t, "cask", "remove", "example-app")
			if code != 0 {
				t.Fatalf("kit cask remove printed\n%s%s exit %d", out, errOut, code)
			}
			matches(t, "cask-remove-"+strings.ReplaceAll(tt.name, " ", "-"), turned(rendertest.Styled(out)))
			if want := []string{"Example App's settings and files\n\n" + strings.Join(exampleLeaves, "\n"), exampleAsks}; !slices.Equal(w.asked, want) {
				t.Errorf("asked\n%q\nwant\n%q", w.asked, want)
			}
			if len(offered) != 2 || !slices.Equal(offered[1], []string{"Keep them", "Remove them"}) {
				t.Errorf("offered %q, want Keep them or Remove them, second", offered)
			}
			sections(t, w, tt.left)
			if tt.answer == 0 && (deletedAt(w) >= 0 || ran(w, "claude mcp remove -s user example")) {
				t.Errorf("ran %q, want the lines kept, as they are on the Mac too", w.fake.Calls())
			}
			if tt.answer == 1 {
				takenOffInTurn(t, w)
			}
		})
	}
}

// --remove-lines takes the lines out, and --keep-lines keeps them, without
// asking, at a terminal or not; not both. --keep, keeping what the app
// leaves, leaves its lines to be asked about.
func TestRemovingACasksLinesByFlags(t *testing.T) {
	w := tiedWorld(t, false, exampleLines)
	takesOut(w)
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations"}, "kit cask remove example-app (laptop), with "+strings.Join(exampleTied, ", "))
	out, errOut, code := w.run(t, "cask", "remove", "example-app", "--remove-lines")
	matches(t, "cask-remove-lines", out)
	if code != 0 {
		t.Errorf("kit cask remove --remove-lines printed\n%s%s exit %d", out, errOut, code)
	}
	sections(t, w, exampleLeft)

	w = tiedWorld(t, false, exampleLines)
	w.terminal = true
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations"}, "kit cask remove example-app (laptop)")
	if _, errOut, code := w.run(t, "cask", "remove", "example-app", "--keep-lines"); code != 0 || len(w.asked) != 0 {
		t.Errorf("kit cask remove --keep-lines: exit %d (%s), asked %q; want it removed as before, unasked", code, errOut, w.asked)
	}
	sections(t, w, exampleLines)

	w = tiedWorld(t, true, exampleLines)
	w.terminal = true
	w.choose = func(string, []string) (int, error) { return 0, nil }
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations"}, "kit cask remove example-app (laptop)")
	if _, errOut, code := w.run(t, "cask", "remove", "example-app", "--keep"); code != 0 || !slices.Equal(w.asked, []string{exampleAsks}) {
		t.Errorf("kit cask remove --keep: exit %d (%s), asked %q; want its lines alone asked about", code, errOut, w.asked)
	}

	w = tiedWorld(t, false, exampleLines)
	if _, errOut, code := w.run(t, "cask", "remove", "example-app", "--remove-lines", "--keep-lines"); code != 2 || !strings.Contains(errOut, "--remove-lines or --keep-lines, not both") {
		t.Errorf("kit cask remove --remove-lines --keep-lines printed %q, exit %d", errOut, code)
	}
}

// With --shared, a cask declared for every Mac takes the shared file's lines
// for its app out too, with this Mac's.
func TestRemovingASharedCasksLines(t *testing.T) {
	w := tiedWorld(t, false, map[string]string{"prefs keys": "com.example.app Shown\n"})
	w.writeSection(t, "laptop", "homebrew casks", "")
	w.writeSection(t, "shared", "homebrew casks", "example-app\nghostty\n")
	w.writeSection(t, "shared", "prefs files", "~/Library/Preferences/com.example.app.plist\n")
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations", "shared/declarations"},
		"kit cask remove example-app (laptop), with prefs-files:~/Library/Preferences/com.example.app.plist, prefs-keys:com.example.app")
	if out, errOut, code := w.run(t, "cask", "remove", "example-app", "--shared", "--remove-lines"); code != 0 {
		t.Fatalf("kit cask remove --shared --remove-lines printed\n%s%s exit %d", out, errOut, code)
	}
	if shared, laptop := w.readSection(t, "shared", "prefs files"), w.readSection(t, "laptop", "prefs keys"); shared != "" || laptop != "" {
		t.Errorf("shared's [prefs files] = %q, laptop's [prefs keys] = %q; want both out", shared, laptop)
	}
}

// lineWorldTied is tiedWorld, with exampleLines, for a copied line: brew
// finds no formula example-app, and lists the cask till it's uninstalled.
func lineWorldTied(t *testing.T) *world {
	t.Helper()
	w := tiedWorld(t, false, exampleLines)
	w.notAFormula("example-app")
	w.fake.On("brew", "list", "--cask", "--full-name", "-1").Prints("ghostty\nexample-app\n").Then().Prints("ghostty\n")
	return w
}

// A copied uninstall line of a cask is the same removal: the lines kit-config
// has for its app alone are found, asked about at a terminal, and taken out
// first with --remove-lines, which kit takes out of the line, as it does
// --shared; kept with --keep-lines; refused without a terminal or either,
// before the line runs.
func TestAnUninstallLineOfACaskTakesItsLines(t *testing.T) {
	w := lineWorldTied(t)
	takesOut(w)
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations"}, "kit brew uninstall example-app (laptop), with "+strings.Join(exampleTied, ", "))
	out, errOut, code := w.run(t, "brew", "uninstall", "--cask", "--remove-lines", "example-app")
	if code != 0 || !strings.Contains(out, "login-item:com.example.app.launcher ok removed from login items; out of laptop\n") {
		t.Fatalf("kit brew uninstall --remove-lines printed\n%s%s exit %d", out, errOut, code)
	}
	sections(t, w, exampleLeft)
	takenOffInTurn(t, w)

	w = lineWorldTied(t)
	w.terminal = true
	w.choose = func(string, []string) (int, error) { return 1, nil }
	takesOut(w)
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations"}, "kit brew uninstall example-app (laptop), with "+strings.Join(exampleTied, ", "))
	if _, errOut, code := w.run(t, "brew", "uninstall", "--cask", "example-app"); code != 0 || !slices.Equal(w.asked, []string{exampleAsks}) {
		t.Errorf("kit brew uninstall at a terminal: exit %d (%s), asked %q; want its lines asked about", code, errOut, w.asked)
	}
	sections(t, w, exampleLeft)

	w = lineWorldTied(t)
	w.fake.On("brew", "uninstall", "--cask", "example-app")
	w.expectSync(t, []string{"laptop/declarations"}, "kit brew uninstall example-app (laptop)")
	if _, errOut, code := w.run(t, "brew", "uninstall", "--cask", "example-app", "--keep-lines"); code != 0 {
		t.Errorf("kit brew uninstall --keep-lines: exit %d (%s)", code, errOut)
	}
	sections(t, w, exampleLines)

	w = lineWorldTied(t)
	_, errOut, code = w.run(t, "brew", "uninstall", "--cask", "example-app")
	if want := "--remove-lines takes them out too, --keep-lines keeps them"; code == 0 || !strings.Contains(errOut, want) || ran(w, "brew uninstall --cask example-app") {
		t.Errorf("kit brew uninstall without a terminal printed %q, exit %d, ran %q; want it refused before the line runs: %q", errOut, code, w.fake.Calls(), want)
	}
}

// --remove-lines and --keep-lines are an uninstall's, not both; and only a
// line whose things can be casks' apps takes them, its help saying so.
func TestALinesLinesFlags(t *testing.T) {
	w := lineWorldTied(t)
	for _, line := range [][]string{
		{"brew", "install", "--cask", "--remove-lines", "example-app"},
		{"brew", "uninstall", "--cask", "--remove-lines", "--keep-lines", "example-app"},
	} {
		if _, errOut, code := w.run(t, line...); code != 2 || !strings.Contains(errOut, "--remove-lines") || len(w.fake.Calls()) != 0 {
			t.Errorf("kit %s printed %q, exit %d, ran %q; want it refused", strings.Join(line, " "), errOut, code, w.fake.Calls())
		}
	}
	if out, _, _ := w.run(t, "brew", "uninstall", "--help"); !strings.Contains(out, "--remove-lines") {
		t.Errorf("kit brew uninstall --help printed\n%s\nwant --remove-lines", out)
	}
	if out, _, _ := w.run(t, "npm", "uninstall", "--help"); strings.Contains(out, "--remove-lines") {
		t.Errorf("kit npm uninstall --help printed\n%s\nwant no --remove-lines", out)
	}
}

// A removal that fails partway leaves the app and its lines together, by
// kit cask remove and by a copied line alike: a login item that can't be
// taken off holds the app's uninstall back, so neither changes; an
// uninstall that fails, the login item gone first, holds back the lines
// that go once the app has, so they stay on the Mac and declared. Only what
// was taken out is named in the commit.
func TestARemovalThatFailsKeepsTheAppAndItsLinesTogether(t *testing.T) {
	const denied = "execution error: Not authorized to send Apple events to System Events. (-1743)"
	keptLines := map[string]string{
		"macos login items": "com.example.other\n",
		"claude mcp":        exampleLines["claude mcp"],
		"prefs keys":        exampleLines["prefs keys"],
		"prefs files":       exampleLines["prefs files"],
	}
	for _, tt := range []struct {
		name    string
		line    []string
		fails   string
		message string
		left    map[string]string
	}{
		{"the login item, kit cask remove", []string{"cask", "remove", "example-app", "--remove-lines"}, "login item", "", exampleLines},
		{"the login item, a copied line", []string{"brew", "uninstall", "--cask", "--remove-lines", "example-app"}, "login item", "", exampleLines},
		{"the uninstall, kit cask remove", []string{"cask", "remove", "example-app", "--remove-lines"}, "uninstall", "kit cask remove example-app (laptop), with login-item:com.example.app.launcher", keptLines},
		{"the uninstall, a copied line", []string{"brew", "uninstall", "--cask", "--remove-lines", "example-app"}, "uninstall", "kit brew uninstall example-app (laptop), with login-item:com.example.app.launcher", keptLines},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := tiedWorld(t, false, exampleLines)
			w.notAFormula("example-app")
			w.fake.On("brew", "list", "--cask", "--full-name", "-1").Prints("ghostty\nexample-app\n")
			takesOut(w)
			w.fake.On("brew", "uninstall", "--cask", "example-app")
			switch tt.fails {
			case "login item":
				w.fake.On("osascript", "-l", "JavaScript", "-e", login.DeleteScript, "Launcher").Exits(1).PrintsToStderr(denied)
			case "uninstall":
				w.fake.On("brew", "uninstall", "--cask", "example-app").Exits(1).PrintsToStderr("Error: example-app is in use")
			}
			if tt.message != "" {
				w.expectSync(t, []string{"laptop/declarations"}, tt.message)
			}
			out, errOut, code := w.run(t, tt.line...)
			if code != 1 {
				t.Errorf("kit %s printed\n%s%s exit %d; want it to fail", strings.Join(tt.line, " "), out, errOut, code)
			}
			sections(t, w, tt.left)
			if got := w.readSection(t, "laptop", "homebrew casks"); got != "example-app\n" {
				t.Errorf("[homebrew casks] = %q, want the cask still declared", got)
			}
			if ran(w, "claude mcp remove -s user example") {
				t.Errorf("ran %q, want the MCP server kept, as its app is", w.fake.Calls())
			}
			if tt.fails == "login item" && ran(w, "brew uninstall --cask example-app") {
				t.Errorf("ran %q, want the app kept, as its login item is", w.fake.Calls())
			}
			if !strings.Contains(out, "held back: ") {
				t.Errorf("kit %s printed\n%s\nwant what's held back to say so", strings.Join(tt.line, " "), out)
			}
		})
	}
}

// A line declared for every Mac and for this one too is never offered, to
// be refused once the person's said Remove: kit-config doesn't read so,
// and removing is refused before anything's asked or uninstalled.
func TestATiedLineInBothFilesIsNeverOffered(t *testing.T) {
	for header, line := range map[string]string{"macos login items": "com.example.app\n", "prefs keys": "com.example.app Shown\n"} {
		t.Run(header, func(t *testing.T) {
			w := tiedWorld(t, false, map[string]string{header: line})
			w.writeSection(t, "shared", header, line)
			w.terminal = true
			_, errOut, code := w.run(t, "cask", "remove", "example-app")
			if code == 0 || !strings.Contains(errOut, "a thing goes in the shared declarations or a Mac's, not both") || len(w.asked) != 0 || ran(w, "brew uninstall --cask example-app") {
				t.Errorf("kit cask remove printed %q, exit %d, asked %q, ran %q; want it refused before anything", errOut, code, w.asked, w.fake.Calls())
			}
		})
	}
}
