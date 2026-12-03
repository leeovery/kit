package prefs_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/prefs"
)

// A [prefs files] line is a path, spaces and all, then --restart and a
// process, if any; one that doesn't read so is refused, saying where and
// why.
func TestParseFile(t *testing.T) {
	sidebar := "~/Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.FavoriteItems.sfl4"
	for _, c := range []struct {
		name, path, value string
		want              prefs.File
		err               string
	}{
		{name: "a path and a process", path: sidebar, value: "--restart Finder", want: prefs.File{Path: sidebar, Restart: "Finder"}},
		{name: "no process", path: "~/.config/tool", want: prefs.File{Path: "~/.config/tool"}},
		{name: "--restart with no process", path: sidebar, value: "--restart", err: "--restart needs a process's name after it, as in --restart Dock"},
		{name: "--restart twice", path: sidebar, value: "--restart Finder --restart Dock", err: "--restart is there twice: a line restarts one process"},
		{name: "an option kit doesn't know", path: sidebar, value: "--quit Finder", err: `"--quit" isn't one of [prefs files]'s options: --restart`},
		{name: "a word after the process", path: sidebar, value: "--restart Finder Dock", err: `"Dock" isn't one of [prefs files]'s options: --restart`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := prefs.ParseFile(config.Entry{Name: c.path, Value: c.value, Scope: "shared", Line: 7})
			if c.err != "" {
				if err == nil || !strings.HasPrefix(err.Error(), "shared/declarations:7: ") || !strings.Contains(err.Error(), c.err) {
					t.Errorf("ParseFile() = %+v, %v; want it refused at shared/declarations:7, saying %q", got, err, c.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("ParseFile() = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

// A settings file put back restarts the process its [prefs files] line
// names, once it's in place: a line naming the file, a folder holding it,
// or a glob matching either, from ~ or from /, with a slash at its end or
// not. A line naming none, a file the same already, and a dry run restart
// nothing.
func TestARestoredFileRestartsItsLinesProcess(t *testing.T) {
	sidebar := ".config/sharedfilelist/Favorite Items.sfl4"
	for _, c := range []struct {
		name    string
		line    prefs.File
		inHome  bool
		live    string
		dryRun  bool
		restart bool
	}{
		{name: "the file's line", line: prefs.File{Path: "~/" + sidebar, Restart: "Finder"}, restart: true},
		{name: "a folder's line", line: prefs.File{Path: "~/.config/sharedfilelist", Restart: "Finder"}, restart: true},
		{name: "a folder's line from /, ending in a slash", line: prefs.File{Path: "/.config/sharedfilelist/", Restart: "Finder"}, inHome: true, restart: true},
		{name: "the file's line from /", line: prefs.File{Path: "/" + sidebar, Restart: "Finder"}, inHome: true, restart: true},
		{name: "a glob's line", line: prefs.File{Path: "~/.config/*", Restart: "Finder"}, restart: true},
		{name: "a line naming no process", line: prefs.File{Path: "~/" + sidebar}},
		{name: "another file's line", line: prefs.File{Path: "~/.config/sharedfilelist/Other.sfl4", Restart: "Finder"}},
		{name: "the file as stored already", line: prefs.File{Path: "~/" + sidebar, Restart: "Finder"}, live: "the saved sidebar"},
		{name: "a dry run", line: prefs.File{Path: "~/" + sidebar, Restart: "Finder"}, dryRun: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, prefs.Lists{})
			if c.inHome {
				c.line.Path = w.home + c.line.Path
			}
			w.p.Lists.Files = []prefs.File{c.line}
			w.write(t, filepath.Join(w.clone, "laptop", "files", sidebar), "the saved sidebar")
			if c.live != "" {
				w.write(t, filepath.Join(w.home, sidebar), c.live)
			}
			w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")
			var inPlace bool
			w.fake.On("killall", "Finder").Does(func() { inPlace = w.read(t, filepath.Join(w.home, sidebar)) == "the saved sidebar" })

			if _, err := w.p.Restore(t.Context(), prefs.RestoreOptions{DryRun: c.dryRun}); err != nil {
				t.Fatal(err)
			}
			if n := w.count("killall"); n != map[bool]int{true: 1}[c.restart] {
				t.Errorf("ran killall %d times; want %t", n, c.restart)
			}
			if c.restart && !inPlace {
				t.Error("Finder restarted before its file was in place")
			}
		})
	}
}

// A process a [prefs keys] line and [prefs files] lines all name restarts
// once a restore, after its keys and its files are both back.
func TestARestoreRestartsEachProcessOnce(t *testing.T) {
	w := newWorld(t, prefs.Lists{Keys: []prefs.Keys{dock}, Files: []prefs.File{{Path: "~/.config/dock", Restart: "Dock"}}})
	w.keysStore(t, "laptop")
	for _, name := range []string{"a.json", "b.json"} {
		w.write(t, filepath.Join(w.clone, "laptop", "files", ".config", "dock", name), "saved")
	}
	w.exports(t, "com.apple.dock", map[string]any{"persistent-apps": []any{}})
	var keys map[string]any
	w.importsWhole(t, "com.apple.dock", &keys)
	var filesBack bool
	w.fake.On("killall", "Dock").Does(func() { filesBack = w.read(t, filepath.Join(w.home, ".config", "dock", "b.json")) == "saved" })
	w.fake.On("git", "-C", w.clone, "rev-parse", "HEAD").Prints("abc123\n")

	report, err := w.p.Restore(t.Context(), prefs.RestoreOptions{})
	if err != nil || report.Files != 2 || !slices.Equal(report.Restored, []string{"com.apple.dock"}) {
		t.Fatalf("Restore() = %+v, %v; want the Dock's keys and both files back", report, err)
	}
	calls := w.fake.Calls()
	imported, killed := slices.Index(calls, "defaults import com.apple.dock -"), slices.Index(calls, "killall Dock")
	if n := w.count("killall Dock"); n != 1 || imported < 0 || killed < imported || !filesBack {
		t.Errorf("calls %q: want the Dock restarted once, after its keys and files were back", calls)
	}
}
