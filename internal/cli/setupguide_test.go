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

// kit setup takes nothing but help: given an argument or a flag, as kit
// init's, it fails, saying kit setup prints the guide and kit init sets the
// Mac up, with its flags.
func TestSetupGivenWhatKitInitTakes(t *testing.T) {
	const says = "kit setup prints the agent's guide to setting this Mac up, and takes nothing; kit init sets this Mac up, with --create, --join, --mac and the rest of its flags (kit init --help)\n"
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--create", "kit-config", "--mac", "laptop"}, "kit: unknown flag: --create: " + says},
		{[]string{"--no-apply"}, "kit: unknown flag: --no-apply: " + says},
		{[]string{"now"}, "kit: kit setup was given now: " + says},
	} {
		w := newWorld(t, nil)
		out, errOut, code := w.run(t, append([]string{"setup"}, tt.args...)...)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, tt.want) {
			t.Errorf("kit setup %s printed %q, %q, exit %d; want exit 2 and %q", strings.Join(tt.args, " "), out, errOut, code, tt.want)
		}
	}
	w := newWorld(t, nil)
	wantJSON := "{\n  \"schema\": 1,\n  \"error\": \"kit setup prints text; it takes no --json: " + strings.TrimSuffix(says, "\n") + "\",\n  \"exit\": 2\n}\n"
	if out, errOut, code := w.run(t, "setup", "--json"); code != 2 || out != wantJSON || errOut != "" {
		t.Errorf("kit setup --json printed %q, %q, exit %d; want exit 2 and %q", out, errOut, code, wantJSON)
	}
	if out, _, code := w.run(t, "setup", "--help"); code != 0 || !strings.Contains(out, "Print the guide for an agent") {
		t.Errorf("kit setup --help printed %q, exit %d; want its help", out, code)
	}
}
