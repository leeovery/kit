package cli_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/status"
)

// Each job runs from the folder of the declarations file declaring it, so
// a line can name a script of its own folder by a relative path.
func TestJobsRunFromTheirFolders(t *testing.T) {
	w := laptopWorld(t)
	w.writeSection(t, "shared", "hourly", "sweep -- jobs/sweep\n")
	w.writeSection(t, "laptop", "nightly", "go-cache -- nice -n 10 jobs/go-cache\n")
	w.fake.On("jobs/sweep")
	w.fake.On("nice", "-n", "10", "jobs/go-cache")
	w.run(t, "nightly")
	want := map[string]string{"jobs/sweep": "shared", "nice": "laptop"}
	for _, c := range w.fake.Commands() {
		if scope, ok := want[c.Name]; ok {
			if dir := filepath.Join(w.home, ".config", "kit", scope); c.Dir != dir {
				t.Errorf("%s ran in %q, want %q", c, c.Dir, dir)
			}
			delete(want, c.Name)
		}
	}
	if len(want) > 0 {
		t.Errorf("never ran %v", want)
	}
}

// A check just added runs from the folder it's declared in.
func TestACheckAddedRunsFromItsFolder(t *testing.T) {
	w := laptopWorld(t)
	w.fake.On("checks/disk")
	w.expectSync(t, []string{"shared/declarations"}, "kit check add disk (laptop)")
	w.run(t, "check", "add", "disk", "--shared", "--", "checks/disk")
	dir := filepath.Join(w.home, ".config", "kit", "shared")
	if !slices.ContainsFunc(w.fake.Commands(), func(c runner.Command) bool { return c.Name == "checks/disk" && c.Dir == dir }) {
		t.Errorf("ran %+v, want checks/disk run in %s", w.fake.Commands(), dir)
	}
}

// A job or check naming a file in another Mac's folder, or a removed Mac's,
// needs attention, saying the line and what it could say instead, in kit
// status and its JSON: it still runs.
func TestStatusFlagsALineInAnotherMacsFolder(t *testing.T) {
	w := laptopWorld(t)
	w.writeSection(t, "laptop", "nightly", "go-cache -- nice -n 10 ~/.config/kit/studio/jobs/go-cache\n")
	w.writeSection(t, "laptop", "checks", "disk -- ~/.config/kit/old/checks/disk\n")
	w.fake.On(filepath.Join(w.home, ".config", "kit", "old", "checks", "disk"))
	w.write(t, filepath.Join(".config", "kit", "laptop", "jobs", "go-cache"), "")
	out, _, code := w.run(t, "status", "nightly", "checks")
	for _, want := range []string{
		"nightly problem go-cache: studio/jobs/go-cache is in another Mac's folder (laptop/declarations:5 can say jobs/go-cache, the copy at laptop/jobs/go-cache)\n",
		"checks attention 1 check, passing\nchecks problem disk: old/checks/disk is in another Mac's folder (copy it to laptop/checks/disk, then laptop/declarations:8 can say checks/disk)\n",
	} {
		if !strings.Contains(out, want) || code != 0 {
			t.Errorf("kit status printed\n%s exit %d; want it to hold\n%s", out, code, want)
		}
	}
	out, _, _ = w.run(t, "status", "nightly", "checks", "--json")
	var doc status.Document
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range doc.Steps {
		for _, it := range s.Items {
			ids[it.ID] = true
		}
	}
	for _, id := range []string{"nightly:nightly:go-cache:studio/jobs/go-cache", "checks:disk:old/checks/disk"} {
		if !ids[id] {
			t.Errorf("kit status --json holds items %v, want %s", ids, id)
		}
	}
}
