package kind_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/event"
	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/runner/runnertest"
)

// fakeKind is a kind whose installed things and other names a test gives,
// noting what it's asked to install and remove.
type fakeKind struct {
	installed  []kind.Installed
	err        error
	aliases    map[string]string
	resolveErr error
	resolved   [][]string
	installs   [][]string
	// envs are the variables set for each install, as its context sets
	// them.
	envs       [][]string
	removes    [][]string
	installErr error
}

func (f *fakeKind) Install(ctx context.Context, names []string) error {
	f.installs = append(f.installs, names)
	f.envs = append(f.envs, runner.SecretEnv(ctx))
	return f.installErr
}

func (f *fakeKind) Remove(_ context.Context, names []string) error {
	f.removes = append(f.removes, names)
	return nil
}

// blockingKind is a fakeKind that says some names can't be installed now.
type blockingKind struct {
	*fakeKind
	reasons map[string]kind.Block
	asked   map[string]string
}

var _ kind.Blocker = (*blockingKind)(nil)

func (b *blockingKind) Blocked(_ context.Context, missing map[string]string, _ []kind.Installed) (map[string]kind.Block, error) {
	b.asked = missing
	return b.reasons, nil
}

func (*fakeKind) Name() string    { return "brew" }
func (*fakeKind) Program() string { return "brew" }

func (f *fakeKind) Installed(context.Context) ([]kind.Installed, error) {
	return f.installed, f.err
}

func (f *fakeKind) Resolve(_ context.Context, names []string) (map[string]string, error) {
	f.resolved = append(f.resolved, names)
	if f.resolveErr != nil {
		return nil, f.resolveErr
	}
	out := map[string]string{}
	for _, n := range names {
		if full, ok := f.aliases[n]; ok {
			out[n] = full
		}
	}
	return out, nil
}

// commandedKind is a fakeKind whose check and install run no command.
type commandedKind struct{ *fakeKind }

func (commandedKind) Commands() []string { return nil }

// A kind's commands are its program, unless it says otherwise.
func TestCommands(t *testing.T) {
	if got := kind.Commands(&fakeKind{}); !slices.Equal(got, []string{"brew"}) {
		t.Errorf("Commands() = %q, want its program, brew", got)
	}
	if got := kind.Commands(commandedKind{&fakeKind{}}); len(got) > 0 {
		t.Errorf("Commands() = %q, want none, as it says", got)
	}
}

func declared(names ...string) config.List {
	l := config.List{Kind: "brew"}
	for _, n := range names {
		l.Entries = append(l.Entries, config.Entry{Name: n, File: "brew"})
	}
	return l
}

func TestCompare(t *testing.T) {
	k := &fakeKind{
		installed: []kind.Installed{
			{Name: "jq", Explicit: true},
			{Name: "oniguruma", Needed: true},
			{Name: "python@3.14", Explicit: true},
			{Name: "owner/tap/tool", Explicit: true},
			{Name: "ffmpeg", Explicit: true},
			{Name: "zstd", Explicit: true, Needed: true},
			{Name: "node@20"},
			{Name: "lame", Explicit: false, Needed: true},
		},
		aliases: map[string]string{"python": "python@3.14", "ripgrep": "ripgrep", "homebrew/core/jq": "jq"},
	}

	got := kind.Compare(context.Background(), k, declared("jq", "python", "owner/tap/tool", "ripgrep", "typo-name"))
	want := check.Result{
		State:   check.Attention,
		Summary: "5 declared, 3 installed",
		Counts:  map[string]int{"declared": 5, "installed": 3, "missing": 2, "extra": 1, "unused_dependencies": 1},
		Items: []check.Item{
			{ID: "brew:ripgrep", Name: "ripgrep", State: kind.Missing, Action: kind.Install},
			{ID: "brew:typo-name", Name: "typo-name", State: kind.Missing, Detail: "unknown"},
			{ID: "brew:ffmpeg", Name: "ffmpeg", State: kind.Extra},
			{ID: "brew:node@20", Name: "node@20", State: kind.UnusedDependency},
		},
	}
	if got.State != want.State || got.Summary != want.Summary || !maps.Equal(got.Counts, want.Counts) || !slices.Equal(got.Items, want.Items) {
		t.Errorf("Compare() = %+v\nwant %+v", got, want)
	}
	if want := [][]string{{"python", "ripgrep", "typo-name"}}; !slices.EqualFunc(k.resolved, want, slices.Equal) {
		t.Errorf("resolved %q, want only the names that matched nothing, at once", k.resolved)
	}
}

func TestCompareAllWell(t *testing.T) {
	k := &fakeKind{installed: []kind.Installed{{Name: "jq", Explicit: true}, {Name: "oniguruma", Needed: true}}}
	got := kind.Compare(context.Background(), k, declared("jq"))
	if got.State != check.OK || got.Summary != "1 declared, all installed" || len(got.Items) != 0 || k.resolved != nil {
		t.Errorf("Compare() = %+v, resolving %q; want ok, nothing resolved", got, k.resolved)
	}
	got = kind.Compare(context.Background(), &fakeKind{}, declared())
	if got.State != check.OK || got.Summary != "none declared" {
		t.Errorf("Compare() of nothing = %+v, want ok, none declared", got)
	}
}

func TestCompareFails(t *testing.T) {
	got := kind.Compare(context.Background(), &fakeKind{err: errors.New("brew leaves exited 1")}, declared("jq"))
	if got.State != check.Failed || got.Reason != "brew leaves exited 1" {
		t.Errorf("Compare() = %+v, want it failed with the error", got)
	}
	got = kind.Compare(context.Background(), &fakeKind{resolveErr: errors.New("brew info: context canceled")}, declared("jq"))
	if got.State != check.Failed || got.Reason != "brew info: context canceled" {
		t.Errorf("Compare() = %+v, want it failed with resolve's error", got)
	}
	script := &runner.ExitError{Command: "osascript -l JavaScript -e 'function run() {\n  return 1;\n}'", Code: 1, Stderr: "execution error: Error: AppleEvent timed out. (-1712)"}
	got = kind.Compare(context.Background(), &fakeKind{err: script}, declared("jq"))
	if got.State != check.Failed || got.Reason != "execution error: Error: AppleEvent timed out. (-1712)" {
		t.Errorf("Compare() = %+v, want it failed saying what the command said, not the command", got)
	}
}

// A kind macOS hasn't let look at what's installed needs the person at the
// Mac: the step says so, its one item what isn't allowed and where to allow
// it, and nothing applying would do.
func TestCompareNotAllowed(t *testing.T) {
	no := &kind.NotAllowed{What: "macOS hasn't let the terminal control System Events", Where: "System Settings › Privacy & Security › Automation"}
	got := kind.Compare(context.Background(), &fakeKind{err: fmt.Errorf("read: %w", no)}, declared("jq"))
	want := check.Item{ID: "brew:allowed", Name: no.What, State: check.NotAllowed, Detail: no.Where}
	if got.State != check.Attention || got.Summary != "needs your permission" || len(got.Items) != 1 || got.Items[0] != want || got.Actions() {
		t.Errorf("Compare() = %+v, want it needing you, its item %+v", got, want)
	}
	if it, ok := got.Refused(); !ok || it != want {
		t.Errorf("Refused() = %+v, %v; want its item", it, ok)
	}
}

func TestStep(t *testing.T) {
	s := kind.Step(&fakeKind{installed: []kind.Installed{{Name: "jq", Explicit: true}}}, declared("jq"), "homebrew")
	if s.Name != "brew" || !slices.Equal(s.Needs, []string{"homebrew"}) {
		t.Errorf("Step() = %+v, want the kind's name, needing homebrew", s)
	}
	if got := s.Check(context.Background()); got.State != check.OK {
		t.Errorf("its check = %+v, want ok", got)
	}
}

// linkingKind is a fakeKind whose install fails having installed some of
// what it was given: the rest stay missing.
type linkingKind struct {
	*fakeKind
	takes []string
}

// knowing is a fakeKind that knows names, each by itself.
func knowing(names ...string) *fakeKind {
	f := &fakeKind{aliases: map[string]string{}}
	for _, n := range names {
		f.aliases[n] = n
	}
	return f
}

func (l *linkingKind) Install(ctx context.Context, names []string) error {
	for _, name := range names {
		if slices.Contains(l.takes, name) {
			l.installed = append(l.installed, kind.Installed{Name: name, Explicit: true})
		}
	}
	return errors.Join(l.fakeKind.Install(ctx, names), errors.New("brew install exited 1"))
}

func TestStepFailingInstallThatInstalledAll(t *testing.T) {
	// As Homebrew does for a formula it installs but can't link.
	k := &linkingKind{fakeKind: knowing("php"), takes: []string{"php"}}
	s := kind.Step(k, declared("php"))
	if err := s.Apply(context.Background(), s.Check(context.Background())); err != nil || len(k.installs) != 1 {
		t.Errorf("Apply() = %v, installs %q; want php installed, and nil", err, k.installs)
	}
}

// lookingKind is a linkingKind noting, each time it's asked what's
// installed, whether its commands' output would be shown.
type lookingKind struct {
	*linkingKind
	shown []bool
}

