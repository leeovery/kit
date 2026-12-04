package cli_test

import (
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/guide"
)

// kit setup prints the guide to setting a Mac in use up with kit init, as
// it's built in, whether kit looks after the Mac or not, at a terminal or
// not.
func TestSetupPrintsTheGuide(t *testing.T) {
	for _, tt := range []struct {
		name     string
		world    func(t *testing.T) *world
		terminal bool
	}{
		{"no config", func(t *testing.T) *world { return newWorld(t, nil) }, false},
		{"a config", laptopWorld, false},
		{"at a terminal", laptopWorld, true},
	} {
		w := tt.world(t)
		if tt.terminal {
			w.terminal, w.environ = true, []string{"TTY_FORCE=1", "TERM=xterm-256color"}
		}
		out, errOut, code := w.run(t, "setup")
		if code != 0 || errOut != "" || out != guide.Setup() {
			t.Errorf("%s: kit setup printed\n%s%s\nexit %d, want the guide", tt.name, out, errOut, code)
		}
	}
}

// The guide kit setup prints runs kit init, and kit agent's guide points a
// Mac in use there.
func TestSetupGuideIsKitInits(t *testing.T) {
	if !strings.Contains(guide.Setup(), "`kit init --json`") {
		t.Errorf("kit setup's guide doesn't run kit init --json")
	}
	if !strings.Contains(guide.Main(), "is set up\nwith `kit init`: `kit setup` prints how.") {
		t.Errorf("kit agent's guide doesn't point a Mac in use at kit init and kit setup")
	}
}

// kit setup takes no arguments.
func TestSetupTakesNoArguments(t *testing.T) {
	w := newWorld(t, nil)
	if out, _, code := w.run(t, "setup", "now"); code != 2 || out != "" {
		t.Errorf("kit setup now printed %q, exit %d; want exit 2", out, code)
	}
}
