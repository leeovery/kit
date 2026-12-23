package exclusion_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/backup"
	"github.com/leeovery/kit/internal/backup/arq"
	"github.com/leeovery/kit/internal/backup/timemachine"
	"github.com/leeovery/kit/internal/backup/tool"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/kind/exclusion"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

// fakeExcluder keeps paths out of a tool's backups: fixed, those in fixed;
// where they are, those in here. Keeping one out fixed needs the password;
// one in fail fails; one in refuse is refused for want of Full Disk Access.
// It notes what it's asked to do.
type fakeExcluder struct {
	fixed, here  []string
	fail, refuse string
	did          []string
}

func (f *fakeExcluder) Program() string { return "keeper" }

func (f *fakeExcluder) Excluded(_ context.Context, _ runner.Runner, here []string) ([]string, error) {
	out := slices.Clone(f.fixed)
	for _, p := range here {
		if slices.Contains(f.here, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeExcluder) Exclude(_ context.Context, _ runner.Runner, path string, fixed bool) error {
	f.did = append(f.did, map[bool]string{true: "fixed ", false: "here "}[fixed]+path)
	switch path {
	case f.fail:
		return errors.New("refused")
	case f.refuse:
		return tool.ErrNoFullDiskAccess
	}
	return nil
}

func (f *fakeExcluder) Include(_ context.Context, _ runner.Runner, path string, fixed bool) error {
	f.did = append(f.did, map[bool]string{true: "include fixed ", false: "include here "}[fixed]+path)
	return nil
}

func (f *fakeExcluder) NeedsAdmin(fixed bool) bool { return fixed }

// home is a home folder with three folders, two matching a glob.
func home(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, dir := range []string{"Library/Application Support/One/GPUCache", "Library/Application Support/Two/GPUCache", "Library/Application Support/Three/Other"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// declared are the exclusions the tests declare: a glob, and two plain
// paths.
var declared = config.List{Entries: []config.Entry{
	{Name: "~/Library/Application Support/*/GPUCache", Scope: "shared", Line: 3},
	{Name: "~/.cache", Scope: "shared", Line: 4},
	{Name: "/Applications", Scope: "shared", Line: 5},
}}

// compared are the items of x's check of declared, each its name and
// state.
func compared(t *testing.T, x *exclusion.Exclusions) []string {
	t.Helper()
	list, err := x.Expand(declared)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range kind.Compare(t.Context(), x, list).Items {
		got = append(got, it.Name+" "+it.State)
	}
	return got
}

// The exclusions go through the excluders of the tools in use: a glob is
// what matches it now, each kept out where it is, with no password, so the
// scheduled run does it; a plain path is kept out fixed, which needs the
// password, one at a time so one that fails leaves the rest.
func TestExclusions(t *testing.T) {
	h := home(t)
	one, two := h+"/Library/Application Support/One/GPUCache", h+"/Library/Application Support/Two/GPUCache"
	keeper := &fakeExcluder{fixed: []string{h + "/.cache", h + "/Movies"}, here: []string{two}, fail: "/Applications"}
	x := exclusion.New(runnertest.New(t), h, []tool.Excluder{keeper})
	want := []string{"/Applications missing", "~/Library/Application Support/One/GPUCache missing", "~/Movies extra"}
	if got := compared(t, x); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q (Two's match kept out where it is)", got, want)
	}
	missing := []string{"/Applications", "~/Library/Application Support/One/GPUCache"}
	if admin, _ := x.NeedsAdmin(t.Context(), missing); !slices.Equal(admin, []string{"/Applications"}) {
		t.Errorf("NeedsAdmin() = %q; want the plain path alone", admin)
	}
	if unattended := x.Unattended(missing); !slices.Equal(unattended, []string{"~/Library/Application Support/One/GPUCache"}) {
		t.Errorf("Unattended() = %q; want the glob's match alone", unattended)
	}
	x.SetAdmin(func(context.Context) bool { return false })
	if blocked, _ := x.Blocked(t.Context(), map[string]string{"/Applications": "/Applications", missing[1]: missing[1]}, nil); len(blocked) != 1 || blocked["/Applications"].Why == "" {
		t.Errorf("Blocked() = %+v; want the plain path held for the password alone", blocked)
	}
	if err := x.Install(t.Context(), missing); err == nil || !strings.Contains(err.Error(), "/Applications: refused") {
		t.Errorf("Install() = %v; want the one that failed named, the other done", err)
	}
	if want := []string{"here " + one, "fixed /Applications"}; !slices.Equal(keeper.did, want) {
		t.Errorf("did %q, want %q: the match where it is, then the plain path fixed", keeper.did, want)
	}
	if err := x.Remove(t.Context(), []string{"~/Movies"}); err != nil || keeper.did[len(keeper.did)-1] != "include fixed "+h+"/Movies" {
		t.Errorf("Remove() = %v, did %q", err, keeper.did)
	}
	if x.Program() != "keeper" {
		t.Errorf("Program() = %q, want the excluder's", x.Program())
	}
}

// With several excluders, a path declared is kept out only while each
// keeps it out, so each is asked to; one declared nowhere is extra while
// any keeps it out.
func TestExclusionsKeptByEach(t *testing.T) {
	h := home(t)
	first := &fakeExcluder{fixed: []string{h + "/.cache", "/Applications", "/Volumes/Old"}}
	second := &fakeExcluder{fixed: []string{h + "/.cache"}}
	x := exclusion.New(runnertest.New(t), h, []tool.Excluder{first, second})
	want := []string{"/Applications missing", "~/Library/Application Support/One/GPUCache missing", "~/Library/Application Support/Two/GPUCache missing", "/Volumes/Old extra"}
	if got := compared(t, x); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	if err := x.Install(t.Context(), []string{"/Applications"}); err != nil || !slices.Equal(first.did, []string{"fixed /Applications"}) || !slices.Equal(second.did, []string{"fixed /Applications"}) {
		t.Errorf("Install() = %v, the first did %q, the second %q; want each to keep it out", err, first.did, second.did)
	}
	first.did, second.did = nil, nil
	if err := x.Remove(t.Context(), []string{"/Volumes/Old"}); err != nil || !slices.Equal(first.did, []string{"include fixed /Volumes/Old"}) || len(second.did) != 0 {
		t.Errorf("Remove() = %v, the first did %q, the second %q; want it put back by the one keeping it out alone", err, first.did, second.did)
	}
}

// A path kept out that a glob declared matches is kit's own, its folder
// there or not: one deleted since, by a cache cleaner, is never extra, so
// reconcile never asks about it. One the glob doesn't match still is.
func TestExclusionsGlobsFolderGone(t *testing.T) {
	h := home(t)
	gone := h + "/Library/Application Support/Gone/GPUCache"
	keeper := &fakeExcluder{fixed: []string{h + "/.cache", "/Applications", gone, h + "/Library/Application Support/Gone/Other"}}
	x := exclusion.New(runnertest.New(t), h, []tool.Excluder{keeper})
	want := []string{"~/Library/Application Support/One/GPUCache missing", "~/Library/Application Support/Two/GPUCache missing", "~/Library/Application Support/Gone/Other extra"}
	if got := compared(t, x); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q: the glob's path with no folder never extra", got, want)
	}
}

// The kind runs its excluders' programs, each once, which applying waits
// for while they aren't on kit's PATH.
func TestExclusionsCommands(t *testing.T) {
	keeper, other := &fakeExcluder{}, &fakeExcluder{}
	x := exclusion.New(runnertest.New(t), home(t), []tool.Excluder{keeper, other})
	if got := kind.Commands(x); !slices.Equal(got, []string{"keeper"}) || x.Program() != "keeper" {
		t.Errorf("Commands() = %q, Program() = %q; want the excluders' program, once", got, x.Program())
	}
	if got := kind.Commands(exclusion.New(runnertest.New(t), home(t), nil)); len(got) != 0 {
		t.Errorf("Commands() with no excluder = %q, want none", got)
	}
}

// A Mac whose backup tools keep no exclusions, or that names none, can't
// keep them out: the kind's check fails, saying where the tools go.
func TestExclusionsWithNoTool(t *testing.T) {
	x := exclusion.New(runnertest.New(t), home(t), nil)
	list, err := x.Expand(declared)
	if err != nil {
		t.Fatal(err)
	}
	if res := kind.Compare(t.Context(), x, list); res.Reason == "" || !strings.Contains(res.Reason, "[backups]") {
		t.Errorf("Compare() = %+v; want it failed, naming [backups]", res)
	}
}

// The exclusions are written through tmutil whichever of the tools are
// listed: Time Machine's own, and Arq's alone by Time Machine's list, which
// Arq follows, on a Mac whose Time Machine was never set up, with no
// settings at all.
func TestExclusionsThroughTheTools(t *testing.T) {
	for _, tools := range [][]string{{timemachine.ID}, {arq.ID}, {timemachine.ID, arq.ID}} {
		t.Run(strings.Join(tools, " and "), func(t *testing.T) {
			h := home(t)
			fake := runnertest.New(t)
			x := exclusion.New(fake, h, backup.Excluders(tools))
			list, err := x.Expand(config.List{Entries: []config.Entry{{Name: "/Applications", Scope: "shared", Line: 3}}})
			if err != nil {
				t.Fatal(err)
			}
			// Time Machine never set up: it has no settings at all.
			fake.On("defaults", "export", timemachine.Prefs, "-").Exits(1).PrintsToStderr("Domain " + timemachine.Prefs + " does not exist\n")
			if items := kind.Compare(t.Context(), x, list).Items; len(items) != 1 || items[0].Name != "/Applications" || items[0].State != "missing" {
				t.Errorf("items = %+v, want /Applications missing", items)
			}
			fake.On("sudo", "-n", "tmutil", "addexclusion", "-p", "/Applications")
			if err := x.Install(t.Context(), []string{"/Applications"}); err != nil {
				t.Fatal(err)
			}
			if calls := fake.Calls(); !slices.Contains(calls, "sudo -n tmutil addexclusion -p /Applications") || len(calls) != 2 {
				t.Errorf("ran %q; want it excluded once, through Time Machine", calls)
			}
		})
	}
}

// noAccess is what tmutil prints on its standard error refusing verb for
// want of Full Disk Access, exiting 80.
func noAccess(verb string) string {
	return "tmutil: " + verb + ` requires Full Disk Access privileges.
To allow this operation, select Full Disk Access in the Privacy
tab of the Security & Privacy preference pane, and add Terminal
to the list of applications which are allowed Full Disk Access.
`
}

// refusesAll has fake's tmutil refuse every exclusion added or removed, as
// it does without Full Disk Access, through sudo or not.
func refusesAll(fake *runnertest.Fake) {
	for _, verb := range []string{"addexclusion", "removeexclusion"} {
		fake.OnMatch("tmutil", func(args []string) bool { return args[0] == verb }).Exits(80).PrintsToStderr(noAccess(verb))
		fake.OnMatch("sudo", func(args []string) bool { return slices.Contains(args, verb) }).Exits(80).PrintsToStderr(noAccess(verb))
	}
}

// tmutil refusing for want of Full Disk Access refuses every path alike: the
// first refusal ends the install, or the removal, said once, as the kind was
// told to say it, given the program; told nothing, it's held back (not
// failed), saying so.
func TestExclusionsRefusedFullDiskAccess(t *testing.T) {
	told := errors.New("told")
	for _, tt := range []struct {
		name   string
		told   bool
		remove bool
		want   string
	}{
		{"install, told", true, false, "told tmutil"},
		{"install, held back", false, false, "tmutil needs Full Disk Access"},
		{"remove, told", true, true, "told tmutil"},
		{"remove, held back", false, true, "tmutil needs Full Disk Access"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := home(t)
			fake := runnertest.New(t)
			x := exclusion.New(fake, h, backup.Excluders([]string{timemachine.ID}))
			if tt.told {
				x.SetAccess(kind.Access{Refused: func(_ context.Context, program string) error { return fmt.Errorf("%w %s", told, program) }})
			}
			list, err := x.Expand(declared)
			if err != nil {
				t.Fatal(err)
			}
			fake.On("defaults", "export", timemachine.Prefs, "-").Prints("<plist><dict><key>SkipPaths</key><array><string>/Volumes/Old</string><string>/Volumes/Older</string></array></dict></plist>")
			fake.OnMatch("tmutil", func(args []string) bool { return args[0] == "isexcluded" })
			refusesAll(fake)
			var names []string
			for _, e := range list.Entries {
				names = append(names, e.Name)
			}
			if tt.remove {
				err = x.Remove(t.Context(), []string{"/Volumes/Old", "/Volumes/Older"})
			} else {
				err = x.Install(t.Context(), names)
			}
			if err == nil || err.Error() != tt.want || errors.Is(err, told) != tt.told || engine.IsNotYet(err) == tt.told {
				t.Errorf("err = %v; want %q, once", err, tt.want)
			}
			var tried int
			for _, call := range fake.Calls() {
				if strings.Contains(call, "addexclusion") || strings.Contains(call, "removeexclusion") {
					tried++
				}
			}
			if tried != 1 {
				t.Errorf("ran %q; want tmutil asked once, the rest left", fake.Calls())
			}
		})
	}
}

// Held for want of Full Disk Access, the kind changes nothing, saying why,
// each held told, though its check still looks, finding what's missing; it
// needs no password and holds nothing for one, as access is what it waits
// for. Granted, it does both again.
func TestExclusionsHeldForFullDiskAccess(t *testing.T) {
	h := home(t)
	keeper := &fakeExcluder{fixed: []string{h + "/.cache", h + "/Movies"}}
	x := exclusion.New(runnertest.New(t), h, []tool.Excluder{keeper})
	granted, told := false, 0
	x.SetAccess(kind.Access{
		Granted: func(context.Context) bool { return granted },
		Held:    func(context.Context) error { told++; return engine.NotYet("needs Full Disk Access") },
	})
	x.SetAdmin(func(context.Context) bool { return false })
	if got := compared(t, x); !slices.Contains(got, "/Applications missing") {
		t.Errorf("items = %q; want the check to look all the same", got)
	}
	for name, err := range map[string]error{
		"Install": x.Install(t.Context(), []string{"/Applications"}),
		"Remove":  x.Remove(t.Context(), []string{"~/Movies"}),
	} {
		if !engine.IsNotYet(err) || err.Error() != "needs Full Disk Access" {
			t.Errorf("%s() = %v; want it held, saying why", name, err)
		}
	}
	if len(keeper.did) != 0 || told != 2 {
		t.Errorf("did %q, told held %d times; want nothing done, each told", keeper.did, told)
	}
	missing := map[string]string{"/Applications": "/Applications"}
	admin, _ := x.NeedsAdmin(t.Context(), []string{"/Applications"})
	blocked, _ := x.Blocked(t.Context(), missing, nil)
	if len(admin) != 0 || len(blocked) != 0 {
		t.Errorf("held, NeedsAdmin() = %q, Blocked() = %+v; want neither", admin, blocked)
	}
	granted = true
	admin, _ = x.NeedsAdmin(t.Context(), []string{"/Applications"})
	blocked, _ = x.Blocked(t.Context(), missing, nil)
	if len(admin) != 1 || len(blocked) != 1 {
		t.Errorf("granted, NeedsAdmin() = %q, Blocked() = %+v; want the password needed, and waited for", admin, blocked)
	}
}

// A refusal for want of Full Disk Access ends the install, said first, the
// failures before it kept after it.
func TestExclusionsRefusalKeepsEarlierFailures(t *testing.T) {
	h := home(t)
	keeper := &fakeExcluder{fail: "/Applications", refuse: h + "/.cache"}
	x := exclusion.New(runnertest.New(t), h, []tool.Excluder{keeper})
	if _, err := x.Expand(declared); err != nil {
		t.Fatal(err)
	}
	err := x.Install(t.Context(), []string{"/Applications", "~/.cache", "/Volumes/Later"})
	if !engine.IsNotYet(err) || !strings.HasPrefix(err.Error(), "keeper needs Full Disk Access\n") || !strings.Contains(err.Error(), "/Applications: refused") {
		t.Errorf("Install() = %q; want the refusal, then the failure before it", err)
	}
	if want := []string{"fixed /Applications", "fixed " + h + "/.cache"}; !slices.Equal(keeper.did, want) {
		t.Errorf("did %q, want %q: nothing after the refusal", keeper.did, want)
	}
}

// A glob given by name, as kit backup-exclusion add gives one before it's
// declared, stands for the folders it matches now: each kept out where it
// is, never fixed, so with no password; it's kept out while any match is,
// and removing it puts back each match kept out. One matching nothing does
// nothing, and isn't an error; one kit can't read is, naming it, though
// whether it's kept out isn't.
func TestExclusionsGlobGiven(t *testing.T) {
	const glob = "~/Library/Application Support/*/GPUCache"
	for _, tt := range []struct {
		name, glob, err string
		// kept are the apps whose match is kept out; install and remove,
		// what's done, each its verb and its match's app.
		kept, install, remove []string
		missed                bool
	}{
		{name: "none of its matches kept out", glob: glob, install: []string{"here One", "here Two"}},
		{name: "one of its matches kept out", glob: glob, kept: []string{"Two"}, install: []string{"here One", "here Two"}, remove: []string{"include here Two"}, missed: true},
		{name: "matching nothing", glob: "~/Library/Application Support/*/Nothing"},
		{name: "unreadable", glob: "~/Library/[", err: `"~/Library/[" isn't a pattern kit reads`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := home(t)
			match := func(app string) string { return h + "/Library/Application Support/" + app + "/GPUCache" }
			done := func(did []string) []string {
				var out []string
				for _, d := range did {
					i := strings.LastIndex(d, " ")
					out = append(out, d[:i+1]+match(d[i+1:]))
				}
				return out
			}
			keeper := &fakeExcluder{}
			for _, app := range tt.kept {
				keeper.here = append(keeper.here, match(app))
			}
			x := exclusion.New(runnertest.New(t), h, []tool.Excluder{keeper})
			x.SetAdmin(func(context.Context) bool { return false })
			given := []string{tt.glob}
			if admin, _ := x.NeedsAdmin(t.Context(), given); len(admin) != 0 {
				t.Errorf("NeedsAdmin() = %q; want no password for a glob", admin)
			}
			if unattended := x.Unattended(given); !slices.Equal(unattended, given) {
				t.Errorf("Unattended() = %q; want the glob kept out unattended", unattended)
			}
			if blocked, _ := x.Blocked(t.Context(), map[string]string{tt.glob: tt.glob}, nil); len(blocked) != 0 {
				t.Errorf("Blocked() = %+v; want nothing held for the password", blocked)
			}
			missed, err := x.Missed(t.Context(), given)
			if got := len(missed) == 1 && missed[0].Name == tt.glob; got != tt.missed || err != nil {
				t.Errorf("Missed() = %+v, %v; want kept out %v, and no error: Install says it", missed, err, tt.missed)
			}
			if err := x.Install(t.Context(), given); !errorSays(err, tt.err) || !slices.Equal(keeper.did, done(tt.install)) {
				t.Errorf("Install() = %v, did %q; want %q, error %q", err, keeper.did, done(tt.install), tt.err)
			}
			keeper.did = nil
			if err := x.Remove(t.Context(), given); !errorSays(err, tt.err) || !slices.Equal(keeper.did, done(tt.remove)) {
				t.Errorf("Remove() = %v, did %q; want %q, error %q", err, keeper.did, done(tt.remove), tt.err)
			}
		})
	}
}

// A glob's match is itself, though its folder's name reads as a glob, as
// Site [old] or Odd [ does: kept out where it is, checked as itself, and
// never read again as a glob, so it's neither missed nor failed. A glob
// given that kit can't read fails that name alone, the rest kept out.
func TestExclusionsMatchesNamedLikeGlobs(t *testing.T) {
	h := home(t)
	for _, app := range []string{"Site [old]", "Odd ["} {
		if err := os.MkdirAll(filepath.Join(h, "Library/Application Support", app, "GPUCache"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old, odd := h+"/Library/Application Support/Site [old]/GPUCache", h+"/Library/Application Support/Odd [/GPUCache"
	keeper := &fakeExcluder{fixed: []string{h + "/.cache", "/Applications"}, here: []string{old}}
	x := exclusion.New(runnertest.New(t), h, []tool.Excluder{keeper})
	list, err := x.Expand(declared)
	if err != nil {
		t.Fatal(err)
	}
	res := kind.Compare(t.Context(), x, list)
	var got []string
	for _, it := range res.Items {
		got = append(got, it.Name+" "+it.State)
	}
	want := []string{"~/Library/Application Support/Odd [/GPUCache missing", "~/Library/Application Support/One/GPUCache missing", "~/Library/Application Support/Two/GPUCache missing"}
	if res.Reason != "" || !slices.Equal(got, want) {
		t.Errorf("Compare() = %q, %q; want %q: Site [old]'s match kept out, Odd ['s missing", res.Reason, got, want)
	}
	names := []string{"~/Library/Application Support/Site [old]/GPUCache", "~/Library/Application Support/Odd [/GPUCache"}
	if missed, err := x.Missed(t.Context(), names); len(missed) != 0 || err != nil {
		t.Errorf("Missed() = %+v, %v; want none: each match is Installed's to list", missed, err)
	}
	err = x.Install(t.Context(), append(names, "~/Library/[", "/Volumes/Later"))
	if !errorSays(err, `"~/Library/[" isn't a pattern kit reads`) {
		t.Errorf("Install() = %v; want the glob kit can't read named", err)
	}
	if want := []string{"here " + old, "here " + odd, "fixed /Volumes/Later"}; !slices.Equal(keeper.did, want) {
		t.Errorf("did %q, want %q: each match where it is, the rest of the batch done", keeper.did, want)
	}
}

// A path kept out fixed whose name reads as a glob, as one added in Time
// Machine's settings can, is itself: removing it takes it off, through sudo,
// though as a glob it would match nothing.
func TestExclusionsRemoveAFixedPathNamedLikeAGlob(t *testing.T) {
	h := home(t)
	fake := runnertest.New(t)
	x := exclusion.New(fake, h, backup.Excluders([]string{timemachine.ID}))
	fake.On("defaults", "export", timemachine.Prefs, "-").Prints("<plist><dict><key>SkipPaths</key><array><string>/Volumes/Backup [old]</string></array></dict></plist>")
	fake.On("sudo", "-n", "tmutil", "removeexclusion", "-p", "/Volumes/Backup [old]")
	if admin, err := x.NeedsAdmin(t.Context(), []string{"/Volumes/Backup [old]"}); len(admin) != 1 || err != nil {
		t.Errorf("NeedsAdmin() = %q, %v; want the password asked for first", admin, err)
	}
	if err := x.Remove(t.Context(), []string{"/Volumes/Backup [old]"}); err != nil {
		t.Fatal(err)
	}
	if got := ran(fake); got[len(got)-1] != "sudo -n tmutil removeexclusion -p /Volumes/Backup [old]" {
		t.Errorf("ran %q; want it taken off fixed", got)
	}
}

// A plain path declared and kept out fixed, which a glob declared matches
// too, is taken off fixed, through sudo, the password asked for first: as
// the glob's match alone, its fixed exclusion would stay.
func TestExclusionsRemoveAFixedPathAGlobMatches(t *testing.T) {
	h := t.TempDir()
	plain := filepath.Join(h, "Code/a/node_modules")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := runnertest.New(t)
	x := exclusion.New(fake, h, backup.Excluders([]string{timemachine.ID}))
	if _, err := x.Expand(config.List{Entries: []config.Entry{
		{Name: "~/Code/*/node_modules", Scope: "shared", Line: 3},
		{Name: "~/Code/a/node_modules", Scope: "shared", Line: 4},
	}}); err != nil {
		t.Fatal(err)
	}
	fake.On("defaults", "export", timemachine.Prefs, "-").Prints("<plist><dict><key>SkipPaths</key><array><string>" + plain + "</string></array></dict></plist>")
	fake.On("sudo", "-n", "tmutil", "removeexclusion", "-p", plain)
	name := []string{"~/Code/a/node_modules"}
	if admin, err := x.NeedsAdmin(t.Context(), name); !slices.Equal(admin, name) || err != nil {
		t.Errorf("NeedsAdmin() = %q, %v; want the password asked for first", admin, err)
	}
	if err := x.Remove(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if got := ran(fake); got[len(got)-1] != "sudo -n tmutil removeexclusion -p "+plain {
		t.Errorf("ran %q; want it taken off fixed", got)
	}
}

// errorSays reports whether err is nil, for want "", or says want.
func errorSays(err error, want string) bool {
	if want == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), want)
}

// Through Time Machine, a glob given by name is kept out where each match
// is, with no sudo; removing it takes off the mark of each match kept out,
// read back with tmutil isexcluded for those matches.
func TestExclusionsGlobGivenThroughTimeMachine(t *testing.T) {
	h := home(t)
	one, two := h+"/Library/Application Support/One/GPUCache", h+"/Library/Application Support/Two/GPUCache"
	fake := runnertest.New(t)
	x := exclusion.New(fake, h, backup.Excluders([]string{timemachine.ID}))
	glob := []string{"~/Library/Application Support/*/GPUCache"}
	fake.On("tmutil", "addexclusion", one)
	fake.On("tmutil", "addexclusion", two)
	if err := x.Install(t.Context(), glob); err != nil {
		t.Fatal(err)
	}
	if got, want := ran(fake), []string{"tmutil addexclusion " + one, "tmutil addexclusion " + two}; !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q: each match where it is, no sudo", got, want)
	}
	fake.On("defaults", "export", timemachine.Prefs, "-").Prints("<plist><dict><key>SkipPaths</key><array/></dict></plist>")
	fake.On("tmutil", "isexcluded", one, two).Prints("[Excluded]  " + one + "\n[Included]  " + two + "\n")
	fake.On("tmutil", "removeexclusion", one)
	if err := x.Remove(t.Context(), glob); err != nil {
		t.Fatal(err)
	}
	if got := ran(fake); got[len(got)-1] != "tmutil removeexclusion "+one || slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "sudo") }) {
		t.Errorf("ran %q; want the match kept out put back where it is, no sudo", got)
	}
}