func (l *lookingKind) Installed(ctx context.Context) ([]kind.Installed, error) {
	l.shown = append(l.shown, event.Changing(ctx))
	return l.linkingKind.Installed(ctx)
}

// Looking at what's left after an install fails is a check: what it runs
// isn't shown as the install's output.
func TestStepFailingInstallLooksAgainUnseen(t *testing.T) {
	k := &lookingKind{linkingKind: &linkingKind{fakeKind: knowing("jq")}}
	s := kind.Step(k, declared("jq"))
	if err := s.Apply(event.WithChanging(t.Context()), s.Check(t.Context())); err == nil {
		t.Fatal("Apply() = nil, want the install's failure")
	}
	if want := []bool{false, false}; !slices.Equal(k.shown, want) {
		t.Errorf("asked what's installed with output shown %v, want %v: the check, then the look after the failure, neither shown", k.shown, want)
	}
}

func TestStepFailingInstallSaysWhatsLeft(t *testing.T) {
	k := &linkingKind{fakeKind: knowing("jq", "xpdf"), takes: []string{"jq"}}
	s := kind.Step(k, declared("jq", "xpdf"))
	err := s.Apply(context.Background(), s.Check(context.Background()))
	if err == nil || !strings.HasPrefix(err.Error(), "couldn't install xpdf: ") {
		t.Errorf("Apply() = %v, want it to name xpdf alone", err)
	}
	k = &linkingKind{fakeKind: knowing("a", "b", "c", "d")}
	s = kind.Step(k, declared("a", "b", "c", "d"))
	if err := s.Apply(context.Background(), s.Check(context.Background())); err == nil || !strings.HasPrefix(err.Error(), "couldn't install 4 of 4: ") {
		t.Errorf("Apply() = %v, want them counted", err)
	}
}

// A kind's install failing says what each command that failed said, never
// the command: the one install that failed, or each of several, as the
// lines others wait for install apart from the rest.
func TestStepFailingInstallSaysWhatItSaid(t *testing.T) {
	k := knowing("jq", "op")
	k.installErr = &runner.ExitError{Command: "brew install --formula jq op", Code: 1, Stderr: "Error: it broke"}
	s := kind.Step(k, declared("jq"))
	if got := engine.Reason(s.Apply(t.Context(), s.Check(t.Context()))); got != "couldn't install jq: Error: it broke" {
		t.Errorf("one install failing, the reason is %q; want what it said, not the command", got)
	}
	s = kind.Placed(k, declared("jq", "op"), func(context.Context) kind.Placing { return kind.Placing{First: []string{"op"}} })
	if got := engine.Reason(s.Apply(t.Context(), s.Check(t.Context()))); got != "couldn't install op: Error: it broke; couldn't install jq: Error: it broke" {
		t.Errorf("two installs failing, the reason is %q; want what each said, not the commands", got)
	}
}

// A thing blocked is missing, saying why, with nothing to do about it, and
// marked as still to come when its block says it is.
func TestCompareAsksABlockerWhatCantBeInstalled(t *testing.T) {
	k := &blockingKind{
		fakeKind: &fakeKind{aliases: map[string]string{"php": "php", "zoom": "zoom", "tool": "tool"}},
		reasons: map[string]kind.Block{
			"php":  {Why: "another tap's owner/tap/php is installed under that name"},
			"tool": {Why: "its app isn't installed", Later: true},
		},
	}
	got := kind.Compare(context.Background(), k, declared("php", "tool", "zoom"))
	want := []check.Item{
		{ID: "brew:php", Name: "php", State: kind.Missing, Detail: "another tap's owner/tap/php is installed under that name"},
		{ID: "brew:tool", Name: "tool", State: kind.Missing, Detail: "its app isn't installed", Later: true},
		{ID: "brew:zoom", Name: "zoom", State: kind.Missing, Action: kind.Install},
	}
	if !slices.Equal(got.Items, want) {
		t.Errorf("items = %+v\nwant %+v", got.Items, want)
	}
	if fmt.Sprint(k.asked) != fmt.Sprint(map[string]string{"php": "php", "tool": "tool", "zoom": "zoom"}) {
		t.Errorf("the blocker was asked of %v, want the missing names, by full name", k.asked)
	}
}

