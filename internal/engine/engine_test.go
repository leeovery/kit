package engine_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/event"
	"github.com/leeovery/kit/internal/runner"
)

// recorder notes a run's events.
type recorder struct {
	mu     sync.Mutex
	events []event.Event
}

func (r *recorder) Emit(e event.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

// said waits till step has said says, as it does once it waits, and
// reports whether it did, in a few seconds.
func (r *recorder) said(step, says string) bool {
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		heard := slices.ContainsFunc(r.events, func(e event.Event) bool {
			switch e := e.(type) {
			case event.Doing:
				return e.Step == step && e.Says == says
			case event.StepStarted:
				return e.Step == step && e.Doing == says
			}
			return false
		})
		r.mu.Unlock()
		if heard {
			return true
		}
	}
	return false
}

// finished is each step's result, by name, as the run's events said.
func (r *recorder) finished() map[string]check.Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	results := map[string]check.Result{}
	for _, e := range r.events {
		if f, ok := e.(event.StepFinished); ok {
			results[f.Step] = f.Result
		}
	}
	return results
}

func ok(summary string) func(context.Context) check.Result {
	return func(context.Context) check.Result { return check.Result{State: check.OK, Summary: summary} }
}

func failing(reason string) func(context.Context) check.Result {
	return func(context.Context) check.Result { return check.Result{State: check.Failed, Reason: reason} }
}

func names(steps []engine.Step) []string {
	var n []string
	for _, s := range steps {
		n = append(n, s.Name)
	}
	return n
}

