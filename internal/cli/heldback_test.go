package cli_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/logs"
	"github.com/leeovery/kit/internal/steps"
)

// itemOf is the item of res called name, if it has one.
func itemOf(res check.Result, name string) (check.Item, bool) {
	i := slices.IndexFunc(res.Items, func(it check.Item) bool { return it.Name == name })
	if i < 0 {
		return check.Item{}, false
	}
	return res.Items[i], true
}

// raised are the titles of the to-dos the run's end first listed.
func raised(records []logs.Record) []string {
	if lists := toDoLists(records); len(lists) > 0 {
		return titles(lists[0])
	}
	return nil
}

// stoodAs is how the step called step finished, as records say.
func stoodAs(t *testing.T, records []logs.Record, step string) check.Result {
	t.Helper()
	res, ok := finished(records, step)
	if !ok {
		t.Fatalf("%s never finished", step)
	}
	return res
}

// A step of your own that fails, at a terminal, holds back what comes after
// it: a step of your own --after it isn't applied, deferred saying so; a
// section's lines --after it stay missing, saying so, never installed; a
// [manual] line --after it isn't among the to-dos at the run's end. kit
// status, which applies nothing, holds nothing back. The next kit apply,
// the step done, applies, installs and raises them.
func TestAFailedStepHoldsBackWhatComesAfterIt(t *testing.T) {
	w := laptopWorld(t)
	w.writeSection(t, "laptop", "homebrew formulae --after setup", "ripgrep\n")
	w.writeSection(t, "laptop", "steps", `setup "Sets the Mac up"`+"\n"+`app "Sets the app up" --after setup`+"\n")
	w.writeSection(t, "laptop", "manual", `chrome "Open Chrome" --after setup --test test -f /c`+"\n")
	setup, app := w.stepScript(t, "laptop", "setup"), w.stepScript(t, "laptop", "app")
	f := w.fake
	f.On(setup, "check").Exits(1).Prints("not set up\n")
	f.On(setup, "apply").Exits(1).PrintsToStderr("the disk isn't there\n")
	f.On(app, "check").Exits(1).Prints("not set up\n")
	// Not done as kit looks before and after applying; done should a card
	// go up and look again, at once, so a card up by mistake comes down
	// without the test waiting.
	f.On("test", "-f", "/c").Exits(1).Then().Exits(1).Then()
	w.ended = []steps.Wait{steps.WaitToLook}
	f.On("brew", "update", "--quiet")
	w.terminal, w.size = true, [2]int{160, 64}
	// Reconcile now? Not now: the drift is laptopWorld's, not this test's.
	w.choose = func(string, []string) (int, error) { return 1, nil }

	if _, errOut, code := w.run(t, "apply"); code != 1 {
		t.Errorf("kit apply, setup failing, exit %d (%s), want 1", code, errOut)
	}
	records := w.lastLog(t)
	const why = "waits for setup, which failed"
	if got := stoodAs(t, records, "app"); got.State != check.Deferred || got.Reason != why {
		t.Errorf("app finished %+v, want it deferred: %s", got, why)
	}
	brew := stoodAs(t, records, "brew")
	if it, ok := itemOf(brew, "ripgrep"); !ok || it.Detail != why || it.Action != "" {
		t.Errorf("brew's items = %+v, want ripgrep missing: %s", brew.Items, why)
	}
	manual := stoodAs(t, records, "manual")
	if it, ok := itemOf(manual, "Open Chrome"); !ok || it.Detail != why {
		t.Errorf("the steps by hand's items = %+v, want Open Chrome not done: %s", manual.Items, why)
	}
	if got := raised(records); slices.Contains(got, "Open Chrome") || len(cards(records)) > 0 {
		t.Errorf("the to-dos at the end were %q, cards %+v: want Open Chrome held back", got, cards(records))
	}
	for _, c := range f.Calls() {
		if c == app+" apply" || c == "brew install --formula ripgrep" {
			t.Errorf("ran %q, held back", c)
		}
	}
	w.terminal = false
	if out, _, _ := w.run(t, "status"); !strings.Contains(out, "app attention not set up\n") || strings.Contains(out, "which failed") {
		t.Errorf("kit status printed\n%s\nwant app as its check finds it, nothing held back", out)
	}
	w.terminal = true

	f.On(setup, "check").Exits(1).Prints("not set up\n").Then().Prints("set up\n")
	f.On(setup, "apply")
	f.On(app, "check").Exits(1).Prints("not set up\n").Then().Prints("set up\n")
	f.On(app, "apply")
	f.On("brew", "install", "--formula", "ripgrep")
	f.On("brew", "list", "--formula", "--full-name", "-1").Prints(heldListed).Then().Prints(heldListed + "ripgrep\n")
	f.On("brew", "leaves").Prints(heldLeaves).Then().Prints(heldLeaves + "ripgrep\n")
	f.On("brew", "leaves", "--installed-on-request").Prints(heldOnRequest).Then().Prints(heldOnRequest + "ripgrep\n")
	f.On("test", "-f", "/c").Exits(1).Then()
	// A run later, its log a file of its own.
	w.now = w.now.Add(time.Hour)

	if _, errOut, code := w.run(t, "apply"); code == 2 {
		t.Fatalf("kit apply, setup done, exit 2: %s", errOut)
	}
	records = w.lastLog(t)
	if got := stoodAs(t, records, "app"); got.State != check.OK {
		t.Errorf("app finished %+v, want it applied", got)
	}
	brew = stoodAs(t, records, "brew")
	if _, ok := itemOf(brew, "ripgrep"); ok {
		t.Errorf("brew's items = %+v, want ripgrep installed", brew.Items)
	}
	if got := raised(records); !slices.Contains(got, "Open Chrome") {
		t.Errorf("the to-dos at the end were %q, want Open Chrome among them", got)
	}
	calls := strings.Join(f.Calls(), "\n")
	for _, want := range []string{app + " apply", "brew install --formula ripgrep"} {
		if !strings.Contains(calls, want) {
			t.Errorf("ran\n%s\nwant %q", calls, want)
		}
	}
}