func TestStepAppliesByInstallingWhatsMissing(t *testing.T) {
	k := &blockingKind{
		fakeKind: &fakeKind{
			installed: []kind.Installed{{Name: "jq", Explicit: true}, {Name: "ffmpeg", Explicit: true}},
			aliases:   map[string]string{"ripgrep": "ripgrep", "php": "php", "go": "go"},
		},
		reasons: map[string]kind.Block{"php": {Why: "held"}},
	}
	s := kind.Step(k, declared("jq", "ripgrep", "php", "go", "typo"))
	if err := s.Apply(context.Background(), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if want := [][]string{{"go", "ripgrep"}}; !slices.EqualFunc(k.installs, want, slices.Equal) {
		t.Errorf("installed %q, want what's missing and can be, leaving the blocked and the unknown", k.installs)
	}
	if k.removes != nil {
		t.Errorf("removed %q, want nothing: applying never removes", k.removes)
	}
}

// countingKind is a fakeKind whose install prints lines, each "done" line
// saying a thing is installed.
type countingKind struct {
	*fakeKind
	prints []string
}

func (c *countingKind) Install(ctx context.Context, names []string) error {
	if lines := kind.Lines(ctx); lines != nil {
		for _, l := range c.prints {
			lines(l)
		}
	}
	return c.fakeKind.Install(ctx, names)
}

func (*countingKind) Done(line string, _ []string) (string, bool) {
	return strings.CutPrefix(line, "done ")
}

// saying is a context that keeps what a step says it's doing.
func saying(said *[]event.Doing) context.Context {
	return event.WithSaying(context.Background(), func(d event.Doing) { *said = append(*said, d) })
}

// A kind that tells, in its install's lines, which thing is installed has
// its step count them: from the start, and as each is done, it says it's
// installing the next not yet done, and how many of those it's installing
// are. A line saying nothing, a thing it wasn't asked to install, as a
// dependency, and a thing said twice, count nothing.
func TestStepCountsWhatsInstalled(t *testing.T) {
	k := &countingKind{
		fakeKind: knowing("a", "b", "c"),
		prints:   []string{"==> Fetching downloads", "done b", "done libdep", "done a", "done a", "done c"},
	}
	var said []event.Doing
	s := kind.Step(k, declared("a", "b", "c"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := []event.Doing{
		{Says: "installing a", Done: 0, Of: 3},
		{Says: "installing a", Done: 1, Of: 3},
		{Says: "installing c", Done: 2, Of: 3},
		{Says: "installing", Done: 3, Of: 3},
	}
	if !slices.Equal(said, want) {
		t.Errorf("the step said %+v, want %+v", said, want)
	}
}

// quietKind is a countingKind whose install, having printed its lines,
// prints nothing for a while, then one line more.
type quietKind struct {
	*countingKind
	quiet time.Duration
}

func (q *quietKind) Install(ctx context.Context, names []string) error {
	err := q.countingKind.Install(ctx, names)
	time.Sleep(q.quiet)
	kind.Lines(ctx)("done b")
	return err
}

// An install that prints nothing for a while is noted quiet: the run's log
// told once, as something to look at, naming its last line; the step saying
// since when, till a line comes.
func TestAQuietInstallIsNoted(t *testing.T) {
	defer kind.SetQuiet(20*time.Millisecond, 2*time.Millisecond)()
	k := &quietKind{countingKind: &countingKind{fakeKind: knowing("a", "b"), prints: []string{"done a", "Cloning into tap"}}, quiet: 100 * time.Millisecond}
	var said []event.Doing
	var logged []event.Logged
	var mu sync.Mutex
	ctx := event.WithSaying(context.Background(), func(d event.Doing) { mu.Lock(); said = append(said, d); mu.Unlock() })
	ctx = event.WithLogging(ctx, func(l event.Logged) { mu.Lock(); logged = append(logged, l); mu.Unlock() })
	s := kind.Step(k, declared("a", "b"))
	if err := s.Apply(ctx, s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	var alerts []string
	for _, l := range logged {
		if l.Alert {
			alerts = append(alerts, l.Line)
		}
	}
	if len(alerts) != 1 || !strings.Contains(alerts[0], " has said nothing since ") || !strings.HasSuffix(alerts[0], "; its last line: Cloning into tap") {
		t.Errorf("alerts = %q, want one, naming the last line", alerts)
	}
	var quiet, after bool
	for _, d := range said {
		quiet = quiet || strings.HasPrefix(d.Says, "installing b · nothing since ")
		after = quiet && d.Says == "installing" && d.Done == 2
	}
	if !quiet || !after {
		t.Errorf("the step said %+v, want it quiet since a time, then done", said)
	}
}

// shortKind is a countingKind whose things are shown by the part of their
// names after a slash.
type shortKind struct{ *countingKind }

func (*shortKind) Short(name string) string { return name[strings.LastIndex(name, "/")+1:] }

// Each thing a kind's install says is done is told to the run's log as it's
// done, once the step's said what's next, so a screen drawn as the log's
// told is never a line behind it: by the part of its name it's
// shown by, for a kind that's Shortened, else by its name. A thing it
// wasn't asked to install, as a dependency, and a thing said twice, are
// told nothing of.
func TestStepTellsTheLogOfEachThingInstalled(t *testing.T) {
	prints := []string{"done tap/b", "done libdep", "done a", "done a"}
	for _, tt := range []struct {
		name string
		kind kind.Kind
		b    string
	}{
		{"by its name", &countingKind{fakeKind: knowing("a", "tap/b"), prints: prints}, "tap/b"},
		{"shortened", &shortKind{&countingKind{fakeKind: knowing("a", "tap/b"), prints: prints}}, "b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var told []event.Event
			ctx := event.WithSaying(context.Background(), func(d event.Doing) { told = append(told, d) })
			ctx = event.WithLogging(ctx, func(l event.Logged) { told = append(told, l) })
			s := kind.Step(tt.kind, declared("a", "tap/b"))
			if err := s.Apply(ctx, s.Check(context.Background())); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			want := []event.Event{
				event.Doing{Says: "installing a", Of: 2},
				event.Doing{Says: "installing a", Done: 1, Of: 2},
				event.Logged{Line: "Installed " + tt.b},
				event.Doing{Says: "installing", Done: 2, Of: 2},
				event.Logged{Line: "Installed a"},
			}
			if !slices.Equal(told, want) {
				t.Errorf("the step told %+v\nwant %+v", told, want)
			}
		})
	}
}

// What a kind's install says it's installing names the thing as the run's
// log does: by the part of its name it's shown by, for a kind that's
// Shortened, as Homebrew's from a tap are by their names in the tap, else
// by its name.
func TestStepSaysWhatsInstallingAsTheLogShowsIt(t *testing.T) {
	prints := []string{"done tap/b", "done z"}
	for _, tt := range []struct {
		name string
		kind kind.Kind
		b    string
	}{
		{"by its name", &countingKind{fakeKind: knowing("tap/b", "z"), prints: prints}, "tap/b"},
		{"shortened", &shortKind{&countingKind{fakeKind: knowing("tap/b", "z"), prints: prints}}, "b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var said []string
			ctx := event.WithSaying(context.Background(), func(d event.Doing) { said = append(said, d.Says) })
			s := kind.Step(tt.kind, declared("tap/b", "z"))
			if err := s.Apply(ctx, s.Check(context.Background())); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if len(said) == 0 || said[0] != "installing "+tt.b {
				t.Errorf("the step said %q; want it to start installing %s", said, tt.b)
			}
		})
	}
}

// announcingKind is a countingKind whose install says which thing it's
// installing, each "installing" line naming it.
type announcingKind struct{ *countingKind }

func (*announcingKind) Installing(line string, names []string) (string, bool) {
	name, ok := strings.CutPrefix(line, "installing ")
	return name, ok && slices.Contains(names, name)
}

// A kind that says which thing it's installing has its step name that one,
// in whatever order it takes them, not the next not yet done in the order
// asked for; till it says, and once that one's done, it names none. A
// thing it wasn't asked to install, as a dependency, and one said again,
// change nothing.
func TestStepNamesWhatTheInstallSaysItsInstalling(t *testing.T) {
	k := &announcingKind{&countingKind{
		fakeKind: knowing("a", "b", "c"),
		prints:   []string{"installing c", "installing libdep", "installing c", "done c", "installing a", "done a", "installing b", "done b"},
	}}
	var said []event.Doing
	s := kind.Step(k, declared("a", "b", "c"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := []event.Doing{
		{Says: "installing", Of: 3},
		{Says: "installing c", Of: 3}, {Says: "installing", Done: 1, Of: 3},
		{Says: "installing a", Done: 1, Of: 3}, {Says: "installing", Done: 2, Of: 3},
		{Says: "installing b", Done: 2, Of: 3}, {Says: "installing", Done: 3, Of: 3},
	}
	if !slices.Equal(said, want) {
		t.Errorf("the step said %+v\nwant %+v", said, want)
	}
}

// A kind that can't tell has its step say nothing as it installs, and its
// install has no lines to give.
func TestStepWithoutCountingSaysNothing(t *testing.T) {
	var lines func(string)
	k := &linesKind{fakeKind: knowing("a"), lines: &lines}
	var said []event.Doing
	s := kind.Step(k, declared("a"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil || said != nil || lines != nil {
		t.Errorf("Apply() = %v, said %+v, lines given: %v; want nothing said, no lines", err, said, lines != nil)
	}
}

// linesKind is a fakeKind that keeps where its install's lines would go.
type linesKind struct {
	*fakeKind
	lines *func(string)
}

func (l *linesKind) Install(ctx context.Context, names []string) error {
	*l.lines = kind.Lines(ctx)
	return l.fakeKind.Install(ctx, names)
}

func TestStepAppliesNothingWhenNothingsMissing(t *testing.T) {
	k := &fakeKind{installed: []kind.Installed{{Name: "jq", Explicit: true}, {Name: "ffmpeg", Explicit: true}}}
	s := kind.Step(k, declared("jq"))
	if err := s.Apply(context.Background(), s.Check(context.Background())); err != nil || k.installs != nil {
		t.Errorf("Apply() = %v, installing %q; want nothing done", err, k.installs)
	}
}

// While a kind's program isn't installed, there's nothing to find: fine with
// nothing declared, deferred with something.
func TestCompareWithoutTheProgram(t *testing.T) {
	k := &fakeKind{err: fmt.Errorf("brew: %w on kit's PATH", runner.ErrNotFound)}
	got := kind.Compare(t.Context(), k, declared())
	if got.State != check.OK || got.Summary != "none declared; brew isn't installed" {
		t.Errorf("Compare() with nothing declared = %+v, want ok", got)
	}
	got = kind.Compare(t.Context(), k, declared("jq"))
	if got.State != check.Deferred || got.Reason != "needs brew, which isn't installed" || len(got.Items) != 0 {
		t.Errorf("Compare() with jq declared = %+v, want it deferred", got)
	}
	k.err = errors.New("brew list exited 1")
	if got := kind.Compare(t.Context(), k, declared()); got.State != check.Failed {
		t.Errorf("Compare() when listing fails = %+v, want it failed", got)
	}
}

// adoptingKind is a fakeKind that finds things installed by hand it could
// take over, counting how often it's asked.
type adoptingKind struct {
	*fakeKind
	byHand kind.HandFound
	err    error
	asked  int
}

func (a *adoptingKind) InstalledByHand(context.Context) (kind.HandFound, error) {
	a.asked++
	return a.byHand, a.err
}

// What a kind could take over, installed by hand, is drift of its own,
// saying what it's on the Mac as, the app it is its App, with nothing
// applying would do, the look said to have gone well, with every app it
// saw installed by hand: but not
// what's declared, on or off, by any name it goes by, nor what's installed,
// whose id it would share, which Compare alone says nothing of. It's
// looked for once a check.
func TestDriftFindsWhatsInstalledByHand(t *testing.T) {
	k := &adoptingKind{
		fakeKind: &fakeKind{installed: []kind.Installed{{Name: "jq", Explicit: true}, {Name: "ffmpeg", Explicit: true}}, aliases: map[string]string{"old-editor": "editor"}},
		byHand: kind.HandFound{
			Things: map[string]kind.HandInstalled{
				"spaceman": {As: "Spaceman.app", App: "dev.example.Spaceman"}, "editor": {As: "Editor.app"}, "zoom": {As: "zoom.us.app", App: "us.zoom.xos"},
				"off": {As: "Off.app"}, "jq": {As: "jq.app"}, "ffmpeg": {As: "ffmpeg.app"},
			},
			Apps: []string{"dev.example.Spaceman", "us.zoom.xos", "com.example.kubius"},
		},
	}
	list := declared("jq", "old-editor", "off")
	list.Entries[2].Off = true
	got := kind.Drift(t.Context(), k, list)
	want := []check.Item{
		{ID: "brew:old-editor", Name: "old-editor", State: kind.Missing, Action: kind.Install},
		{ID: "brew:ffmpeg", Name: "ffmpeg", State: kind.Extra},
		{ID: "brew:spaceman", Name: "spaceman", State: kind.ByHand, Detail: "installed by hand as Spaceman.app", App: "dev.example.Spaceman"},
		{ID: "brew:zoom", Name: "zoom", State: kind.ByHand, Detail: "installed by hand as zoom.us.app", App: "us.zoom.xos"},
	}
	if got.State != check.Attention || got.Counts["by_hand"] != 2 || got.HandLook == nil || got.HandLook.Unseen != "" || !slices.Equal(got.HandLook.Apps, k.byHand.Apps) || !slices.Equal(got.Items, want) {
		t.Errorf("Drift() = %+v\nwant items %+v", got, want)
	}
	if k.asked != 1 {
		t.Errorf("asked %d times what's installed by hand, want once", k.asked)
	}
	if got := kind.Compare(t.Context(), k, list); slices.ContainsFunc(got.Items, func(it check.Item) bool { return it.State == kind.ByHand }) || k.asked != 1 {
		t.Errorf("Compare() = %+v, asking %d times; want nothing of what's installed by hand", got, k.asked)
	}
	k.byHand = kind.HandFound{}
	if got := kind.Drift(t.Context(), k, declared("jq")); len(got.Items) != 1 || got.Counts["by_hand"] != 0 || got.HandLook == nil {
		t.Errorf("Drift() with nothing by hand = %+v, want ffmpeg alone, the look made", got)
	}
}

// When what's installed by hand can't be told, there's none, the kind's
// check standing as Compare has it, its HandLook, and the run's log, saying
// why; nor is it asked when the kind couldn't look at what's installed,
// nor is a look said to be made.
func TestDriftWhenWhatsByHandCantBeTold(t *testing.T) {
	k := &adoptingKind{fakeKind: &fakeKind{installed: []kind.Installed{{Name: "jq", Explicit: true}}}, err: errors.New("no catalogue of casks in Homebrew's cache")}
	var logged []string
	ctx := event.WithLogging(t.Context(), func(l event.Logged) { logged = append(logged, l.Line) })
	got := kind.Drift(ctx, k, declared("jq"))
	want := "kit can't tell which apps are installed by hand: no catalogue of casks in Homebrew's cache"
	if got.State != check.OK || len(got.Items) != 0 || got.HandLook == nil || got.HandLook.Unseen != want || got.Summary != "1 declared, all installed" {
		t.Errorf("Drift() = %+v, want ok as Compare has it, nothing by hand, the look unseen", got)
	}
	if !slices.Equal(logged, []string{want}) {
		t.Errorf("logged %q, want %q", logged, want)
	}
	k.asked = 0
	for _, failing := range []*fakeKind{
		{err: errors.New("brew list exited 1")},
		{err: fmt.Errorf("brew: %w on kit's PATH", runner.ErrNotFound)},
		{err: &kind.NotAllowed{What: "macOS hasn't let kit look", Where: "System Settings"}},
	} {
		k.fakeKind = failing
		if got := kind.Drift(t.Context(), k, declared()); got.HandLook != nil {
			t.Errorf("Drift() = %+v, want no look said to be made", got)
		}
	}
	if k.asked != 0 {
		t.Errorf("asked %d times what's installed by hand, want never once listing failed", k.asked)
	}
}

// Taken goes by every name a thing declared or installed goes by, as Drift
// does, a thing declared off as much as one on, and says which are off;
// by the names declared alone while the kind's program isn't here; and
// fails when what's installed couldn't be looked at.
func TestTaken(t *testing.T) {
	k := &fakeKind{
		installed: []kind.Installed{{Name: "jq", Explicit: true}, {Name: "zoom", Explicit: true}},
		aliases:   map[string]string{"homebrew/cask/editor": "editor", "homebrew/cask/firefox": "firefox", "old-zoom": "zoom"},
	}
	list := declared("homebrew/cask/editor", "homebrew/cask/firefox", "old-zoom")
	list.Entries[1].Off, list.Entries[2].Off = true, true
	taken, err := kind.Taken(t.Context(), k, list)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		taken, off bool
	}{
		{"editor", true, false}, {"homebrew/cask/editor", true, false}, {"jq", true, false},
		{"firefox", true, true}, {"homebrew/cask/firefox", true, true}, {"zoom", true, true}, {"tally", false, false},
	} {
		if taken.Taken(tt.name) != tt.taken || taken.Off(tt.name) != tt.off {
			t.Errorf("%s: taken %v, off %v; want %v, %v", tt.name, taken.Taken(tt.name), taken.Off(tt.name), tt.taken, tt.off)
		}
	}
	if got := kind.Compare(t.Context(), k, list); slices.ContainsFunc(got.Items, func(it check.Item) bool { return it.Name == "zoom" }) {
		t.Errorf("Compare() = %+v, want zoom, declared off by its old name, not extra", got.Items)
	}
	k = &fakeKind{err: fmt.Errorf("brew: %w on kit's PATH", runner.ErrNotFound)}
	off := declared("tally", "spaceman")
	off.Entries[1].Off = true
	if taken, err := kind.Taken(t.Context(), k, off); err != nil || !taken.Taken("tally") || taken.Off("tally") || !taken.Off("spaceman") || taken.Taken("editor") {
		t.Errorf("without its program, Taken = %v; want the names declared alone", err)
	}
	k = &fakeKind{err: errors.New("brew list exited 1")}
	if _, err := kind.Taken(t.Context(), k, declared()); err == nil || !strings.Contains(err.Error(), "brew list exited 1") {
		t.Errorf("listing failing, Taken's error = %v, want why", err)
	}
}

// A kind's step finds what it could take over, installed by hand, looking
// afresh at each check till applying begins, then going by the look made
// before: installing what's declared changes nothing of it.
func TestAKindsStepFindsWhatsInstalledByHand(t *testing.T) {
	k := &adoptingKind{fakeKind: &fakeKind{}, byHand: kind.HandFound{Things: map[string]kind.HandInstalled{"editor": {As: "Editor.app"}}}}
	s := kind.Step(k, declared())
	for range 2 {
		if got := s.Check(t.Context()); got.State != check.Attention || len(got.Items) != 1 || got.Items[0].State != kind.ByHand {
			t.Errorf("its check = %+v, want the editor installed by hand", got)
		}
	}
	if err := s.Apply(t.Context(), s.Check(t.Context())); err != nil {
		t.Fatal(err)
	}
	if got := s.Check(t.Context()); len(got.Items) != 1 || got.Items[0].State != kind.ByHand || k.asked != 3 {
		t.Errorf("its check after applying = %+v, asking %d times; want the editor still, asked 3 times, never after applying began", got, k.asked)
	}
}

// differingKind is a fakeKind whose things can be installed otherwise than
// declared.
type differingKind struct {
	*fakeKind
	differs map[string]string
	asked   []string
}

func (d *differingKind) Differs(_ context.Context, names []string) (map[string]string, error) {
	d.asked = names
	out := map[string]string{}
	for _, n := range names {
		if why, ok := d.differs[n]; ok {
			out[n] = why
		}
	}
	return out, nil
}

// A thing installed otherwise than declared is changed, to install again; a
// thing declared off is neither missing nor extra.
func TestCompareChangedAndOff(t *testing.T) {
	k := &differingKind{
		fakeKind: &fakeKind{installed: []kind.Installed{{Name: "refero", Explicit: true}, {Name: "sentry", Explicit: true}, {Name: "paper", Explicit: true}}},
		differs:  map[string]string{"refero": "its headers differ"},
	}
	list := declared("refero", "sentry", "paper", "remarkable")
	list.Entries[2].Off = true
	list.Entries[3].Off = true
	got := kind.Compare(t.Context(), k, list)
	want := []check.Item{{ID: "brew:refero", Name: "refero", State: kind.Changed, Detail: "its headers differ", Action: kind.Install}}
	if got.State != check.Attention || got.Summary != "2 declared, all installed; 1 changed; 2 off" || !slices.Equal(got.Items, want) {
		t.Errorf("Compare() = %+v\nwant items %+v", got, want)
	}
	if !slices.Equal(k.asked, []string{"refero", "sentry"}) {
		t.Errorf("asked how %q differ, want the two declared on and installed", k.asked)
	}
	if got.Counts["changed"] != 1 || got.Counts["off"] != 2 {
		t.Errorf("counts = %v", got.Counts)
	}
}

// heldWorld is a kind knowing jq, fetcher and helper, none installed, the
// last two declared in a section holding them back for TOKEN, which ready
// says is in place or not; and that section, its variable's value as kit's
// secrets hold it.
func heldWorld(ready bool) (*fakeKind, config.List, []kind.Held) {
	k := knowing("jq", "owner/private/fetcher", "owner/private/helper")
	list := declared("jq")
	for _, name := range []string{"owner/private/fetcher", "owner/private/helper"} {
		list.Entries = append(list.Entries, config.Entry{Name: name, File: "brew", Hold: "--secret TOKEN"})
	}
	token := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: func(context.Context) bool { return ready }}
	held := []kind.Held{{Hold: "--secret TOKEN", Waits: []engine.Wait{token}, Env: func() ([]string, error) { return []string{"TOKEN=plain-words-value"}, nil }}}
	return k, list, held
}

// A section of lines held back is installed apart, after the rest, as one
// install with its variable set, which the rest's isn't.
func TestHeldLinesInstallApart(t *testing.T) {
	k, list, held := heldWorld(true)
	s := kind.Placed(k, list, func(context.Context) kind.Placing { return kind.Placing{Held: held} })
	if err := s.Apply(t.Context(), s.Check(t.Context())); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"jq"}, {"owner/private/fetcher", "owner/private/helper"}}; !slices.EqualFunc(k.installs, want, slices.Equal) {
		t.Errorf("installed %q, want jq, then the section held back, in one go", k.installs)
	}
	if len(k.envs) != 2 || k.envs[0] != nil || !slices.Equal(k.envs[1], []string{"TOKEN=plain-words-value"}) {
		t.Error("the variable wasn't set for the held section's install alone")
	}
}

// Lines held back for what never comes aren't installed: they stay
// missing, saying what isn't there, with nothing to do about them, once
// applying's tried; the rest install.
func TestHeldLinesWaitingForWhatNeverComes(t *testing.T) {
	k, list, held := heldWorld(false)
	s := kind.Placed(k, list, func(context.Context) kind.Placing { return kind.Placing{Held: held} })
	found := s.Check(t.Context())
	if got := found.Items; len(got) != 3 || got[0].Action != kind.Install || got[2].Action != kind.Install {
		t.Fatalf("before applying, items = %+v: want each to install", got)
	}
	if err := s.Apply(t.Context(), found); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"jq"}}; !slices.EqualFunc(k.installs, want, slices.Equal) {
		t.Errorf("installed %q, want jq alone", k.installs)
	}
	k.installed = []kind.Installed{{Name: "jq", Explicit: true}}
	got := s.Check(t.Context())
	want := []check.Item{
		{ID: "brew:owner/private/fetcher", Name: "owner/private/fetcher", State: kind.Missing, Detail: "needs TOKEN, which isn't there yet"},
		{ID: "brew:owner/private/helper", Name: "owner/private/helper", State: kind.Missing, Detail: "needs TOKEN, which isn't there yet"},
	}
	if !slices.Equal(got.Items, want) {
		t.Errorf("after applying, items = %+v\nwant %+v", got.Items, want)
	}
}

