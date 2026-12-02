package cli_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/runner"
)

// ranAs is the command kit ran that a shell would take as command, the
// last time it ran it.
func ranAs(t *testing.T, w *world, command string) runner.Command {
	t.Helper()
	for _, c := range slices.Backward(w.fake.Commands()) {
		if c.String() == command {
			return c
		}
	}
	t.Fatalf("%s didn't run: ran %q", command, w.fake.Calls())
	return runner.Command{}
}

// What fails inside a section held for a secret never says the secret,
// whole or cut short, on the screen, in the run's log or in kit's state:
// Homebrew's update failing, logged as something to look at; two taps'
// installs failing together, their errors joined; and Homebrew's cache not
// found, for the casks it adopts.
func TestASecretIsHiddenInWhatAHeldInstallSays(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script func(w *world)
		// failed is the command that failed, run with the secret set.
		failed string
		want   string
	}{
		{"brew update failing", func(w *world) {
			// Nothing installs before the held section, so Homebrew's update
			// runs inside its install, the secret set.
			w.writeSection(t, "laptop", "homebrew formulae", "go\n")
			w.fake.On("brew", "update", "--quiet").Exits(1).PrintsToStderr("fetching with plain-token-value\n")
		}, "brew update --quiet", "brew installed owner/private/fetcher"},
		{"two taps failing", func(w *world) {
			w.writeSection(t, "laptop", heldSection, "owner/private/fetcher\nowner/other/getter\n")
			w.fake.On("brew", "tap").Prints("owner/tap\n")
			w.fake.On("brew", "tap", "owner/other")
			w.fake.On("brew", "install", "--formula", "owner/private/fetcher").Exits(1).PrintsToStderr(cutShort + "\n")
			w.fake.On("brew", "install", "--formula", "owner/other/getter").Exits(1).PrintsToStderr("first\n" + cutShort + "\n")
		}, "brew install --formula owner/other/getter", "refused xxx"},
		{"Homebrew's cache not found", func(w *world) {
			w.writeSection(t, "laptop", "homebrew formulae", "go\n")
			w.writeSection(t, "laptop", "homebrew casks --secret TOKEN", "zoom\n")
			w.fake.On("brew", "--cache").Exits(1).PrintsToStderr("cache refused plain-token-value\n")
			w.fake.On("brew", "info", "--json=v2", "--cask", "zoom").Prints(`{"formulae": [], "casks": [{"token": "zoom", "full_token": "zoom", "old_tokens": [], "artifacts": [{"app": ["zoom.us.app"]}]}]}`)
			w.fake.On("brew", "install", "--cask", "zoom")
		}, "brew --cache", "cask "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := heldWorld(t)
			w.write(t, ".secrets.zsh", "# Written by kit.\nexport TOKEN='plain-token-value'\n")
			tc.script(w)
			out, errOut, _ := w.run(t, "apply")
			if got := tokens(ranAs(t, w, tc.failed).Env); !slices.Equal(got, []string{"plain-token-value"}) {
				t.Errorf("%s ran with TOKEN set to %d values, want the synced one", tc.failed, len(got))
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("kit apply printed\n%s%s\nwant %q", out, errOut, tc.want)
			}
			keptNowhere(t, w, out+errOut, "plain-token-value")
			keptNowhere(t, w, out+errOut, cutStart)
		})
	}
}

// A copied install line run with a secret, failing with it on its last
// line, cut short, never says it.
func TestASecretIsHiddenInWhatACopiedLineSays(t *testing.T) {
	w := privateWorld(t, "404")
	w.fake.On("brew", "install", "--cask", privateCask).Exits(1).PrintsToStderr("first, plain-token-value\n" + cutShort + "\n")
	out, errOut, code := w.run(t, "brew", "install", "--cask", privateCask)
	if got := tokensOf(t, w, "brew install --cask "+privateCask); !slices.Equal(got, []string{"plain-token-value"}) {
		t.Errorf("brew install ran with the token set to %d values, want kit's own", len(got))
	}
	if !strings.Contains(out, "refused xxx") || code == 0 {
		t.Errorf("kit brew install printed\n%s%s exit %d; want it failing, saying brew refused", out, errOut, code)
	}
	keptNowhere(t, w, out+errOut, "plain-token-value")
	keptNowhere(t, w, out+errOut, cutStart)
}