// A folder a glob matches through a symlink is kept out by the name matched,
// though tmutil answers with where it really is: neither missing nor, there,
// extra, whether the glob matches it there too or not.
func TestExclusionsGlobThroughASymlink(t *testing.T) {
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"Code/one/worktrees", "Code/group/two/worktrees"} {
		if err := os.MkdirAll(filepath.Join(h, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"one-old": "one", "two-old": "group/two"} {
		if err := os.Symlink(filepath.Join(h, "Code", to), filepath.Join(h, "Code", link)); err != nil {
			t.Fatal(err)
		}
	}
	one, two := h+"/Code/one/worktrees", h+"/Code/group/two/worktrees"
	matches := []string{h + "/Code/one-old/worktrees", one, h + "/Code/two-old/worktrees"}
	for _, c := range []struct {
		name string
		two  string
		want []string
	}{
		{"kept out", "[Excluded]", nil},
		{"not kept out", "[Included]", []string{"~/Code/two-old/worktrees missing"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := runnertest.New(t)
			fake.On("defaults", "export", timemachine.Prefs, "-").Prints("<plist><dict><key>SkipPaths</key><array/></dict></plist>")
			fake.On("tmutil", append([]string{"isexcluded"}, matches...)...).Prints("[Excluded]  " + one + "\n[Excluded]  " + one + "\n" + c.two + "  " + two + "\n")
			x := exclusion.New(fake, h, backup.Excluders([]string{timemachine.ID}))
			list, err := x.Expand(config.List{Entries: []config.Entry{{Name: "~/Code/*/worktrees", Scope: "shared", Line: 3}}})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, it := range kind.Compare(t.Context(), x, list).Items {
				got = append(got, it.Name+" "+it.State)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("items = %q, want %q", got, c.want)
			}
		})
	}
}

// ran are the commands fake ran, each its name and arguments, unquoted.
func ran(fake *runnertest.Fake) []string {
	var out []string
	for _, c := range fake.Commands() {
		out = append(out, strings.Join(append([]string{c.Name}, c.Args...), " "))
	}
	return out
}