// Lines held back after a step that fails aren't installed, as the step
// they come after is how they come to work: they stay missing, saying
// which failed, with nothing to do about them, the rest installing. After
// one that needs attention, or stands ok, they install.
func TestHeldLinesAfterAStepThatFails(t *testing.T) {
	const hold = "--after restore"
	for _, tt := range []struct {
		restore  check.State
		installs [][]string
		detail   string
	}{
		{check.Failed, [][]string{{"jq"}}, "waits for Data restore, which failed"},
		{check.Attention, [][]string{{"jq"}, {"owner/private/fetcher"}}, ""},
		{check.OK, [][]string{{"jq"}, {"owner/private/fetcher"}}, ""},
	} {
		t.Run(string(tt.restore), func(t *testing.T) {
			k := knowing("jq", "owner/private/fetcher")
			list := declared("jq")
			list.Entries = append(list.Entries, config.Entry{Name: "owner/private/fetcher", File: "brew", Hold: hold})
			after := engine.Wait{Step: "restore"}
			s := kind.Placed(k, list, func(context.Context) kind.Placing {
				return kind.Placing{Held: []kind.Held{{Hold: hold, Waits: []engine.Wait{after}}}}
			})
			s.Later = []engine.Wait{after}
			report := applied(t.Context(), t, event.NewFanout(), engine.Options{}, s, engine.Step{Name: "restore", Title: "Data restore", Check: func(context.Context) check.Result {
				return check.Result{State: tt.restore, Reason: "the disk's gone"}
			}})
			if !slices.EqualFunc(k.installs, tt.installs, slices.Equal) {
				t.Errorf("installed %q, want %q", k.installs, tt.installs)
			}
			items := report.Results["brew"].Items
			i := slices.IndexFunc(items, func(it check.Item) bool { return it.Name == "owner/private/fetcher" })
			if i < 0 || items[i].Detail != tt.detail || tt.detail != "" && items[i].Action != "" {
				t.Errorf("after applying, items = %+v; want fetcher missing, saying %q", items, tt.detail)
			}
		})
	}
}