func TestNewRefuses(t *testing.T) {
	tests := []struct {
		name  string
		steps []engine.Step
		want  string
	}{
		{name: "a step without a name", steps: []engine.Step{{Check: ok("")}}, want: "a step without a name"},
		{name: "a step without a check", steps: []engine.Step{{Name: "brew"}}, want: "step brew has no check: every step needs one"},
		{name: "two steps of one name", steps: []engine.Step{{Name: "brew", Check: ok("")}, {Name: "brew", Check: ok("")}}, want: "two steps named brew"},
		{name: "a need that isn't a step", steps: []engine.Step{{Name: "brew", Needs: []string{"homebrew"}, Check: ok("")}}, want: "step brew needs homebrew, which isn't a step"},
		{name: "after a step that isn't one", steps: []engine.Step{{Name: "app", After: []string{"brew"}, Check: ok("")}}, want: "step app comes after brew, which isn't a step"},
		{name: "a thing of no step, never there", steps: []engine.Step{{Name: "npm", Waits: []engine.Wait{{Thing: "npm"}}, Check: ok("")}}, want: "step npm comes after npm, and nothing says when it's there"},
		{
			name: "a cycle through after",
			steps: []engine.Step{
				{Name: "a", After: []string{"b"}, Check: ok("")},
				{Name: "b", Needs: []string{"a"}, Check: ok("")},
			},
			want: "steps a, b need each other in a cycle",
		},
		{
			name: "a cycle",
			steps: []engine.Step{
				{Name: "a", Needs: []string{"c"}, Check: ok("")},
				{Name: "b", Needs: []string{"a"}, Check: ok("")},
				{Name: "c", Needs: []string{"b"}, Check: ok("")},
				{Name: "d", Check: ok("")},
			},
			want: "steps a, b, c need each other in a cycle",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := engine.New(tt.steps...)
			if err == nil || err.Error() != tt.want {
				t.Errorf("New() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestStepsComeAfterWhatTheyNeed(t *testing.T) {
	p, err := engine.New(
		engine.Step{Name: "cask", Needs: []string{"homebrew"}, Check: ok("")},
		engine.Step{Name: "brew", Needs: []string{"homebrew"}, Check: ok("")},
		engine.Step{Name: "homebrew", Check: ok("")},
		engine.Step{Name: "mas", Check: ok("")},
	)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(t.Context(), &recorder{}, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(report.Steps), []string{"homebrew", "mas", "cask", "brew"}; !slices.Equal(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}

// Requirement 1: a failed step never ends the run. It's recorded, what needs
// it is deferred with the reason, the rest carry on, and the run finishes.
func TestAFailedStepNeverEndsTheRun(t *testing.T) {
	p, err := engine.New(
		engine.Step{Name: "homebrew", Title: "Homebrew", Check: failing("brew isn't on kit's PATH")},
		engine.Step{Name: "brew", Title: "Formulae", Needs: []string{"homebrew"}, Check: ok("")},
		engine.Step{Name: "tap", Title: "Taps", Needs: []string{"brew"}, Check: ok("")},
		engine.Step{Name: "panics", Title: "Panics", Check: func(context.Context) check.Result { panic("oops") }},
		engine.Step{Name: "silent", Title: "Silent", Check: func(context.Context) check.Result { return check.Result{} }},
		engine.Step{Name: "secrets", Title: "Secrets", Check: ok("2 synced")},
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	report, err := p.Check(t.Context(), rec, engine.Options{Command: "status", Machine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]check.Result{
		"homebrew": {State: check.Failed, Reason: "brew isn't on kit's PATH"},
		"brew":     {State: check.Deferred, Reason: "needs Homebrew"},
		"tap":      {State: check.Deferred, Reason: "needs Formulae"},
		"panics":   {State: check.Failed, Reason: "the check panicked: oops"},
		"silent":   {State: check.Failed, Reason: "the check said nothing of how the step stands"},
		"secrets":  {State: check.OK, Summary: "2 synced"},
	}
	for name, w := range want {
		if got := report.Results[name]; got.State != w.State || got.Reason != w.Reason || got.Summary != w.Summary {
			t.Errorf("%s = %+v, want %+v", name, got, w)
		}
		if got := rec.finished()[name]; got.State != w.State {
			t.Errorf("%s's StepFinished = %+v, want %s", name, got, w.State)
		}
	}
	if !report.Attention() {
		t.Error("Attention() = false, want true")
	}
	if !report.Failed() {
		t.Error("Failed() = false, want true")
	}
	last, isFinish := rec.events[len(rec.events)-1].(event.RunFinished)
	if !isFinish || last.Counts[check.OK] != 1 || last.Counts[check.Failed] != 3 || last.Counts[check.Deferred] != 2 {
		t.Errorf("the last event = %+v, want the run finished with its counts", rec.events[len(rec.events)-1])
	}
}

// A report fails only for a step that failed: one needing attention, or
// deferred, isn't a failure.
func TestReportFailed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		states []check.State
		want   bool
	}{
		{"all ok", []check.State{check.OK, check.OK}, false},
		{"attention and deferred", []check.State{check.OK, check.Attention, check.Deferred}, false},
		{"one failed", []check.State{check.Attention, check.Failed}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := engine.Report{Results: map[string]check.Result{}}
			for i, s := range tt.states {
				report.Results[fmt.Sprint(i)] = check.Result{State: s}
			}
			if got := report.Failed(); got != tt.want {
				t.Errorf("Failed() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestARunsEvents(t *testing.T) {
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p, err := engine.New(
		engine.Step{Name: "homebrew", Title: "Homebrew", Check: ok("/opt/homebrew")},
		engine.Step{Name: "brew", Needs: []string{"homebrew"}, Check: ok("1 declared, all installed")},
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	if _, err := p.Check(t.Context(), rec, engine.Options{Command: "status", Machine: "laptop", Version: "0.1.0", Jobs: 1, Now: func() time.Time { return clock }}); err != nil {
		t.Fatal(err)
	}
	want := []event.Event{
		event.RunStarted{Time: clock, Command: "status", Machine: "laptop", Version: "0.1.0", Steps: []event.Step{{Name: "homebrew", Title: "Homebrew"}, {Name: "brew", Title: "brew", Waits: []string{"homebrew"}}}},
		event.StepStarted{Time: clock, Step: "homebrew", Doing: "checking"},
		event.StepFinished{Time: clock, Step: "homebrew", Result: check.Result{State: check.OK, Summary: "/opt/homebrew"}},
		event.StepStarted{Time: clock, Step: "brew", Doing: "checking"},
		event.StepFinished{Time: clock, Step: "brew", Result: check.Result{State: check.OK, Summary: "1 declared, all installed"}},
		event.RunFinished{Time: clock, Counts: map[check.State]int{check.OK: 2}},
	}
	if len(rec.events) != len(want) {
		t.Fatalf("events = %+v\nwant %+v", rec.events, want)
	}
	for i := range want {
		got, w := rec.events[i], want[i]
		if gs, ok := got.(event.RunStarted); ok {
			ws := w.(event.RunStarted)
			if gs.Command != ws.Command || gs.Machine != ws.Machine || gs.Version != ws.Version || !reflect.DeepEqual(gs.Steps, ws.Steps) || !gs.Time.Equal(ws.Time) {
				t.Errorf("event %d = %+v, want %+v", i, got, w)
			}
			continue
		}
		if gf, ok := got.(event.RunFinished); ok {
			if gf.Counts[check.OK] != 2 {
				t.Errorf("event %d = %+v, want %+v", i, got, w)
			}
			continue
		}
		if gf, ok := got.(event.StepFinished); ok {
			wf := w.(event.StepFinished)
			if gf.Step != wf.Step || gf.Result.State != wf.Result.State || gf.Result.Summary != wf.Result.Summary {
				t.Errorf("event %d = %+v, want %+v", i, got, w)
			}
			continue
		}
		if got != w {
			t.Errorf("event %d = %+v, want %+v", i, got, w)
		}
	}
}

func TestOnlyRunsTheStepsNamedAndWhatTheyNeed(t *testing.T) {
	p, err := engine.New(
		engine.Step{Name: "homebrew", Check: ok("")},
		engine.Step{Name: "brew", Needs: []string{"homebrew"}, Check: ok("")},
		engine.Step{Name: "cask", Needs: []string{"homebrew"}, Check: ok("")},
	)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(t.Context(), &recorder{}, engine.Options{Machine: "laptop", Only: []string{"cask"}})
	if err != nil || !slices.Equal(names(report.Steps), []string{"homebrew", "cask"}) {
		t.Errorf("only cask = %q, %v; want homebrew and cask", names(report.Steps), err)
	}
	_, err = p.Check(t.Context(), &recorder{}, engine.Options{Machine: "laptop", Only: []string{"plex"}})
	if err == nil || err.Error() != "no step named plex on this Mac: one of homebrew, brew, cask" {
		t.Errorf("only plex: error = %v, want it refused", err)
	}
}

func TestIndependentChecksRunSideBySide(t *testing.T) {
	var running, most atomic.Int32
	both := make(chan struct{})
	var once sync.Once
	busy := func(context.Context) check.Result {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		if n == 2 {
			once.Do(func() { close(both) })
		}
		select {
		case <-both:
		case <-time.After(200 * time.Millisecond):
		}
		return check.Result{State: check.OK}
	}
	for _, tt := range []struct {
		jobs int
		want int32
	}{{jobs: 2, want: 2}, {jobs: 1, want: 1}} {
		running.Store(0)
		most.Store(0)
		p, err := engine.New(engine.Step{Name: "a", Check: busy}, engine.Step{Name: "b", Check: busy})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Check(t.Context(), &recorder{}, engine.Options{Jobs: tt.jobs}); err != nil {
			t.Fatal(err)
		}
		if got := most.Load(); got != tt.want {
			t.Errorf("with %d jobs, %d checks ran at once, want %d", tt.jobs, got, tt.want)
		}
	}
}

func TestAStoppedRunFailsTheStepsNotStarted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	p, err := engine.New(
		engine.Step{Name: "first", Check: func(context.Context) check.Result { cancel(); return check.Result{State: check.OK} }},
		engine.Step{Name: "second", Needs: []string{"first"}, Check: ok("")},
	)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(ctx, &recorder{}, engine.Options{Jobs: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Results["second"]; got.State != check.Failed || got.Reason != "the run was stopped" {
		t.Errorf("second = %+v, want it failed: the run was stopped", got)
	}
}

// A step the run is stopped in the middle of fails as stopped, not for what
// stopping it broke; one that failed before the stop keeps its reason.
func TestAStoppedRunFailsTheStepsCutOff(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	p, err := engine.New(
		engine.Step{Name: "broken", Check: failing("couldn't check: it broke")},
		engine.Step{Name: "cut", Check: func(ctx context.Context) check.Result {
			cancel()
			<-ctx.Done()
			return check.Result{State: check.Failed, Reason: "brew list: " + ctx.Err().Error()}
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(ctx, &recorder{}, engine.Options{Jobs: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Results["cut"]; got.State != check.Failed || got.Reason != event.ErrStopped.Error() {
		t.Errorf("cut = %+v, want it failed: the run was stopped", got)
	}
	if got := report.Results["broken"]; got.Reason != "couldn't check: it broke" {
		t.Errorf("broken = %+v, want its own reason kept", got)
	}
}

func TestEachStepsContextNamesIt(t *testing.T) {
	var got []string
	var mu sync.Mutex
	note := func(ctx context.Context) check.Result {
		mu.Lock()
		got = append(got, event.StepOf(ctx))
		mu.Unlock()
		return check.Result{State: check.OK}
	}
	p, _ := engine.New(engine.Step{Name: "brew", Check: note}, engine.Step{Name: "cask", Check: note})
	if _, err := p.Check(t.Context(), &recorder{}, engine.Options{Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"brew", "cask"}) {
		t.Errorf("checks ran in steps %q, want brew then cask", got)
	}
}

// What a step says it's doing, as it goes, is emitted as its, at the time
// it says it.
func TestAStepSaysWhatItsDoing(t *testing.T) {
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p, _ := engine.New(engine.Step{Name: "brew", Check: func(ctx context.Context) check.Result {
		event.Say(ctx, event.Doing{Says: "installing jq", Done: 1, Of: 2})
		return check.Result{State: check.OK}
	}})
	rec := &recorder{}
	if _, err := p.Check(t.Context(), rec, engine.Options{Jobs: 1, Now: func() time.Time { return clock }}); err != nil {
		t.Fatal(err)
	}
	want := event.Doing{Time: clock, Step: "brew", Says: "installing jq", Done: 1, Of: 2}
	if !slices.Contains(rec.events, event.Event(want)) {
		t.Errorf("events = %+v, want %+v among them", rec.events, want)
	}
}

// What a step says for a while as it applies, as while it waits for a
// person, is over with its saying it's applying again.
func TestAStepSaysItsApplyingAgain(t *testing.T) {
	p, _ := engine.New(engine.Step{Name: "secret", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
		Apply: func(ctx context.Context, _ check.Result) error {
			event.Meanwhile(ctx, event.Doing{Says: "waiting for your approval"})()
			return nil
		}})
	rec := &recorder{}
	if _, err := p.Apply(t.Context(), rec, engine.Options{Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, e := range rec.events {
		if d, ok := e.(event.Doing); ok {
			said = append(said, d.Says)
		}
	}
	if want := []string{"waiting for your approval", "applying"}; !slices.Equal(said, want) {
		t.Errorf("the step said %q, want %q", said, want)
	}
}

// What a step tells the run's log is emitted as its, at the time it tells
// it.
func TestAStepTellsTheRunsLog(t *testing.T) {
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p, _ := engine.New(engine.Step{Name: "brew", Check: func(ctx context.Context) check.Result {
		event.Log(ctx, event.Logged{Line: "Installed jq"})
		return check.Result{State: check.OK}
	}})
	rec := &recorder{}
	if _, err := p.Check(t.Context(), rec, engine.Options{Jobs: 1, Now: func() time.Time { return clock }}); err != nil {
		t.Fatal(err)
	}
	want := event.Logged{Time: clock, Step: "brew", Line: "Installed jq"}
	if !slices.Contains(rec.events, event.Event(want)) {
		t.Errorf("events = %+v, want %+v among them", rec.events, want)
	}
}

// The steps by hand a step raises are listed with it, from the start: as a
// run is planned, and as it starts.
func TestARunListsTheStepsByHand(t *testing.T) {
	hands := []event.Hand{{Name: "sign-in", Title: "Sign in to the app"}, {Name: "backup", Title: "Turn backups on"}}
	p, err := engine.New(
		engine.Step{Name: "manual", Title: "By hand", Check: ok("0 of 2 done"), ByHand: hands},
		engine.Step{Name: "brew", Check: ok("1 declared, all installed")},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []event.Step{{Name: "manual", Title: "By hand", ByHand: hands}, {Name: "brew", Title: "brew"}}
	planned, err := p.Planned(engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(planned, want) {
		t.Errorf("Planned() = %+v\nwant %+v", planned, want)
	}
	rec := &recorder{}
	if _, err := p.Check(t.Context(), rec, engine.Options{Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	if start, ok := rec.events[0].(event.RunStarted); !ok || !reflect.DeepEqual(start.Steps, want) {
		t.Errorf("the run started with %+v\nwant steps %+v", rec.events[0], want)
	}
}

func TestApply(t *testing.T) {
	installed := false
	var applied []string
	brew := engine.Step{
		Name: "brew", Title: "Formulae",
		Check: func(context.Context) check.Result {
			if installed {
				return check.Result{State: check.OK, Summary: "1 declared, all installed"}
			}
			return check.Result{State: check.Attention, Summary: "1 declared, 0 installed"}
		},
		Apply: func(context.Context, check.Result) error {
			applied = append(applied, "brew")
			installed = true
			return nil
		},
	}
	broken := engine.Step{
		Name: "broken", Title: "Broken",
		Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
		Apply: func(context.Context, check.Result) error {
			applied = append(applied, "broken")
			return errors.New("couldn't install jq")
		},
	}
	fine := engine.Step{Name: "fine", Check: ok("already"), Apply: func(context.Context, check.Result) error { applied = append(applied, "fine"); return nil }}
	after := engine.Step{Name: "after", Needs: []string{"broken"}, Check: ok(""), Apply: func(context.Context, check.Result) error { applied = append(applied, "after"); return nil }}
	fda := engine.Step{Name: "fda", Title: "Full Disk Access", Check: func(context.Context) check.Result {
		return check.Result{State: check.Attention, Summary: "not granted"}
	}}

	p, err := engine.New(brew, broken, fine, after, fda)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	report, err := p.Apply(t.Context(), rec, engine.Options{Command: "apply", Jobs: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, []string{"brew", "broken"}) {
		t.Errorf("applied %q, want brew and broken alone: fine stood ok, and after needs broken", applied)
	}
	if got := report.Results["brew"]; got.State != check.OK || got.Summary != "1 declared, all installed" {
		t.Errorf("brew = %+v, want it checked again once applied", got)
	}
	if got := report.Results["broken"]; got.State != check.Failed || got.Reason != "couldn't install jq" {
		t.Errorf("broken = %+v, want it failed with apply's error", got)
	}
	if got := report.Results["after"]; got.State != check.Deferred || got.Reason != "needs Broken" {
		t.Errorf("after = %+v, want it deferred", got)
	}
	if got := report.Results["fda"]; got.State != check.Attention {
		t.Errorf("fda = %+v, want it needing attention, nothing to apply", got)
	}
	var doing []string
	for _, e := range rec.events {
		if s, ok := e.(event.StepStarted); ok {
			doing = append(doing, s.Step+" "+s.Doing)
		}
	}
	if want := "brew checking,brew applying,broken checking,broken applying,fine checking,fda checking"; strings.Join(doing, ",") != want {
		t.Errorf("steps started %q, want %q", strings.Join(doing, ","), want)
	}
}

func TestApplyActsOnQuietItems(t *testing.T) {
	applied := false
	s := engine.Step{
		Name: "brew",
		Check: func(context.Context) check.Result {
			if applied {
				return check.Result{State: check.OK}
			}
			// Missing, but new: nothing needs attention yet, yet there's
			// something to install.
			return check.Result{State: check.OK, Items: []check.Item{{ID: "brew:jq", Name: "jq", State: "missing", Quiet: "new", Action: "install"}}}
		},
		Apply: func(context.Context, check.Result) error { applied = true; return nil },
	}
	p, err := engine.New(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Check(t.Context(), &recorder{}, engine.Options{}); err != nil || applied {
		t.Fatalf("Check() applied = %v, %v; want nothing applied by a check", applied, err)
	}
	report, err := p.Apply(t.Context(), &recorder{}, engine.Options{})
	if err != nil || !applied || report.Results["brew"].State != check.OK || len(report.Results["brew"].Items) != 0 {
		t.Errorf("Apply() = %+v, %v, applied %v; want the quiet item installed", report.Results["brew"], err, applied)
	}
}

// A kind's program comes from an earlier step: applying waits for that step,
// whatever it found, and never defers for it; checking doesn't wait at all.
func TestApplyComesAfter(t *testing.T) {
	var mu sync.Mutex
	var order []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, what)
	}
	release := make(chan struct{})
	brew := engine.Step{
		Name: "brew",
		Check: func(context.Context) check.Result {
			note("brew checked")
			return check.Result{State: check.Attention, Summary: "ffmpeg is extra"}
		},
		Apply: func(context.Context, check.Result) error {
			<-release
			note("brew applied")
			return nil
		},
	}
	app := engine.Step{
		Name:  "app",
		After: []string{"brew"},
		Check: func(context.Context) check.Result {
			note("app checked")
			return check.Result{State: check.OK}
		},
	}
	p, err := engine.New(app, brew)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p.Steps()); !slices.Equal(got, []string{"brew", "app"}) {
		t.Errorf("order = %q, want app after brew", got)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(release)
	}()
	report, err := p.Apply(t.Context(), &recorder{}, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Results["app"]; got.State != check.OK {
		t.Errorf("app = %+v, want it applied though brew needs attention", got)
	}
	if i, j := slices.Index(order, "brew applied"), slices.Index(order, "app checked"); i < 0 || j < i {
		t.Errorf("order = %q, want app checked once brew's applied", order)
	}

	// Checking waits for nothing: app may run alongside brew.
	order = nil
	if _, err := p.Check(t.Context(), &recorder{}, engine.Options{Only: []string{"app"}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"app checked"}) {
		t.Errorf("checking app ran %q, want app alone: after isn't a need", order)
	}
}

// A check can defer its own step, as a kind does when its program isn't
// installed; applying leaves it.
func TestACheckThatDefersIsntApplied(t *testing.T) {
	applied := false
	s := engine.Step{
		Name: "npm",
		Check: func(context.Context) check.Result {
			return check.Result{State: check.Deferred, Reason: "needs npm, which isn't installed"}
		},
		Apply: func(context.Context, check.Result) error { applied = true; return nil },
	}
	p, err := engine.New(s)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Apply(t.Context(), &recorder{}, engine.Options{})
	if err != nil || applied || report.Results["npm"].State != check.Deferred {
		t.Errorf("Apply() = %+v, %v, applied %v; want it deferred, not applied", report.Results["npm"], err, applied)
	}
}

// A check that doesn't answer in time is tried once more, then fails,
// saying so, while the rest of the run goes on.
func TestACheckThatHangsFails(t *testing.T) {
	var tries atomic.Int32
	p, err := engine.New(
		engine.Step{Name: "stuck", Check: func(ctx context.Context) check.Result {
			tries.Add(1)
			<-ctx.Done()
			return check.Result{State: check.Failed, Reason: ctx.Err().Error()}
		}},
		engine.Step{Name: "quick", Check: func(context.Context) check.Result { return check.Result{State: check.OK} }},
	)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(t.Context(), &recorder{}, engine.Options{Machine: "laptop", CheckWithin: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	stuck, quick := report.Results["stuck"], report.Results["quick"]
	if stuck.State != check.Failed || stuck.Reason != "didn't answer in 50ms, tried twice" || tries.Load() != 2 || quick.State != check.OK {
		t.Errorf("stuck = %+v after %d tries, quick = %+v", stuck, tries.Load(), quick)
	}
}

// A step whose check failed, as one that didn't answer in time, is applied
// on that, which gives it nothing to act on; then, once its check answers
// with things to act on, again, on those. One whose check answers with
// nothing to act on, or fails again, is applied the once.
func TestAStepWhoseCheckFailedIsAppliedOnWhatItFindsOnceItAnswers(t *testing.T) {
	jq := check.Item{ID: "brew:jq", Name: "jq", State: "missing", Quiet: "new", Action: "install"}
	for _, tt := range []struct {
		name string
		// answers is what the check finds once it answers, jq not
		// installed.
		answers check.Result
		// given are the items each apply was given to act on, by name.
		given [][]string
		want  check.Result
	}{
		{"things to act on", check.Result{State: check.OK, Items: []check.Item{jq}}, [][]string{nil, {"jq"}}, check.Result{State: check.OK, Done: []check.Item{jq}}},
		{"nothing to act on", check.Result{State: check.Attention, Summary: "not done"}, [][]string{nil}, check.Result{State: check.Attention, Summary: "not done"}},
		{"failing again", check.Result{State: check.Failed, Reason: "brew list exited 1"}, [][]string{nil}, check.Result{State: check.Failed, Reason: "brew list exited 1", Phase: check.Checking}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var tries atomic.Int32
			var installed atomic.Bool
			var given [][]string
			s := engine.Step{
				Name: "brew",
				Check: func(ctx context.Context) check.Result {
					switch {
					case tries.Add(1) <= 2:
						<-ctx.Done()
						return check.Result{State: check.Failed, Reason: ctx.Err().Error()}
					case installed.Load():
						return check.Result{State: check.OK}
					}
					return tt.answers
				},
				Apply: func(_ context.Context, found check.Result) error {
					var names []string
					for _, it := range found.Items {
						if it.Action != "" {
							names = append(names, it.Name)
						}
					}
					given = append(given, names)
					installed.Store(slices.Contains(names, "jq"))
					return nil
				},
			}
			p, err := engine.New(s)
			if err != nil {
				t.Fatal(err)
			}
			report, err := p.Apply(t.Context(), &recorder{}, engine.Options{CheckWithin: 50 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(given, tt.given) {
				t.Errorf("applied on %q, want %q", given, tt.given)
			}
			if got := report.Results["brew"]; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("brew = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// A step before another is applied first, as though the other named it in
// its After; one before a step that isn't there is refused.
func TestBefore(t *testing.T) {
	var mu sync.Mutex
	var order []string
	applied := func(name string) func(context.Context, check.Result) error {
		return func(context.Context, check.Result) error {
			mu.Lock()
			defer mu.Unlock()
			order = append(order, name)
			return nil
		}
	}
	notYet := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	p, err := engine.New(
		engine.Step{Name: "secret", Check: notYet, Apply: applied("secret")},
		engine.Step{Name: "sign-in", Before: []string{"secret"}, Check: notYet, Apply: applied("sign-in")},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Apply(t.Context(), &recorder{}, engine.Options{Jobs: 4}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"sign-in", "secret"}) {
		t.Errorf("applied in the order %q, want sign-in, then secret", order)
	}
	if _, err := engine.New(engine.Step{Name: "a", Before: []string{"nowhere"}, Check: ok("")}); err == nil {
		t.Error("a step before one that isn't there was taken")
	}
}

// A step that fails holds back what it holds, as the config's --after and
// --before have it: what it holds is checked once it's finished, but not
// applied, deferred saying which failed, unless it stands ok. One needing
// attention, or ok, holds nothing back, and nor does a step only ordered
// after another, as kit's own orders are. A run that only checks holds
// nothing back.
func TestAFailedStepHoldsBackWhatItHolds(t *testing.T) {
	held := func(restore, app *engine.Step) {
		app.After, app.HeldBy = []string{restore.Name}, []string{restore.Name}
	}
	before := func(restore, app *engine.Step) { restore.Before = []string{app.Name} }
	ordered := func(restore, app *engine.Step) { app.After = []string{restore.Name} }
	for _, tt := range []struct {
		name    string
		restore check.State
		place   func(restore, app *engine.Step)
		stands  check.State
		want    check.Result
		applied bool
	}{
		{"failed, after it", check.Failed, held, check.Attention, check.Result{State: check.Deferred, Reason: "waits for Data restore, which failed"}, false},
		{"failed, before it", check.Failed, before, check.Attention, check.Result{State: check.Deferred, Reason: "waits for Data restore, which failed"}, false},
		{"failed, what it holds ok", check.Failed, held, check.OK, check.Result{State: check.OK}, false},
		{"failed, only ordered after it", check.Failed, ordered, check.Attention, check.Result{State: check.OK}, true},
		{"needing attention", check.Attention, held, check.Attention, check.Result{State: check.OK}, true},
		{"ok", check.OK, held, check.Attention, check.Result{State: check.OK}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var applied atomic.Bool
			restore := engine.Step{Name: "restore", Title: "Data restore", Check: func(context.Context) check.Result {
				return check.Result{State: tt.restore, Reason: "the disk's gone"}
			}}
			app := engine.Step{Name: "app", Check: func(context.Context) check.Result {
				if applied.Load() {
					return check.Result{State: check.OK}
				}
				return check.Result{State: tt.stands}
			}, Apply: func(context.Context, check.Result) error { applied.Store(true); return nil }}
			tt.place(&restore, &app)
			p, err := engine.New(app, restore)
			if err != nil {
				t.Fatal(err)
			}
			report, err := p.Apply(t.Context(), &recorder{}, engine.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if got := report.Results["app"]; got.State != tt.want.State || got.Reason != tt.want.Reason || applied.Load() != tt.applied {
				t.Errorf("app = %+v, applied %v; want %+v, applied %v", got, applied.Load(), tt.want, tt.applied)
			}
		})
	}

	t.Run("a run that only checks", func(t *testing.T) {
		p, err := engine.New(
			engine.Step{Name: "restore", Check: failing("the disk's gone")},
			engine.Step{Name: "app", After: []string{"restore"}, HeldBy: []string{"restore"}, Check: func(context.Context) check.Result {
				return check.Result{State: check.Attention, Summary: "not set up"}
			}},
		)
		if err != nil {
			t.Fatal(err)
		}
		report, err := p.Check(t.Context(), &recorder{}, engine.Options{})
		if got := report.Results["app"]; err != nil || got.State != check.Attention || got.Summary != "not set up" {
			t.Errorf("checked, app = %+v, %v; want its check's own, nothing held back", got, err)
		}
	})
}

// link is a link of a chain: how its check finds it before it's applied,
// and how it's placed after the link before it, the first after the
// restore: by its own --after, by that one's --before, or needing it.
type link struct {
	stands check.State
	by     string
}

// A step held back holds back what it holds in turn, down a chain, each
// saying the step that failed first, as a step that failed would: by its
// own --after, or by --before; and so does a step deferred for a need that
// failed, or was held back. Held, a link's own check failing is no failure
// of its own: it's deferred, the one failure counted once. A link that
// stands ok, or that its own check defers, holds nothing back after it.
func TestAHoldCarriesDownAChain(t *testing.T) {
	const why = "waits for Data restore, which failed"
	held := check.Result{State: check.Deferred, Reason: why}
	applied := check.Result{State: check.OK}
	attention := check.Attention
	for _, tt := range []struct {
		name     string
		restore  check.State
		links    []link
		want     []check.Result
		failures int
	}{
		{"two links", check.Failed, []link{{attention, "after"}, {attention, "after"}}, []check.Result{held, held}, 1},
		{"three links", check.Failed, []link{{attention, "after"}, {attention, "after"}, {attention, "after"}}, []check.Result{held, held, held}, 1},
		{"three links, by --before", check.Failed, []link{{attention, "before"}, {attention, "before"}, {attention, "before"}}, []check.Result{held, held, held}, 1},
		{"a held link whose check fails", check.Failed, []link{{check.Failed, "after"}, {attention, "after"}}, []check.Result{{State: check.Deferred, Reason: why + "; it broke"}, held}, 1},
		{"a need that failed", check.Failed, []link{{attention, "needs"}, {attention, "after"}, {attention, "needs"}, {attention, "after"}}, []check.Result{{State: check.Deferred, Reason: "needs Data restore"}, held, {State: check.Deferred, Reason: "needs link2"}, held}, 1},
		{"a need its own check defers", check.Deferred, []link{{attention, "needs"}, {attention, "after"}}, []check.Result{{State: check.Deferred, Reason: "needs Data restore"}, applied}, 0},
		{"a link that stands ok", check.Failed, []link{{check.OK, "after"}, {attention, "after"}}, []check.Result{applied, applied}, 1},
		{"a link its own check defers", check.OK, []link{{check.Deferred, "after"}, {attention, "after"}}, []check.Result{{State: check.Deferred, Reason: "can't be done yet"}, applied}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			all := []engine.Step{{Name: "restore", Title: "Data restore", Check: func(context.Context) check.Result {
				return check.Result{State: tt.restore, Reason: "the disk's gone"}
			}}}
			done := make([]atomic.Bool, len(tt.links))
			for i, l := range tt.links {
				step := engine.Step{Name: fmt.Sprintf("link%d", i+1), Check: func(context.Context) check.Result {
					switch {
					case done[i].Load():
						return check.Result{State: check.OK}
					case l.stands == check.Deferred:
						return check.Result{State: l.stands, Reason: "can't be done yet"}
					case l.stands == check.Failed:
						return check.Result{State: l.stands, Reason: "it broke"}
					}
					return check.Result{State: l.stands}
				}, Apply: func(context.Context, check.Result) error { done[i].Store(true); return nil }}
				ahead := &all[len(all)-1]
				switch l.by {
				case "before":
					ahead.Before = []string{step.Name}
				case "needs":
					step.Needs = []string{ahead.Name}
				default:
					step.After, step.HeldBy = []string{ahead.Name}, []string{ahead.Name}
				}
				all = append(all, step)
			}
			p, err := engine.New(all...)
			if err != nil {
				t.Fatal(err)
			}
			report, err := p.Apply(t.Context(), &recorder{}, engine.Options{})
			if err != nil {
				t.Fatal(err)
			}
			failures := 0
			for _, res := range report.Results {
				if res.State == check.Failed {
					failures++
				}
			}
			for i, want := range tt.want {
				name := fmt.Sprintf("link%d", i+1)
				if got := report.Results[name]; got.State != want.State || got.Reason != want.Reason {
					t.Errorf("%s = %+v, want %+v", name, got, want)
				}
			}
			if failures != tt.failures {
				t.Errorf("%d failed, want %d", failures, tt.failures)
			}
		})
	}
}

// HeldBack says why what comes after steps, as a held section's lines do,
// is held back in a run that applies: those that failed first, by title,
// one named or what held one named back; none when none did, in a run that
// only checks, and outside a run.
func TestHeldBack(t *testing.T) {
	var mu sync.Mutex
	said := map[string]string{}
	saying := func(as string, after ...string) func(context.Context) {
		return func(ctx context.Context) {
			mu.Lock()
			defer mu.Unlock()
			said[as] = engine.HeldBack(ctx, after)
		}
	}
	each := []func(context.Context){
		saying("one failed", "restore", "brew", "cask:firefox"),
		saying("two failed", "restore", "secret", "restore"),
		saying("none failed", "brew", "elsewhere"),
		saying("held back", "app", "brew"),
	}
	lines := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	p, err := engine.New(
		engine.Step{Name: "restore", Title: "Data restore", Check: failing("the disk's gone")},
		engine.Step{Name: "secret", Title: "Secrets", Check: failing("1Password doesn't answer")},
		engine.Step{Name: "brew", Check: ok("")},
		engine.Step{Name: "app", After: []string{"restore"}, HeldBy: []string{"restore"}, Check: lines},
		engine.Step{Name: "lines", After: []string{"restore", "secret", "brew", "app"}, Check: func(ctx context.Context) check.Result {
			saying("checking", "restore")(ctx)
			return lines(ctx)
		}, Apply: func(ctx context.Context, _ check.Result) error {
			for _, say := range each {
				say(ctx)
			}
			return nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Check(t.Context(), &recorder{}, engine.Options{Only: []string{"restore", "lines"}}); err != nil {
		t.Fatal(err)
	}
	if got := said["checking"]; got != "" {
		t.Errorf("in a run that only checks, HeldBack() = %q, want none", got)
	}
	if _, err := p.Apply(t.Context(), &recorder{}, engine.Options{}); err != nil {
		t.Fatal(err)
	}
	for as, want := range map[string]string{
		"one failed":  "waits for Data restore, which failed",
		"two failed":  "waits for Data restore and Secrets, which failed",
		"none failed": "",
		"held back":   "waits for Data restore, which failed",
	} {
		if got := said[as]; got != want {
			t.Errorf("%s, HeldBack() = %q, want %q", as, got, want)
		}
	}
	if got := engine.HeldBack(t.Context(), []string{"restore"}); got != "" {
		t.Errorf("outside a run, HeldBack() = %q, want none", got)
	}
}

// A step waiting for one thing is applied once that thing is in place,
// while the step putting it there still runs; when it never is, it stops
// waiting once that step has finished, and isn't applied: deferred, saying
// what isn't in, unless it stands ok anyway. A check alone waits for
// nothing.
func TestWaits(t *testing.T) {
	defer engine.SetWaitPoll(time.Millisecond)()
	var ready atomic.Bool
	var asked atomic.Int32
	release := make(chan struct{})
	var sawCaskRunning atomic.Bool
	casksDone := make(chan struct{})
	p, err := engine.New(
		engine.Step{Name: "cask", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(context.Context, check.Result) error {
				ready.Store(true)
				<-release
				close(casksDone)
				return nil
			}},
		// Not ready the first time it's asked, however the steps are
		// scheduled, so it waits, and says so.
		engine.Step{Name: "sign-in", Waits: []engine.Wait{{Step: "cask", Thing: "1password", Ready: func(context.Context) bool { return asked.Add(1) > 1 && ready.Load() }}},
			Check: func(context.Context) check.Result {
				select {
				case <-casksDone:
				default:
					sawCaskRunning.Store(true)
				}
				close(release)
				return check.Result{State: check.OK}
			}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	if _, err := p.Apply(t.Context(), rec, engine.Options{Jobs: 4}); err != nil {
		t.Fatal(err)
	}
	if !sawCaskRunning.Load() {
		t.Error("the step waiting for 1password waited for every cask: want it applied once 1password was in")
	}
	var said bool
	for _, e := range rec.events {
		if s, ok := e.(event.StepStarted); ok && s.Step == "sign-in" && s.Doing == "waiting for 1password" {
			said = true
		}
	}
	if !said {
		t.Error("it didn't say what it was waiting for")
	}

	for _, tt := range []struct {
		name  string
		check check.State
		want  check.Result
	}{
		{"not done", check.Attention, check.Result{State: check.Deferred, Reason: "needs 1password and 1password-cli, which aren't installed"}},
		{"done anyway", check.OK, check.Result{State: check.OK}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var applied atomic.Bool
			never := func(context.Context) bool { return false }
			p, err := engine.New(
				engine.Step{Name: "cask", Check: func(context.Context) check.Result { return check.Result{State: check.Failed, Reason: "couldn't check"} }},
				engine.Step{Name: "sign-in", Waits: []engine.Wait{{Step: "cask", Thing: "1password", Ready: never}, {Step: "cask", Thing: "1password-cli", Ready: never}},
					Check: func(context.Context) check.Result { return check.Result{State: tt.check} },
					Apply: func(context.Context, check.Result) error { applied.Store(true); return nil }},
			)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan engine.Report)
			go func() {
				report, _ := p.Apply(t.Context(), &recorder{}, engine.Options{Jobs: 4})
				done <- report
			}()
			select {
			case report := <-done:
				if got := report.Results["sign-in"]; got.State != tt.want.State || got.Reason != tt.want.Reason {
					t.Errorf("sign-in = %+v, want %+v", got, tt.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("a step waiting for a thing never put in place waited on after its step finished")
			}
			if applied.Load() {
				t.Error("a step was applied though what it waited for never came")
			}
		})
	}
}

// A check waiting on macOS asking the person at the Mac something isn't
// late while it's asking: its time limit waits.
func TestCheckWaitsWhileHeld(t *testing.T) {
	p, err := engine.New(engine.Step{Name: "1password", Check: func(ctx context.Context) check.Result {
		select {
		case <-ctx.Done():
			return check.Result{State: check.Failed, Reason: ctx.Err().Error()}
		case <-time.After(150 * time.Millisecond):
			return check.Result{State: check.OK, Summary: "signed in"}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(t.Context(), &recorder{}, engine.Options{CheckWithin: 30 * time.Millisecond, Held: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	if res := report.Results["1password"]; res.State != check.OK {
		t.Errorf("1password = %+v, want ok: its limit waits while held", res)
	}
}

// A step whose apply says it can't be applied yet isn't failed: it says
// why, and doesn't stand ok.
func TestNotYet(t *testing.T) {
	p, err := engine.New(engine.Step{Name: "secret", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
		Apply: func(context.Context, check.Result) error { return engine.NotYet("1Password isn't signed in") }})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	report, err := p.Apply(t.Context(), rec, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res := report.Results["secret"]; res.State != check.Deferred || res.Reason != "1Password isn't signed in" {
		t.Errorf("secret = %+v, want deferred, saying why", res)
	}
}

// applyWithin applies p as opts say, failing the test should the run not
// finish in a few seconds, as when steps wait on each other for good.
func applyWithin(t *testing.T, p *engine.Pipeline, rec *recorder, opts engine.Options) engine.Report {
	t.Helper()
	done := make(chan engine.Report)
	go func() {
		report, _ := p.Apply(t.Context(), rec, opts)
		done <- report
	}()
	select {
	case report := <-done:
		return report
	case <-time.After(5 * time.Second):
		t.Fatal("the run never finished: its steps wait on each other")
		return engine.Report{}
	}
}

// A step can wait partway through applying, once it has applied what it
// can, for a thing of a step that comes after it: that step, and what it
// comes after, go ahead meanwhile, even with one job, while a step after it
// that the thing's step doesn't lead up to waits for it to finish.
func TestAStepWaitsPartwayThroughApplying(t *testing.T) {
	defer engine.SetWaitPoll(time.Millisecond)()
	var mu sync.Mutex
	var order []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, what)
	}
	var synced atomic.Bool
	token := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: func(context.Context) bool { return synced.Load() }}
	notDone := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	p, err := engine.New(
		engine.Step{Name: "brew", Later: []engine.Wait{token}, Check: notDone,
			Apply: func(ctx context.Context, _ check.Result) error {
				note("brew's plain lines")
				if !engine.Await(ctx, token, "waiting for TOKEN") {
					return errors.New("TOKEN never came")
				}
				note("brew's lines needing TOKEN")
				return nil
			}},
		engine.Step{Name: "cask", Check: notDone, Apply: func(context.Context, check.Result) error { note("cask"); return nil }},
		engine.Step{Name: "sign-in", Before: []string{"secret"}, Check: notDone, Apply: func(context.Context, check.Result) error { note("sign-in"); return nil }},
		engine.Step{Name: "secret", After: []string{"brew", "cask"}, Check: notDone,
			Apply: func(context.Context, check.Result) error { note("secret"); synced.Store(true); return nil }},
		engine.Step{Name: "mise", After: []string{"brew"}, Check: notDone, Apply: func(context.Context, check.Result) error { note("mise"); return nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	report := applyWithin(t, p, rec, engine.Options{Jobs: 1})
	if got := report.Results["brew"]; got.State == check.Failed {
		t.Errorf("brew = %+v, want it applied whole", got)
	}
	before := func(a, b string) bool {
		i, j := slices.Index(order, a), slices.Index(order, b)
		return i >= 0 && i < j
	}
	inOrder := before("brew's plain lines", "secret") && before("cask", "secret") && before("sign-in", "secret") &&
		before("secret", "brew's lines needing TOKEN") && before("brew's lines needing TOKEN", "mise")
	if !inOrder {
		t.Errorf("applied in the order %q: want brew's plain lines, then what TOKEN's step comes after and it, then brew's lines needing TOKEN, then what comes after brew alone", order)
	}
	var said bool
	for _, e := range rec.events {
		if d, ok := e.(event.Doing); ok && d.Step == "brew" && d.Says == "waiting for TOKEN" {
			said = true
		}
	}
	if !said {
		t.Error("brew didn't say what it waited for")
	}
}

// Looking whether a wait's thing is in place is a check, whichever step
// waits and however far it's got applying, and outside a run: what the
// commands it runs print, as Homebrew's listings, isn't shown as the step's
// changing things.
func TestAWaitLooksAsACheckDoes(t *testing.T) {
	defer engine.SetWaitPoll(time.Millisecond)()
	var synced, changing atomic.Bool
	var looks atomic.Int32
	look := func(ctx context.Context) bool {
		looks.Add(1)
		if event.Changing(ctx) {
			changing.Store(true)
		}
		return synced.Load()
	}
	token := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: look}
	notDone := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	p, err := engine.New(
		engine.Step{Name: "brew", Later: []engine.Wait{token}, Check: notDone,
			Apply: func(ctx context.Context, _ check.Result) error {
				if !engine.Await(ctx, token, "waiting for TOKEN") {
					return errors.New("TOKEN never came")
				}
				return nil
			}},
		engine.Step{Name: "sign-in", Waits: []engine.Wait{token}, Check: notDone, Apply: func(context.Context, check.Result) error { return nil }},
		engine.Step{Name: "secret", Check: notDone, Apply: func(context.Context, check.Result) error { synced.Store(true); return nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	applyWithin(t, p, &recorder{}, engine.Options{Jobs: 4})
	engine.Await(event.WithChanging(t.Context()), token, "")
	if looks.Load() < 3 || changing.Load() {
		t.Errorf("looked %d times, as a step changing things: %v; want each look a check's", looks.Load(), changing.Load())
	}
}

// A wait partway through applying ends when its thing's step finishes
// without it, and says it didn't come; a wait for a step itself comes once
// that step has finished, however it stands. Outside a run, nothing's
// waited for.
func TestAwait(t *testing.T) {
	defer engine.SetWaitPoll(time.Millisecond)()
	never := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: func(context.Context) bool { return false }}
	theStep := engine.Wait{Step: "secret"}
	var came []bool
	p, err := engine.New(
		engine.Step{Name: "brew", Later: []engine.Wait{never, theStep}, Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(ctx context.Context, _ check.Result) error {
				came = append(came, engine.Await(ctx, never, "waiting for TOKEN"), engine.Await(ctx, theStep, "waiting for secret"))
				return nil
			}},
		engine.Step{Name: "secret", After: []string{"brew"}, Check: failing("1Password doesn't answer")},
	)
	if err != nil {
		t.Fatal(err)
	}
	applyWithin(t, p, &recorder{}, engine.Options{Jobs: 4})
	if !slices.Equal(came, []bool{false, true}) {
		t.Errorf("came = %v, want TOKEN not, the step itself once it finished", came)
	}
	if engine.Await(t.Context(), never, "") || !engine.Await(t.Context(), theStep, "") {
		t.Error("outside a run, Await waited, or didn't say what's in place")
	}
}

// A step waiting for a thing gives its job up: one job runs the step
// putting the thing in place, wherever the waiting step is in the order,
// and a wait for a thing of a step the run doesn't take ends at once.
func TestAWaitingStepGivesItsJobUp(t *testing.T) {
	defer engine.SetWaitPoll(time.Millisecond)()
	var installed atomic.Bool
	app := engine.Wait{Step: "cask", Thing: "app", Ready: func(context.Context) bool { return installed.Load() }}
	signIn := func(name string) engine.Step {
		return engine.Step{Name: name, Waits: []engine.Wait{app}, Check: func(context.Context) check.Result { return check.Result{State: check.Attention} }}
	}
	p, err := engine.New(
		signIn("first"), signIn("second"),
		engine.Step{Name: "cask", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(context.Context, check.Result) error { installed.Store(true); return nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	report := applyWithin(t, p, &recorder{}, engine.Options{Jobs: 1})
	for _, name := range []string{"first", "second"} {
		if got := report.Results[name]; got.State != check.Attention {
			t.Errorf("%s = %+v, want it checked once the app was in", name, got)
		}
	}
	installed.Store(false)
	report = applyWithin(t, p, &recorder{}, engine.Options{Jobs: 1, Only: []string{"first"}})
	if got := report.Results["first"]; got.State != check.Deferred || got.Reason != "needs app, which isn't installed" {
		t.Errorf("first, alone = %+v, want it deferred at once: cask isn't run", got)
	}
}

// A thing its step says it's putting in place isn't there for a step
// waiting on it, whatever a look finds, till the step says it's in (Put):
// a cask with an installer is listed once staged, before it's installed.
// A wait's thing is one by its last part. Outside a run, they do nothing.
func TestAThingBeingPutInPlaceIsntThereYet(t *testing.T) {
	defer engine.SetWaitPoll(time.Millisecond)()
	var listed, put, early atomic.Bool
	arq := engine.Wait{Step: "cask", Thing: "arq", Ready: func(context.Context) bool { return listed.Load() }}
	p, err := engine.New(
		engine.Step{Name: "arq", Waits: []engine.Wait{arq}, Check: func(context.Context) check.Result {
			early.Store(!put.Load())
			return check.Result{State: check.OK}
		}},
		engine.Step{Name: "cask", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(ctx context.Context, _ check.Result) error {
				defer engine.Putting(ctx, []string{"homebrew/cask/arq"})()
				listed.Store(true)
				engine.Changed(ctx)
				time.Sleep(30 * time.Millisecond)
				put.Store(true)
				engine.Put(ctx, "homebrew/cask/arq")
				return nil
			}},
	)
	if err != nil {
		t.Fatal(err)
	}
	applyWithin(t, p, &recorder{}, engine.Options{})
	if early.Load() {
		t.Error("arq was checked once its cask was listed, before the install said it was in")
	}
	engine.Putting(t.Context(), []string{"arq"})()
	engine.Put(t.Context(), "arq")
}

// A step waiting for a person gives its job up (Release): one job runs the
// rest meanwhile, and the run doesn't go quiet, as the person may put in
// place what another step waits for. Outside a run, Release does nothing.
func TestAStepWaitingForAPersonGivesItsJobUp(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	var signedIn atomic.Bool
	looked, ranOther := make(chan struct{}), make(chan struct{})
	var once sync.Once
	op := engine.Wait{Thing: "op", Ready: func(context.Context) bool {
		once.Do(func() { close(looked) })
		return signedIn.Load()
	}}
	attention := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	p, err := engine.New(
		engine.Step{Name: "sign-in", Check: attention, Apply: func(ctx context.Context, _ check.Result) error {
			back := engine.Release(ctx)
			<-ranOther
			<-looked
			signedIn.Store(true)
			engine.Changed(ctx)
			back()
			return nil
		}},
		engine.Step{Name: "other", Check: attention, Apply: func(context.Context, check.Result) error { close(ranOther); return nil }},
		engine.Step{Name: "secret", Waits: []engine.Wait{op}, Check: attention},
	)
	if err != nil {
		t.Fatal(err)
	}
	report := applyWithin(t, p, &recorder{}, engine.Options{Jobs: 1})
	if got := report.Results["secret"]; got.State != check.Attention {
		t.Errorf("secret = %+v, want it checked once op came: the run never went quiet while the sign-in waited", got)
	}
	engine.Release(t.Context())()
}

// sinkFunc is a sink that hands each event to the func.
type sinkFunc func(event.Event)

func (f sinkFunc) Emit(e event.Event) { f(e) }

// A step that gives its job up and finishes without taking it back, as one
// whose card is done, finishes without waiting for a job, while the step
// that took it is still at work. Given up again meanwhile, nothing more is
// given up, and taking that back takes nothing.
func TestAStepFinishesAway(t *testing.T) {
	gate, finished := make(chan struct{}), make(chan struct{})
	attention := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	busy := make(chan struct{})
	p, err := engine.New(
		engine.Step{Name: "card", Check: attention, Apply: func(ctx context.Context, _ check.Result) error {
			engine.Release(ctx)
			<-busy
			engine.Release(ctx)()
			return nil
		}},
		engine.Step{Name: "cask", Check: attention, Apply: func(context.Context, check.Result) error {
			close(busy)
			<-gate
			return nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	sink := sinkFunc(func(e event.Event) {
		if f, ok := e.(event.StepFinished); ok && f.Step == "card" {
			close(finished)
		}
	})
	ran := make(chan engine.Report, 1)
	go func() {
		report, _ := p.Apply(t.Context(), sink, engine.Options{Jobs: 1, Command: "apply"})
		ran <- report
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the step that gave its job up never finished while the other held it")
	}
	close(gate)
	<-ran
}

// A step that gave its job up, then waits for a thing no step puts in
// place, takes its job back first, so the run can go quiet and its wait
// end, the thing not there.
func TestAStepAwayWaitsForAThingOfNoStep(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	attention := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	never := engine.Wait{Thing: "tool", Ready: func(context.Context) bool { return false }}
	var came atomic.Bool
	p, err := engine.New(engine.Step{Name: "card", Check: attention, Apply: func(ctx context.Context, _ check.Result) error {
		engine.Release(ctx)
		came.Store(engine.Await(ctx, never, "waiting for the tool"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	applyWithin(t, p, &recorder{}, engine.Options{Jobs: 1})
	if came.Load() {
		t.Error("the tool came, though nothing put it in place")
	}
}

// A step waiting for another that can't finish till it has, as that one,
// or one it comes after, needs it, is refused: the run would wait for good.
func TestNewRefusesStepsWaitingOnEachOther(t *testing.T) {
	thing := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: func(context.Context) bool { return false }}
	tests := []struct {
		name  string
		steps []engine.Step
		want  string
	}{
		{
			name: "it needs the step waiting",
			steps: []engine.Step{
				{Name: "brew", Later: []engine.Wait{thing}, Check: ok("")},
				{Name: "secret", Needs: []string{"brew"}, Check: ok("")},
			},
			want: "step brew waits for secret, which waits on brew: secret needs it",
		},
		{
			name: "what it comes after needs the step waiting",
			steps: []engine.Step{
				{Name: "brew", Later: []engine.Wait{{Step: "secret"}}, Check: ok("")},
				{Name: "sign-in", Needs: []string{"brew"}, Check: ok("")},
				{Name: "secret", After: []string{"sign-in"}, Check: ok("")},
			},
			want: "step brew waits for secret, which waits on brew: sign-in needs it",
		},
		{
			name:  "a step that isn't one",
			steps: []engine.Step{{Name: "brew", Later: []engine.Wait{thing}, Check: ok("")}},
			want:  "step brew waits for secret, which isn't a step",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := engine.New(tt.steps...); err == nil || err.Error() != tt.want {
				t.Errorf("New() error = %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := engine.New(
		engine.Step{Name: "brew", Later: []engine.Wait{thing}, Check: ok("")},
		engine.Step{Name: "secret", After: []string{"brew"}, Check: ok("")},
	); err != nil {
		t.Errorf("a step waiting for one that comes after it was refused: %v", err)
	}
}

// A thing in place already is no wait: the step says nothing of waiting.
func TestAwaitingWhatsInPlace(t *testing.T) {
	synced := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: func(context.Context) bool { return true }}
	var came bool
	p, err := engine.New(
		engine.Step{Name: "brew", Later: []engine.Wait{synced}, Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(ctx context.Context, _ check.Result) error {
				came = engine.Await(ctx, synced, "waiting for TOKEN")
				return nil
			}},
		engine.Step{Name: "secret", After: []string{"brew"}, Check: ok("")},
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	applyWithin(t, p, rec, engine.Options{Jobs: 4})
	if !came {
		t.Error("Await() = false, want TOKEN come")
	}
	for _, e := range rec.events {
		if d, ok := e.(event.Doing); ok {
			t.Errorf("brew said %q: want nothing said of waiting", d.Says)
		}
	}
}

// A step waiting for a thing looks again as soon as the step putting it in
// place says it may be, while that step goes on: not at its next look,
// which may be long after. Outside a run, saying so does nothing.
func TestAWaitWakesWhenToldOfAChange(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	var in atomic.Bool
	signed := make(chan struct{})
	var sawSigned atomic.Bool
	p, err := engine.New(
		engine.Step{Name: "cask", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(ctx context.Context, _ check.Result) error {
				in.Store(true)
				engine.Changed(ctx)
				select {
				case <-signed:
					sawSigned.Store(true)
				case <-time.After(3 * time.Second):
				}
				return nil
			}},
		engine.Step{Name: "sign-in", Waits: []engine.Wait{{Step: "cask", Thing: "1password", Ready: func(context.Context) bool { return in.Load() }}},
			Check: func(context.Context) check.Result {
				close(signed)
				return check.Result{State: check.OK}
			}},
	)
	if err != nil {
		t.Fatal(err)
	}
	report := applyWithin(t, p, &recorder{}, engine.Options{Jobs: 4})
	if got := report.Results["sign-in"]; got.State != check.OK || !sawSigned.Load() {
		t.Errorf("sign-in = %+v, checked while cask went on: %v; want it checked once cask said 1password may be in", got, sawSigned.Load())
	}
	engine.Changed(t.Context())
}

// Steps each waiting, partway through applying, for a thing of the other's
// that isn't among their Later, never wait for good, whichever waits first,
// and though one of the things never comes: the one waited on first takes
// the other as done.
func TestStepsAwaitingEachOthersThingsNeverWaitForGood(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	for _, first := range []string{"brew", "cask"} {
		t.Run(first+" first", func(t *testing.T) {
			var mise atomic.Bool
			var mu sync.Mutex
			var came []string
			note := func(what string) {
				mu.Lock()
				defer mu.Unlock()
				came = append(came, what)
			}
			notDone := func(context.Context) check.Result { return check.Result{State: check.Attention} }
			brew := engine.Step{Name: "brew", Check: notDone, Apply: func(ctx context.Context, _ check.Result) error {
				mise.Store(true)
				engine.Changed(ctx)
				if !engine.Await(ctx, engine.Wait{Step: "cask", Thing: "1password", Ready: func(context.Context) bool { return false }}, "waiting for Homebrew casks") {
					note("brew without 1password")
				}
				return nil
			}}
			cask := engine.Step{Name: "cask", Check: notDone, Apply: func(ctx context.Context, _ check.Result) error {
				// 1password's install failed.
				engine.Changed(ctx)
				if engine.Await(ctx, engine.Wait{Step: "brew", Thing: "mise", Ready: func(context.Context) bool { return mise.Load() }}, "waiting for Homebrew formulae") {
					note("cask with mise")
				}
				return nil
			}}
			steps := []engine.Step{brew, cask}
			if first == "cask" {
				steps = []engine.Step{cask, brew}
			}
			p, err := engine.New(steps...)
			if err != nil {
				t.Fatal(err)
			}
			applyWithin(t, p, &recorder{}, engine.Options{Jobs: 1})
			slices.Sort(came)
			if want := []string{"brew without 1password", "cask with mise"}; !slices.Equal(came, want) {
				t.Errorf("came %q, want %q", came, want)
			}
		})
	}
}

// A step waiting for a thing of another's, which comes to wait for a
// thing of a step that comes after the first, is taken as done by the
// other: it stops waiting at once, rather than at its next look, and what
// comes after it goes on.
func TestAWaitEndsAsSoonAsItsFreed(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	notDone := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	never := func(context.Context) bool { return false }
	var came atomic.Bool
	rec := &recorder{}
	p, err := engine.New(
		engine.Step{Name: "brew", Check: notDone, Apply: func(ctx context.Context, _ check.Result) error {
			came.Store(engine.Await(ctx, engine.Wait{Step: "cask", Thing: "1password", Ready: never}, "waiting for Homebrew casks"))
			return nil
		}},
		engine.Step{Name: "cask", Check: notDone, Apply: func(ctx context.Context, _ check.Result) error {
			if !rec.said("brew", "waiting for Homebrew casks") {
				return errors.New("brew never waited")
			}
			engine.Await(ctx, engine.Wait{Step: "secret", Thing: "TOKEN", Ready: never}, "waiting for TOKEN")
			return nil
		}},
		engine.Step{Name: "secret", After: []string{"brew"}, Check: ok("")},
	)
	if err != nil {
		t.Fatal(err)
	}
	report := applyWithin(t, p, rec, engine.Options{Jobs: 4})
	if came.Load() || report.Results["secret"].State != check.OK || report.Results["cask"].State == check.Failed {
		t.Errorf("brew's wait came %v, secret = %+v: want brew done waiting without 1password, then secret checked", came.Load(), report.Results["secret"])
	}
}

// installedWith is a check that stands ok once there, as a command its
// step runs is.
func installedWith(there *atomic.Bool) func(context.Context) check.Result {
	return func(context.Context) check.Result {
		if there.Load() {
			return check.Result{State: check.OK}
		}
		return check.Result{State: check.Attention}
	}
}

// A step waiting for a thing no step in particular puts in place, as a
// command it runs, gives its job up, and waits while another step is at
// work: it's checked once the thing's there, as soon as that step says it
// may be, or finishes, not at its next look.
func TestAStepWaitsForAThingOfNoStepWhileOthersWork(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	for _, tt := range []struct {
		name string
		says bool
		jobs int
	}{
		{"said by the step at work", true, 2},
		{"as that step finishes, with one job", false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var there atomic.Bool
			checked := make(chan struct{})
			var sawChecked atomic.Bool
			rec := &recorder{}
			p, err := engine.New(
				engine.Step{Name: "npm", Waits: []engine.Wait{{Thing: "npm", Ready: func(context.Context) bool { return there.Load() }}},
					Check: func(context.Context) check.Result {
						close(checked)
						return installedWith(&there)(context.Background())
					}},
				engine.Step{Name: "mise", Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
					Apply: func(ctx context.Context, _ check.Result) error {
						if !rec.said("npm", "waiting for npm") {
							return errors.New("npm never waited")
						}
						// Long enough for a run taken as quiet to have ended
						// npm's wait.
						time.Sleep(50 * time.Millisecond)
						there.Store(true)
						if tt.says {
							engine.Changed(ctx)
							select {
							case <-checked:
								sawChecked.Store(true)
							case <-time.After(3 * time.Second):
							}
						}
						return nil
					}},
			)
			if err != nil {
				t.Fatal(err)
			}
			report := applyWithin(t, p, rec, engine.Options{Jobs: tt.jobs})
			if got := report.Results["npm"]; got.State != check.OK || tt.says && !sawChecked.Load() {
				t.Errorf("npm = %+v, checked while mise went on: %v; want it checked once npm was there", got, sawChecked.Load())
			}
			if got := report.Results["mise"]; got.State == check.Failed {
				t.Errorf("mise = %+v", got)
			}
		})
	}
}

// A wait for a thing no step in particular puts in place ends once nothing
// at work in the run could put it there: the step isn't applied, deferred,
// saying what isn't there, unless it stands ok; its check failed, as a
// script calling what isn't there fails, it's failed, saying what isn't
// there first. Steps each waiting so both end.
func TestAWaitForAThingOfNoStepEndsOnceTheRunsQuiet(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	never := func(context.Context) bool { return false }
	for _, tt := range []struct {
		name  string
		check check.Result
		want  check.Result
	}{
		{"not done", check.Result{State: check.Attention}, check.Result{State: check.Deferred, Reason: "needs npm, which isn't there yet"}},
		{"done anyway", check.Result{State: check.OK, Items: []check.Item{{ID: "npm:quiet", Action: "remove"}}}, check.Result{State: check.OK}},
		{"its check failed, as a script calling npm does", check.Result{State: check.Failed, Reason: "run: line 3: npm: command not found"}, check.Result{State: check.Failed, Reason: "needs npm, which isn't there yet; run: line 3: npm: command not found"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var applied atomic.Bool
			p, err := engine.New(
				engine.Step{Name: "npm", Waits: []engine.Wait{{Thing: "npm", Ready: never}},
					Check: func(context.Context) check.Result { return tt.check },
					Apply: func(context.Context, check.Result) error { applied.Store(true); return nil }},
				engine.Step{Name: "mcp", Waits: []engine.Wait{{Thing: "claude", Ready: never}},
					Check: func(context.Context) check.Result { return check.Result{State: check.Attention} }},
				engine.Step{Name: "mise", Check: ok("")},
			)
			if err != nil {
				t.Fatal(err)
			}
			report := applyWithin(t, p, &recorder{}, engine.Options{Jobs: 1})
			if got := report.Results["npm"]; got.State != tt.want.State || got.Reason != tt.want.Reason {
				t.Errorf("npm = %+v, want %+v", got, tt.want)
			}
			if got := report.Results["mcp"]; got.State != check.Deferred || got.Reason != "needs claude, which isn't there yet" {
				t.Errorf("mcp = %+v, want it deferred too", got)
			}
			if applied.Load() {
				t.Error("npm was applied, though npm never came")
			}
		})
	}
}

// A check waits for nothing: a step whose thing isn't there is checked as
// it stands.
func TestACheckWaitsForNoThingOfNoStep(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	var asked atomic.Bool
	p, err := engine.New(engine.Step{Name: "npm", Waits: []engine.Wait{{Thing: "npm", Ready: func(context.Context) bool { asked.Store(true); return false }}},
		Check: func(context.Context) check.Result { return check.Result{State: check.Attention} }})
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Check(t.Context(), &recorder{}, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Results["npm"]; got.State != check.Attention || asked.Load() {
		t.Errorf("npm = %+v, npm looked for: %v; want it checked as it stands", got, asked.Load())
	}
}

// A step waiting to go on, partway through applying, once what it waits for
// has come, keeps the run from going quiet: a step waiting for a thing of
// no step that it then puts in place gets it.
func TestAStepGoingOnKeepsTheRunFromGoingQuiet(t *testing.T) {
	defer engine.SetWaitPoll(time.Hour)()
	var synced, there atomic.Bool
	token := engine.Wait{Step: "secret", Thing: "TOKEN", Ready: func(context.Context) bool { return synced.Load() }}
	notDone := func(context.Context) check.Result { return check.Result{State: check.Attention} }
	rec := &recorder{}
	p, err := engine.New(
		engine.Step{Name: "brew", Later: []engine.Wait{token}, Check: notDone, Apply: func(ctx context.Context, _ check.Result) error {
			if !engine.Await(ctx, token, "waiting for TOKEN") {
				return errors.New("TOKEN never came")
			}
			there.Store(true)
			return nil
		}},
		engine.Step{Name: "npm", Waits: []engine.Wait{{Thing: "npm", Ready: func(context.Context) bool { return there.Load() }}}, Check: installedWith(&there)},
		engine.Step{Name: "secret", After: []string{"brew"}, Check: notDone, Apply: func(context.Context, check.Result) error {
			if !rec.said("npm", "waiting for npm") {
				return errors.New("npm never waited")
			}
			synced.Store(true)
			return nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	report := applyWithin(t, p, rec, engine.Options{Jobs: 1})
	if got := report.Results["npm"]; got.State != check.OK {
		t.Errorf("npm = %+v, want it checked once brew, going on, put npm there", got)
	}
}

// A step's reason says what a command that failed said, never the command:
// the last line of its standard error, or its program and how it exited
// when it said nothing; what the error wraps it in stays. Each of several
// joined says so.
func TestReason(t *testing.T) {
	script := &runner.ExitError{Command: "osascript -l JavaScript -e 'function run() {\n  return 1;\n}'", Code: 1, Stderr: "execution error: Error: AppleEvent timed out. (-1712)"}
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"what it said", script, "execution error: Error: AppleEvent timed out. (-1712)"},
		{"wrapped", fmt.Errorf("couldn't install 9 of 9: %w", &runner.ExitError{Command: "sudo -n mas install 1 2", Code: 1, Stderr: "sudo: a password is required"}), "couldn't install 9 of 9: sudo: a password is required"},
		{"saying nothing", fmt.Errorf("couldn't install jq: %w", &runner.ExitError{Command: "/opt/homebrew/bin/brew install --formula jq", Code: 1}), "couldn't install jq: brew exited 1"},
		{"its program quoted", &runner.ExitError{Command: "'/Users/someone/My Steps/run' apply", Code: 2}, "run exited 2"},
		{"several joined", fmt.Errorf("couldn't install gh-a, gh-b: %w", errors.Join(
			&runner.ExitError{Command: "gh extension install owner/gh-a", Code: 1, Stderr: "no such repository"},
			fmt.Errorf("gh-b: %w", &runner.ExitError{Command: "gh extension install owner/gh-b", Code: 1}),
		)), "couldn't install gh-a, gh-b: no such repository\ngh-b: gh exited 1"},
		{"no command", errors.New("no such file"), "no such file"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := engine.Reason(tt.err); got != tt.want {
				t.Errorf("Reason() = %q, want %q", got, tt.want)
			}
		})
	}
}

// A step that fails says which phase it failed in: its check, before or
// after applying, or its apply; one that doesn't fail says none.
func TestAFailedStepSaysItsPhase(t *testing.T) {
	failing := func(context.Context) check.Result {
		return check.Result{State: check.Failed, Reason: "not a git repository"}
	}
	var fixed atomic.Bool
	p, err := engine.New(
		engine.Step{Name: "sync", Check: failing},
		engine.Step{Name: "silent", Check: func(context.Context) check.Result { return check.Result{} }},
		engine.Step{
			Name:  "tool",
			Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
			Apply: func(context.Context, check.Result) error { return errors.New("it broke") },
		},
		engine.Step{
			Name: "after",
			Check: func(ctx context.Context) check.Result {
				if fixed.Load() {
					return failing(ctx)
				}
				return check.Result{State: check.Attention}
			},
			Apply: func(context.Context, check.Result) error {
				fixed.Store(true)
				return nil
			},
		},
		engine.Step{Name: "fine", Check: func(context.Context) check.Result { return check.Result{State: check.OK} }},
	)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Apply(t.Context(), &recorder{}, engine.Options{Command: "apply"})
	if err != nil {
		t.Fatal(err)
	}
	for step, want := range map[string]check.Phase{"sync": check.Checking, "silent": check.Checking, "tool": check.Applying, "after": check.Checking, "fine": ""} {
		if got := report.Results[step].Phase; got != want {
			t.Errorf("%s's phase = %q, want %q", step, got, want)
		}
	}
}

// A step whose apply fails on a command stands failed saying what the
// command said, not the command.
func TestAFailedApplySaysWhatTheCommandSaid(t *testing.T) {
	step := engine.Step{
		Name:  "mas",
		Check: func(context.Context) check.Result { return check.Result{State: check.Attention} },
		Apply: func(context.Context, check.Result) error {
			return fmt.Errorf("couldn't install 2 of 2: %w", &runner.ExitError{Command: "sudo -n mas install 1 2", Code: 1, Stderr: "sudo: a password is required"})
		},
	}
	p, err := engine.New(step)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Apply(t.Context(), &recorder{}, engine.Options{Command: "apply"})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Results["mas"]; got.State != check.Failed || got.Reason != "couldn't install 2 of 2: sudo: a password is required" {
		t.Errorf("mas = %+v, want it failed saying what sudo said", got)
	}
}

// What's ahead of a step is what a run has in place by the time it applies:
// what it needs and comes after, whole, and what was ahead of those, with
// what they waited for partway; the things of steps it waits for, what was
// ahead of those steps, and what those things wait for; the things no step
// puts in place, last; but never its own partway waits, unless it waits for
// them first, nor a thing of a step ahead whole, unless it's surer. What a
// step it comes after waited for is only through that step.
func TestAhead(t *testing.T) {
	there := func(context.Context) bool { return true }
	thing := func(step, name string) engine.Wait { return engine.Wait{Step: step, Thing: name, Ready: there} }
	run := []engine.Step{
		{Name: "homebrew", Check: ok("")},
		{Name: "sign-in", Check: ok("")},
		{Name: "secret", Later: []engine.Wait{{Step: "sign-in"}}, Check: ok("")},
		{Name: "cask", Needs: []string{"homebrew"}, Check: ok("")},
		{Name: "npm", Waits: []engine.Wait{{Thing: "npm", Ready: there}}, Check: ok("")},
		{Name: "prefs", After: []string{"cask"}, Check: ok("")},
		{Name: "git", After: []string{"secret"}, Check: ok("")},
		{Name: "uses-app", Waits: []engine.Wait{thing("cask", "app")}, Check: ok("")},
		{Name: "drives-app", After: []string{"prefs"}, Waits: []engine.Wait{thing("cask", "app")}, Check: ok("")},
		{Name: "early", Before: []string{"uses-app"}, Check: ok("")},
		{Name: "token", Later: []engine.Wait{thing("secret", "TOKEN")}, Check: ok("")},
		{Name: "after-npm", After: []string{"npm"}, Check: ok("")},
		{Name: "private", Waits: []engine.Wait{thing("cask", "private")}, Check: ok("")},
		{Name: "alone", Check: ok("")},
	}
	p, err := engine.New(run...)
	if err != nil {
		t.Fatal(err)
	}
	holds := engine.Holds{
		First: func(step string) []engine.Wait {
			if step == "token" {
				return []engine.Wait{thing("secret", "TOKEN")}
			}
			return nil
		},
		Gates: func(step, name string) []engine.Wait {
			switch {
			case step == "secret":
				return []engine.Wait{{Step: "sign-in"}}
			case step == "cask" && name == "private":
				return []engine.Wait{thing("secret", "TOKEN")}
			}
			return nil
		},
	}
	shown := func(ahead []engine.Prior) []string {
		var out []string
		for _, w := range ahead {
			name := strings.Trim(w.Step+":"+w.Thing, ":")
			if w.Through != "" {
				name += " (through " + w.Through + ")"
			}
			out = append(out, name)
		}
		return out
	}
	tests := []struct {
		target engine.Wait
		holds  engine.Holds
		want   []string
	}{
		{target: engine.Wait{Step: "alone"}, holds: holds},
		{target: engine.Wait{Step: "cask"}, holds: holds, want: []string{"homebrew"}},
		{target: engine.Wait{Step: "prefs"}, holds: holds, want: []string{"homebrew (through cask)", "cask"}},
		{target: engine.Wait{Step: "git"}, holds: holds, want: []string{"sign-in (through secret)", "secret"}},
		{target: engine.Wait{Step: "secret"}, holds: holds},
		{target: engine.Wait{Step: "uses-app"}, holds: holds, want: []string{"homebrew", "cask:app", "early"}},
		{target: engine.Wait{Step: "drives-app"}, holds: holds, want: []string{"homebrew", "cask (through prefs)", "cask:app", "prefs"}},
		{target: engine.Wait{Step: "token"}, want: nil},
		{target: engine.Wait{Step: "token"}, holds: holds, want: []string{"sign-in", "secret:TOKEN"}},
		{target: engine.Wait{Step: "secret", Thing: "TOKEN"}, holds: holds, want: []string{"sign-in"}},
		{target: engine.Wait{Step: "private"}, holds: holds, want: []string{"homebrew", "sign-in", "secret:TOKEN", "cask:private"}},
		{target: engine.Wait{Step: "npm"}, holds: holds, want: []string{"npm"}},
		{target: engine.Wait{Step: "after-npm"}, holds: holds, want: []string{"npm", "npm (through npm)"}},
	}
	for _, tt := range tests {
		if got := shown(p.Ahead(tt.target, tt.holds)); !slices.Equal(got, tt.want) {
			t.Errorf("ahead of %s = %q, want %q", strings.Trim(tt.target.Step+":"+tt.target.Thing, ":"), got, tt.want)
		}
	}
}