// echoingKind is a fakeKind whose install with a secret set fails, saying
// the secret's value, as a program might.
type echoingKind struct{ *fakeKind }

func (e echoingKind) Install(ctx context.Context, names []string) error {
	_ = e.fakeKind.Install(ctx, names)
	if values := runner.SecretValues(ctx); len(values) > 0 {
		return errors.New("fetch failed with " + values[0])
	}
	return nil
}

// An install with a secret set that fails says so without its value.
func TestAHeldInstallFailingHidesItsSecret(t *testing.T) {
	k, list, held := heldWorld(true)
	s := kind.Placed(echoingKind{k}, list, func(context.Context) kind.Placing { return kind.Placing{Held: held} })
	err := s.Apply(t.Context(), s.Check(t.Context()))
	if err == nil || err.Error() != "couldn't install owner/private/fetcher, owner/private/helper: fetch failed with [redacted]" {
		t.Errorf("Apply() = %v, want the held install's failure, its secret hidden", err)
	}
}

// fetchingKind is a countingKind whose install downloads first, a
// "fetched" line for each download, and says "begin" as it begins
// installing.
// fetchingKind is a countingKind whose install downloads first: its
// command starts once it's done what it does first, saying so, if anything.
type fetchingKind struct {
	*countingKind
	first string
}

func (f *fetchingKind) Install(ctx context.Context, names []string) error {
	if f.first != "" {
		kind.Saying(ctx, f.first)()
	}
	kind.Starting(ctx)
	return f.countingKind.Install(ctx, names)
}

func (*fetchingKind) Fetched(line string, _ []string) (string, bool) {
	return strings.CutPrefix(line, "fetched ")
}

func (*fetchingKind) Begun(line string) bool { return line == "begin" }

// half is how far a kind's install that downloads first has got through
// one of its halves, done of of: downloading, then installing.
func half(done, of int) float64 { return float64(done) / float64(of) / 2 }

// A kind whose install downloads first has its step say it's downloading,
// from when its command starts, counting those it's installing as each is
// downloaded, and, once the install proper's begun, installing, counting
// them done, moving through each half the way. A dependency's download, and
// one said twice, count nothing.
func TestStepSaysItsDownloading(t *testing.T) {
	k := &fetchingKind{countingKind: &countingKind{
		fakeKind: knowing("a", "b"),
		prints:   []string{"fetched b", "fetched libdep", "fetched b", "fetched a", "begin", "fetched a", "done a", "done b"},
	}}
	var said []event.Doing
	s := kind.Step(k, declared("a", "b"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := []event.Doing{
		{Says: "downloading", Of: 2},
		{Says: "downloading", Done: 1, Of: 2, Far: half(1, 2)},
		{Says: "downloading", Done: 2, Of: 2, Far: half(2, 2)},
		{Says: "installing a", Of: 2, Far: 0.5},
		{Says: "installing b", Done: 1, Of: 2, Far: 0.5 + half(1, 2)},
		{Says: "installing", Done: 2, Of: 2, Far: 0.5 + half(2, 2)},
	}
	if !slices.Equal(said, want) {
		t.Errorf("the step said %+v\nwant %+v", said, want)
	}
}

// A kind whose install downloads first says nothing of downloading before
// its command starts: what it does first, or waits for, as Homebrew's
// update, then downloading once its command starts.
func TestStepSaysDownloadingOnceItsCommandStarts(t *testing.T) {
	k := &fetchingKind{countingKind: &countingKind{fakeKind: knowing("a"), prints: []string{"fetched a", "done a"}}, first: "waiting for Homebrew's update"}
	var said []event.Doing
	s := kind.Step(k, declared("a"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := []event.Doing{
		{Says: "waiting for Homebrew's update"},
		{Says: "downloading", Of: 1},
		{Says: "downloading", Done: 1, Of: 1, Far: half(1, 1)},
		{Says: "installing", Done: 1, Of: 1, Far: 0.5 + half(1, 1)},
	}
	if !slices.Equal(said, want) {
		t.Errorf("the step said %+v\nwant %+v", said, want)
	}
	said = nil
	kind.Saying(saying(&said), "updating Homebrew")()
	kind.Starting(saying(&said))
	if said != nil {
		t.Errorf("outside an install, Saying and Starting said %+v, want nothing", said)
	}
}

// A thing said installed ends the downloading, though nothing said the
// install had begun, counting as far as its download and its install.
func TestStepInstallingWithoutABeginning(t *testing.T) {
	k := &fetchingKind{countingKind: &countingKind{fakeKind: knowing("a", "b"), prints: []string{"done a"}}}
	var said []event.Doing
	s := kind.Step(k, declared("a", "b"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if want := []event.Doing{{Says: "downloading", Of: 2}, {Says: "installing b", Done: 1, Of: 2, Far: half(2, 2)}}; !slices.Equal(said, want) {
		t.Errorf("the step said %+v, want %+v", said, want)
	}
}

// waitingKind is a countingKind whose install waits its turn behind
// another's step before it runs.
type waitingKind struct{ *countingKind }

func (w *waitingKind) Install(ctx context.Context, names []string) error {
	resume := kind.Waiting(ctx, "Homebrew formulae")
	resume()
	return w.countingKind.Install(ctx, names)
}

// An install waiting its turn says so, by the title of the step it waits
// for, then how it's going once it's its turn; one nothing counts says
// nothing.
func TestAnInstallWaitingItsTurn(t *testing.T) {
	k := &waitingKind{&countingKind{fakeKind: knowing("a"), prints: []string{"done a"}}}
	var said []event.Doing
	s := kind.Step(k, declared("a"))
	if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := []event.Doing{{Says: "installing a", Of: 1}, {Says: "waiting for Homebrew formulae"}, {Says: "installing a", Of: 1}, {Says: "installing", Done: 1, Of: 1}}
	if !slices.Equal(said, want) {
		t.Errorf("the step said %+v\nwant %+v", said, want)
	}
	said = nil
	kind.Waiting(saying(&said), "Homebrew formulae")()
	if said != nil {
		t.Errorf("waiting outside an install said %+v, want nothing", said)
	}
}

// A command that counts nothing, watched, says what it's doing; printing
// nothing for a while, the run's log is told once, naming its last line,
// and the step says since when, till it prints again; the lines still
// reach what read them before.
func TestAWatchedCommandGoingQuietIsNoted(t *testing.T) {
	defer kind.SetQuiet(20*time.Millisecond, 2*time.Millisecond)()
	var said []string
	var logged []event.Logged
	var mu sync.Mutex
	ctx := event.WithSaying(context.Background(), func(d event.Doing) { mu.Lock(); said = append(said, d.Says); mu.Unlock() })
	ctx = event.WithLogging(ctx, func(l event.Logged) { mu.Lock(); logged = append(logged, l); mu.Unlock() })
	var read []string
	cmd, stop := kind.Watch(ctx, "uninstalling", runner.Command{Name: "brew", Lines: func(l string) { read = append(read, l) }})
	cmd.Lines("==> Uninstalling Cask zoom")
	time.Sleep(100 * time.Millisecond)
	cmd.Lines("==> Removing files")
	stop()
	mu.Lock()
	defer mu.Unlock()
	if len(logged) != 1 || !logged[0].Alert || !strings.HasPrefix(logged[0].Line, "brew has said nothing since ") || !strings.HasSuffix(logged[0].Line, "; its last line: ==> Uninstalling Cask zoom") {
		t.Errorf("logged %+v, want one alert naming the last line", logged)
	}
	if len(said) != 3 || said[0] != "uninstalling" || !strings.HasPrefix(said[1], "uninstalling · nothing since ") || said[2] != "uninstalling" {
		t.Errorf("the step said %q, want what it's doing, quiet since a time, then what it's doing again", said)
	}
	if len(read) != 2 {
		t.Errorf("what read the lines before read %q", read)
	}
}

// slowTurnKind is a countingKind whose install waits its turn behind
// another's step for a while before it runs.
type slowTurnKind struct {
	*countingKind
	wait time.Duration
}

func (w *slowTurnKind) Install(ctx context.Context, names []string) error {
	resume := kind.Waiting(ctx, "Homebrew formulae")
	time.Sleep(w.wait)
	resume()
	return w.countingKind.Install(ctx, names)
}

// An install waiting its turn is never quiet, however long it waits: the
// run's log isn't told, and the step says only what it waits for.
func TestAnInstallWaitingIsntQuiet(t *testing.T) {
	defer kind.SetQuiet(20*time.Millisecond, 2*time.Millisecond)()
	k := &slowTurnKind{countingKind: &countingKind{fakeKind: knowing("a"), prints: []string{"done a"}}, wait: 100 * time.Millisecond}
	var said []event.Doing
	var logged []event.Logged
	var mu sync.Mutex
	ctx := event.WithSaying(context.Background(), func(d event.Doing) { mu.Lock(); said = append(said, d); mu.Unlock() })
	ctx = event.WithLogging(ctx, func(l event.Logged) { mu.Lock(); logged = append(logged, l); mu.Unlock() })
	s := kind.Step(k, declared("a"))
	if err := s.Apply(ctx, s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, l := range logged {
		if l.Alert {
			t.Errorf("waiting, the log was told %q", l.Line)
		}
	}
	for _, d := range said {
		if strings.Contains(d.Says, "nothing since") {
			t.Errorf("waiting, the step said %q", d.Says)
		}
	}
}

// The lines a step waits for install first, on their own, as one command,
// then the rest; one installed already is left be, and one held back keeps
// to its section.
func TestWhatsWaitedForInstallsFirst(t *testing.T) {
	k, list, held := heldWorld(true)
	list.Entries = append(list.Entries, config.Entry{Name: "mise", File: "brew"}, config.Entry{Name: "zoxide", File: "brew"})
	k.aliases["mise"], k.aliases["zoxide"], k.aliases["fzf"] = "mise", "zoxide", "fzf"
	k.installed = []kind.Installed{{Name: "fzf", Explicit: true}}
	list.Entries = append(list.Entries, config.Entry{Name: "fzf", File: "brew"})
	placing := kind.Placing{First: []string{"zoxide", "mise", "fzf", "owner/private/helper"}, Held: held}
	s := kind.Placed(k, list, func(context.Context) kind.Placing { return placing })
	if err := s.Apply(t.Context(), s.Check(t.Context())); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"mise", "zoxide"}, {"jq"}, {"owner/private/fetcher", "owner/private/helper"}}
	if !slices.EqualFunc(k.installs, want, slices.Equal) {
		t.Errorf("installed %q, want %q: what's waited for first, as the check lists it, then the rest, then the section held back", k.installs, want)
	}
}

// adminKind is a fakeKind whose things named needing need an
// administrator's password to install.
type adminKind struct {
	*fakeKind
	needing []string
}

func (a *adminKind) NeedsAdmin(_ context.Context, names []string) ([]string, error) {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !slices.Contains(a.needing, name) }), nil
}

func (*adminKind) SetAdmin(func(context.Context) bool) {}

// password is a kind.Password: given, whether it's given; answered,
// whether it has been; asked is what was in each time it was waited for.
type password struct {
	given, answered bool
	installs        *[][]string
	asked           [][][]string
}

func (p *password) Held() bool { return p.answered && p.given }

func (p *password) Wait(context.Context) bool {
	if p.installs != nil {
		p.asked = append(p.asked, slices.Clone(*p.installs))
	}
	p.answered = true
	return p.given
}

func (p *password) Forgotten(ctx context.Context) bool { return p.Wait(ctx) }

// While kit asks for an administrator's password as the run goes on, what
// needs it goes in once it's answered, last, each as it would have gone in,
// what's waited for first, a section held back with its variable; the rest
// go in meanwhile. Refused, what needs it isn't installed. Held already,
// or not asked for, nothing waits.
func TestWhatNeedsThePasswordWaitsForIt(t *testing.T) {
	for _, given := range []bool{true, false} {
		k, list, sections := heldWorld(true)
		list.Entries = append(list.Entries, config.Entry{Name: "zoom", File: "brew"}, config.Entry{Name: "arq", File: "brew"})
		k.aliases["zoom"], k.aliases["arq"] = "zoom", "arq"
		ak := &adminKind{fakeKind: k, needing: []string{"zoom", "arq", "owner/private/helper"}}
		pw := &password{given: given, installs: &k.installs}
		placing := kind.Placing{First: []string{"arq", "jq"}, Held: sections, Admin: pw}
		s := kind.Placed(ak, list, func(context.Context) kind.Placing { return placing })
		if err := s.Apply(t.Context(), s.Check(t.Context())); err != nil {
			t.Fatal(err)
		}
		before := [][]string{{"jq"}, {"owner/private/fetcher"}}
		if len(pw.asked) != 1 || !slices.EqualFunc(pw.asked[0], before, slices.Equal) {
			t.Errorf("given %v: when the answer was waited for, %q were in; want %q", given, pw.asked, before)
		}
		want := before
		if given {
			want = append(want, []string{"arq"}, []string{"zoom"}, []string{"owner/private/helper"})
		}
		if !slices.EqualFunc(k.installs, want, slices.Equal) {
			t.Errorf("given %v: installed %q, want %q", given, k.installs, want)
		}
		if given && !slices.Equal(k.envs[4], []string{"TOKEN=plain-words-value"}) {
			t.Errorf("the held section's line needing the password installed with %q, want its variable", k.envs[4])
		}
	}
	for name, placing := range map[string]kind.Placing{
		"not asked for": {},
		"held already":  {Admin: &password{given: true, answered: true}},
	} {
		k, list, _ := heldWorld(true)
		ak := &adminKind{fakeKind: k, needing: []string{"jq"}}
		s := kind.Placed(ak, list, func(context.Context) kind.Placing { return placing })
		if err := s.Apply(t.Context(), s.Check(t.Context())); err != nil || !slices.EqualFunc(k.installs, [][]string{{"jq", "owner/private/fetcher", "owner/private/helper"}}, slices.Equal) {
			t.Errorf("%s, installed %q, %v; want everything as one", name, k.installs, err)
		}
	}
}

// awaitingKind is a countingKind whose install, of each thing, says it's
// done; things named needing need the password, and wait for it again
// (AwaitAdmin), noting whether it's held, and aren't installed without it.
type awaitingKind struct {
	*countingKind
	needing []string
	held    []bool
}

func (a *awaitingKind) Install(ctx context.Context, names []string) error {
	if slices.ContainsFunc(names, func(name string) bool { return slices.Contains(a.needing, name) }) {
		held := kind.AwaitAdmin(ctx)
		if a.held = append(a.held, held); !held {
			return nil
		}
	}
	for _, name := range names {
		kind.Lines(ctx)("done " + name)
	}
	return a.fakeKind.Install(ctx, names)
}

// answers is a kind.Password not held, answered each time it's waited for
// as the next of answers.
type answers []bool

func (*answers) Held() bool { return false }

func (a *answers) Wait(context.Context) bool {
	next := (*a)[0]
	*a = (*a)[1:]
	return next
}

func (a *answers) Forgotten(ctx context.Context) bool { return a.Wait(ctx) }

func (a *awaitingKind) NeedsAdmin(_ context.Context, names []string) ([]string, error) {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !slices.Contains(a.needing, name) }), nil
}

func (*awaitingKind) SetAdmin(func(context.Context) bool) {}

// An install can wait for the password again, as kit asks for it again: as
// its placing's password says, or, kit not asking as the run goes on, at
// once. And what goes in once the password's given is counted with the
// rest: one count across the step's installs.
func TestAnInstallWaitsForThePasswordAgain(t *testing.T) {
	for _, tt := range []struct {
		name  string
		admin kind.Password
		held  []bool
	}{
		{"given", &answers{true, true}, []bool{true}},
		{"given, then forgotten and refused", &answers{true, false}, []bool{false}},
		{"not asked for", nil, []bool{true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k := &awaitingKind{countingKind: &countingKind{fakeKind: knowing("a", "b")}, needing: []string{"b"}}
			var said []event.Doing
			s := kind.Placed(k, declared("a", "b"), func(context.Context) kind.Placing { return kind.Placing{Admin: tt.admin} })
			if err := s.Apply(saying(&said), s.Check(context.Background())); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(k.held, tt.held) {
				t.Errorf("each install found the password held %v, want %v", k.held, tt.held)
			}
			for _, d := range said {
				if d.Of != 2 {
					t.Errorf("the step said %+v, want each count of both", said)
					break
				}
			}
		})
	}
}

// awayKind is a countingKind whose install, having printed its lines, waits
// for something that says so itself (kind.Away) for a while, then prints
// one line more.
type awayKind struct {
	*countingKind
	away time.Duration
}

func (a *awayKind) Install(ctx context.Context, names []string) error {
	err := a.countingKind.Install(ctx, names)
	back := kind.Away(ctx)
	event.Say(ctx, event.Doing{Says: "waiting for Sign in"})
	time.Sleep(a.away)
	back()
	kind.Lines(ctx)("done b")
	return err
}

// slowPassword is a kind.Password not held, given after a while.
type slowPassword struct{ after time.Duration }

func (slowPassword) Held() bool { return false }

func (p slowPassword) Wait(context.Context) bool {
	time.Sleep(p.after)
	return true
}

func (p slowPassword) Forgotten(ctx context.Context) bool { return p.Wait(ctx) }

// adminWaitingKind is a countingKind whose install waits for the password
// (AwaitAdmin), then says each thing's done.
type adminWaitingKind struct{ *countingKind }

func (a adminWaitingKind) Install(ctx context.Context, names []string) error {
	kind.AwaitAdmin(ctx)
	for _, name := range names {
		kind.Lines(ctx)("done " + name)
	}
	return a.fakeKind.Install(ctx, names)
}

// An install waiting for the password isn't noted quiet meanwhile, however
// long the answer takes.
func TestAnInstallWaitingForThePasswordIsntQuiet(t *testing.T) {
	defer kind.SetQuiet(20*time.Millisecond, 2*time.Millisecond)()
	k := adminWaitingKind{&countingKind{fakeKind: knowing("a")}}
	var alerts []string
	var mu sync.Mutex
	ctx := event.WithLogging(context.Background(), func(l event.Logged) {
		mu.Lock()
		defer mu.Unlock()
		if l.Alert {
			alerts = append(alerts, l.Line)
		}
	})
	s := kind.Placed(k, declared("a"), func(context.Context) kind.Placing {
		return kind.Placing{Admin: slowPassword{after: 100 * time.Millisecond}}
	})
	if err := s.Apply(ctx, s.Check(context.Background())); err != nil {
		t.Fatal(err)
	}
	if len(alerts) > 0 {
		t.Errorf("alerts %q, want none while it waited for the password", alerts)
	}
}

// An install waiting for something that says so itself isn't noted quiet
// meanwhile, however long it waits; back, it says how it's going again.
func TestAnInstallAwayIsntQuiet(t *testing.T) {
	defer kind.SetQuiet(20*time.Millisecond, 2*time.Millisecond)()
	k := &awayKind{countingKind: &countingKind{fakeKind: knowing("a", "b"), prints: []string{"done a"}}, away: 100 * time.Millisecond}
	var said []event.Doing
	var alerts []string
	var mu sync.Mutex
	ctx := event.WithSaying(context.Background(), func(d event.Doing) { mu.Lock(); said = append(said, d); mu.Unlock() })
	ctx = event.WithLogging(ctx, func(l event.Logged) {
		mu.Lock()
		defer mu.Unlock()
		if l.Alert {
			alerts = append(alerts, l.Line)
		}
	})
	s := kind.Step(k, declared("a", "b"))
	if err := s.Apply(ctx, s.Check(context.Background())); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	waiting := slices.IndexFunc(said, func(d event.Doing) bool { return d.Says == "waiting for Sign in" })
	if len(alerts) > 0 || waiting < 0 || waiting+1 >= len(said) || said[waiting+1] != (event.Doing{Says: "installing b", Done: 1, Of: 2}) {
		t.Errorf("alerts %q, the step said %+v; want none, waiting, then how the install's going", alerts, said)
	}
}

// installLog is what kinds taking turns installed, in the order they did,
// each as kind:names.
type installLog struct {
	mu       sync.Mutex
	installs []string
}

func (l *installLog) add(name string, names []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.installs = append(l.installs, name+":"+strings.Join(names, ","))
}

func (l *installLog) has(install string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Contains(l.installs, install)
}

// await waits till install is in the log, or a while.
func (l *installLog) await(install string) {
	for deadline := time.Now().Add(3 * time.Second); !l.has(install) && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

func (l *installLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.installs)
}

// turnKind is a fakeKind named name whose installs go in log, each once
// what its after says it waits for is in log, or a while.
type turnKind struct {
	*fakeKind
	name  string
	log   *installLog
	after map[string]string
}

func (k *turnKind) Name() string { return k.name }

func (k *turnKind) Install(ctx context.Context, names []string) error {
	if after, ok := k.after[strings.Join(names, ",")]; ok {
		k.log.await(after)
	}
	k.log.add(k.name, names)
	return k.fakeKind.Install(ctx, names)
}

// watcher is a sink that closes heard once step says says.
type watcher struct {
	step, says string
	heard      chan struct{}
	once       sync.Once
}

func (w *watcher) Emit(e event.Event) {
	if d, ok := e.(event.Doing); ok && d.Step == w.step && d.Says == w.says {
		w.once.Do(func() { close(w.heard) })
	}
}

// sharingWorld is two kinds that take turns: brew, missing jq, behind the
// thing cask installs first, app, which ready says is in, and cask,
// missing app and zoom, whose first check is as checking says, given
// whether brew is waiting, or its own, once checking says nothing. cask
// installs zoom once brew's installed jq, or a while. Each is titled as a
// run titles it, which is how brew's wait names cask's.
func sharingWorld(log *installLog, ready func(context.Context) bool, checking func(waiting <-chan struct{}) check.Result) (brew, cask engine.Step, w *watcher) {
	w = &watcher{step: "brew", says: "waiting for Homebrew casks", heard: make(chan struct{})}
	brewKind := &turnKind{fakeKind: knowing("jq"), name: "brew", log: log}
	brewing := kind.Placing{Behind: []engine.Wait{{Step: "cask", Thing: "app", Ready: ready}}}
	brew = kind.Placed(brewKind, declared("jq"), func(context.Context) kind.Placing { return brewing })
	caskKind := &turnKind{fakeKind: knowing("app", "zoom"), name: "cask", log: log, after: map[string]string{"zoom": "brew:jq"}}
	casking := kind.Placing{First: []string{"app"}}
	cask = kind.Placed(caskKind, declared("app", "zoom"), func(context.Context) kind.Placing { return casking })
	brew.Title, cask.Title = "Homebrew formulae", "Homebrew casks"
	compare := cask.Check
	var first sync.Once
	cask.Check = func(ctx context.Context) check.Result {
		var res check.Result
		first.Do(func() { res = checking(w.heard) })
		if res.State != "" {
			return res
		}
		return compare(ctx)
	}
	return brew, cask, w
}

// applied applies steps in ctx, failing the test should the run not
// finish in a few seconds, as when a wait is never told what it waits for
// came: the engine looks again by itself only every 30 seconds.
func applied(ctx context.Context, t *testing.T, sink event.Sink, opts engine.Options, steps ...engine.Step) engine.Report {
	t.Helper()
	p, err := engine.New(steps...)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan engine.Report)
	go func() {
		report, _ := p.Apply(ctx, sink, opts)
		done <- report
	}()
	select {
	case report := <-done:
		return report
	case <-time.After(5 * time.Second):
		t.Fatal("the run never finished")
		return engine.Report{}
	}
}

// A kind taking turns with another installs the rest of its lines once
// the other's first are in, though it's ready first: the thing another
// step waits for isn't held up behind them. It says what it waits for,
// and looks again as soon as the other's install ends, not once the
// other's step has.
func TestTheRestWaitsBehindAnotherKindsFirst(t *testing.T) {
	log := &installLog{}
	brew, cask, w := sharingWorld(log, func(context.Context) bool { return log.has("cask:app") }, func(waiting <-chan struct{}) check.Result {
		select {
		case <-waiting:
		case <-time.After(3 * time.Second):
		}
		return check.Result{}
	})
	applied(t.Context(), t, w, engine.Options{Jobs: 4}, brew, cask)
	if want := []string{"cask:app", "brew:jq", "cask:zoom"}; !slices.Equal(log.all(), want) {
		t.Errorf("installed %q, want %q: cask's app, which a step waits for, then brew's jq, as soon as app's install ended", log.all(), want)
	}
	select {
	case <-w.heard:
	default:
		t.Error("brew never said it was waiting for Homebrew casks")
	}
}

// A thing of another kind's in place already holds nothing up, nor does
// one whose step fails, or isn't in the run.
func TestTheRestNeverWaitsForGood(t *testing.T) {
	for _, tt := range []struct {
		name  string
		ready bool
		check check.Result
		only  []string
	}{
		{name: "in place", ready: true},
		{name: "its step failing", check: check.Result{State: check.Failed, Reason: "brew list exited 1"}},
		{name: "its step not run", only: []string{"brew"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := &installLog{}
			brew, cask, w := sharingWorld(log, func(context.Context) bool { return tt.ready }, func(<-chan struct{}) check.Result {
				// While brew holds nothing up, its install comes first.
				if tt.check.State == "" {
					log.await("brew:jq")
				}
				return tt.check
			})
			report := applied(t.Context(), t, w, engine.Options{Jobs: 4, Only: tt.only}, brew, cask)
			if !log.has("brew:jq") {
				t.Errorf("installed %q, want brew's jq", log.all())
			}
			if tt.ready {
				select {
				case <-w.heard:
					t.Error("brew said it was waiting, for what was in place")
				default:
				}
			}
			if got := report.Results["brew"]; got.State == check.Failed || got.State == check.Deferred {
				t.Errorf("brew = %+v, want it applied", got)
			}
		})
	}
}

// A run stopped while the rest wait behind another kind's first installs
// none of them.
func TestTheRestStoppedWhileWaiting(t *testing.T) {
	log := &installLog{}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	brew, cask, w := sharingWorld(log, func(context.Context) bool { return false }, func(waiting <-chan struct{}) check.Result {
		<-waiting
		stop()
		return check.Result{State: check.Failed, Reason: "stopped"}
	})
	applied(ctx, t, w, engine.Options{Jobs: 4}, brew, cask)
	if log.has("brew:jq") {
		t.Errorf("installed %q, though the run was stopped while jq waited", log.all())
	}
}

// signingKind is a fakeKind named cask whose install of app prints that
// it's installed, then goes on till signed is closed, or a while.
type signingKind struct {
	*fakeKind
	in     atomic.Bool
	signed chan struct{}
}

func (*signingKind) Name() string { return "cask" }

func (s *signingKind) Install(ctx context.Context, names []string) error {
	s.in.Store(true)
	kind.Lines(ctx)("done app")
	select {
	case <-s.signed:
	case <-time.After(3 * time.Second):
	}
	return s.fakeKind.Install(ctx, names)
}

func (*signingKind) Done(line string, _ []string) (string, bool) {
	return strings.CutPrefix(line, "done ")
}

// A step waiting for a thing a kind installs looks again as soon as the
// install says it's in, while the rest of that install goes on.
func TestAWaitSeesAThingTheMomentItsCounted(t *testing.T) {
	k := &signingKind{fakeKind: knowing("app", "zoom"), signed: make(chan struct{})}
	cask := kind.Step(k, declared("app", "zoom"))
	signIn := engine.Step{
		Name:  "sign-in",
		Waits: []engine.Wait{{Step: "cask", Thing: "app", Ready: func(context.Context) bool { return k.in.Load() }}},
		Check: func(context.Context) check.Result {
			close(k.signed)
			return check.Result{State: check.OK}
		},
	}
	start := time.Now()
	report := applied(t.Context(), t, &watcher{heard: make(chan struct{})}, engine.Options{Jobs: 4}, cask, signIn)
	if got := report.Results["sign-in"]; got.State != check.OK || time.Since(start) >= 3*time.Second {
		t.Errorf("sign-in = %+v after %v: want it checked while app's install went on", got, time.Since(start))
	}
}

// A kind's step says what it does to each thing it puts in place: the
// kind's verb, or installed.
func TestAKindsStepSaysItsVerb(t *testing.T) {
	if s := kind.Step(knowing("a"), declared("a")); s.Did != "installed" {
		t.Errorf("Did = %q, want installed", s.Did)
	}
	if s := kind.Step(setting{knowing("a")}, declared("a")); s.Did != "set" {
		t.Errorf("a Verber's Did = %q, want set", s.Did)
	}
}

// setting is a fakeKind whose things are set.
type setting struct{ *fakeKind }

func (setting) Verb() string { return "set" }

// missingKind is a fakeKind whose list misses what it's told is there
// after all, noting what it's asked about.
type missingKind struct {
	*fakeKind
	there []string
	asked [][]string
}

func (m *missingKind) Missed(_ context.Context, names []string) ([]kind.Installed, error) {
	m.asked = append(m.asked, names)
	var found []kind.Installed
	for _, n := range names {
		if slices.Contains(m.there, n) {
			found = append(found, kind.Installed{Name: n, Explicit: true})
		}
	}
	return found, nil
}

// What a kind lists can miss what's installed: InstalledOf, which a wait
// for one thing and a command about one go by, and Compare both ask it
// about those of the names it lacks, and only those, and nothing when it
// lacks none.
func TestWhatAKindsListMisses(t *testing.T) {
	k := &missingKind{fakeKind: &fakeKind{installed: []kind.Installed{{Name: "listed", Explicit: true}}}, there: []string{"new"}}
	got, err := kind.InstalledOf(t.Context(), k, []string{"listed", "new", "gone"})
	if err != nil || !slices.ContainsFunc(got, func(it kind.Installed) bool { return it.Name == "new" }) || len(got) != 2 {
		t.Errorf("InstalledOf() = %+v, %v; want what's listed and what it missed", got, err)
	}
	if _, err := kind.InstalledOf(t.Context(), k, []string{"listed"}); err != nil {
		t.Fatal(err)
	}
	res := kind.Compare(t.Context(), k, config.List{Kind: "brew", Entries: []config.Entry{{Name: "listed"}, {Name: "new"}, {Name: "off", Off: true}}})
	if res.State != check.OK {
		t.Errorf("Compare() = %+v; want what it missed counted as installed", res)
	}
	if want := [][]string{{"new", "gone"}, {"new"}}; !slices.EqualFunc(k.asked, want, slices.Equal) {
		t.Errorf("it was asked about %q, want %q", k.asked, want)
	}
}

// A command through sudo -n that finds sudo's forgotten the password, as
// once Composer's cleared it, runs once more when kit has it again, and
// only then: not when it hasn't, nor when it failed some other way, nor
// where kit holds no password for it.
func TestACommandRunsAgainOnceThePasswordsGivenAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		says   string
		admin  kind.Password
		runs   int
		failed bool
	}{
		{name: "given again", says: "sudo: a password is required", admin: &password{given: true, answered: true}, runs: 2},
		{name: "not given again", says: "sudo: a password is required", admin: &password{answered: true}, runs: 1, failed: true},
		{name: "no password kept", says: "sudo: a password is required", runs: 1, failed: true},
		{name: "failed otherwise", says: "pmset: no such setting", admin: &password{given: true, answered: true}, runs: 1, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := runnertest.New(t)
			fake.On("sudo", "-n", "pmset", "-a", "standby", "0").Exits(1).PrintsToStderr(tc.says).Then()
			ctx := t.Context()
			if tc.admin != nil {
				ctx = kind.WithPassword(ctx, tc.admin)
			}
			err := kind.AdminAgain(ctx, func() error {
				_, err := fake.Run(ctx, runner.Command{Name: "sudo", Args: []string{"-n", "pmset", "-a", "standby", "0"}})
				return err
			})
			if got := len(fake.Calls()); got != tc.runs || (err != nil) != tc.failed {
				t.Errorf("ran %d times, AdminAgain = %v; want %d runs, failed %v", got, err, tc.runs, tc.failed)
			}
		})
	}
}

// A watched command going quiet names its last line with the secrets its
// context sets hidden, as runner.Hidden gives it the line.
func TestAWatchedCommandsQuietAlertHidesItsSecrets(t *testing.T) {
	defer kind.SetQuiet(20*time.Millisecond, 2*time.Millisecond)()
	var logged []event.Logged
	var mu sync.Mutex
	ctx := event.WithLogging(context.Background(), func(l event.Logged) { mu.Lock(); logged = append(logged, l); mu.Unlock() })
	ctx = runner.WithSecretEnv(ctx, "HOMEBREW_GITHUB_API_TOKEN=plain-words-value")
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	fake := runnertest.New(t)
	fake.On("brew", "tap", "owner/private").Prints("cloning with plain-words-value\n").Hangs()
	cmd, stop := kind.Watch(ctx, "tapping", runner.Command{Name: "brew", Args: []string{"tap", "owner/private"}})
	_, _ = runner.Hidden(fake).Run(ctx, cmd)
	stop()
	mu.Lock()
	defer mu.Unlock()
	if len(logged) != 1 || !strings.HasSuffix(logged[0].Line, "; its last line: cloning with [redacted]") {
		t.Errorf("logged %+v, want one alert naming the last line, the secret hidden", logged)
	}
}
