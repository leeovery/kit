package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/kit/internal/gh"
)

// ghTokenFile is ~/.secrets.zsh as kit writes it once gh's token is synced.
const ghTokenFile = "# Written by kit.\nexport GH_TOKEN='plain-token-value'\n"

// ghWorld is laptopWorld with a GitHub extension declared, so kit status
// runs gh for it as well as for kit-config's privacy, and gh's token
// declared in scope's [secrets] section, none when "", and ~/.secrets.zsh
// holding file, none when "".
func ghWorld(t *testing.T, scope, file string) *world {
	t.Helper()
	w := laptopWorld(t)
	w.writeSection(t, "laptop", "github extensions", "dlvhdr/gh-dash\n")
	if scope != "" {
		w.writeSection(t, scope, itemSection, gh.TokenVariable+"   GitHub/token\n")
	}
	if file != "" {
		w.write(t, ".secrets.zsh", file)
	}
	return w
}

// ghTokens are the values of gh's token cmd was given.
func ghTokens(env []string) []string {
	var values []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, gh.TokenVariable+"="); ok {
			values = append(values, v)
		}
	}
	return values
}

// Every gh command kit runs, and every git command, whose credential helper
// for GitHub is gh's, is given the GitHub token kit-config declares for
// this Mac, as kit's secrets file holds it, so gh needs no sign-in of its
// own; no other command is. Without the token declared for the Mac, or
// synced, gh and git run as they always have, whatever the file holds.
func TestGHAndGitCommandsAreGivenTheDeclaredGitHubToken(t *testing.T) {
	for _, tc := range []struct {
		name, scope, file string
		given             bool
	}{
		{"declared in the shared file", "shared", ghTokenFile, true},
		{"declared in this Mac's own", "laptop", ghTokenFile, true},
		{"declared for another Mac alone", "studio", ghTokenFile, false},
		{"declared, with no secrets file yet", "laptop", "", false},
		{"declared, not synced yet", "laptop", "# Written by kit.\nexport OTHER='other-value'\n", false},
		{"not declared", "", ghTokenFile, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := ghWorld(t, tc.scope, tc.file)
			out, errOut, _ := w.run(t, "status")
			ran := map[string]int{}
			for _, c := range w.fake.Commands() {
				values, takes := ghTokens(c.Env), c.Name == gh.Program || c.Name == "git"
				switch {
				case takes && tc.given && !slices.Equal(values, []string{"plain-token-value"}):
					t.Errorf("%s was given %d values of %s, want the synced one", c, len(values), gh.TokenVariable)
				case (!takes || !tc.given) && values != nil:
					t.Errorf("%s was given %s", c, gh.TokenVariable)
				}
				ran[c.Name]++
			}
			if ran[gh.Program] < 2 || ran["git"] == 0 {
				t.Errorf("ran %q; want gh for the extensions and kit-config's privacy, and git for kit-config", w.fake.Calls())
			}
			if tc.given {
				noSecretKept(t, w, out+errOut)
			}
		})
	}
}

// cutShort is a last line of gh's that the error it fails with cuts
// short, the cut in the token, and the start of the token the cut leaves.
var cutShort, cutStart = "refused " + strings.Repeat("x", 187) + "plain-token-value", "xplain"

// What gh prints, and how it fails, with the token in it, never shows it,
// whole or cut short: not on the screen, in the run's log or in kit's
// state, its failure said all the same; kit's own gh commands, and those of
// the person's checks and jobs alike.
func TestTheGitHubTokenIsKeptFromWhatKitRecords(t *testing.T) {
	for _, tc := range []struct {
		name    string
		section string
		said    string
		args    []string
		want    string
	}{
		{"kit-config's privacy", "", "refused plain-token-value", []string{"status"}, "refused [redacted]"},
		{"kit-config's privacy, the token cut short", "", cutShort, []string{"status"}, "refused xxx"},
		{"a check of the person's", "checks", "refused plain-token-value", []string{"status", "checks"}, "checks problem gh-api: refused [redacted]"},
		{"a job of the person's", "nightly", "refused plain-token-value", []string{"nightly"}, "nightly:gh-api failed refused [redacted]"},
		{"a job of the person's, the token cut short", "nightly", cutShort, []string{"nightly"}, "nightly:gh-api failed refused xxx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := ghWorld(t, "shared", ghTokenFile)
			w.fake.On("gh", "extension", "list").Prints("gh dash\tdlvhdr/gh-dash\tv4.0.0\n").PrintsToStderr("signed in with plain-token-value\n")
			refused := w.fake.On("gh", "api", "user")
			if tc.section == "" {
				refused = w.fake.On("gh", "repo", "view", "https://github.com/someone/kit-config", "--json", "visibility", "--jq", ".visibility")
			} else {
				w.writeSection(t, "laptop", tc.section, "gh-api -- gh api user\n")
			}
			refused.Exits(1).PrintsToStderr(tc.said + "\n")

			out, errOut, _ := w.run(t, tc.args...)
			if !strings.Contains(out, tc.want) {
				t.Errorf("kit %s printed\n%s%s\nwant %q", strings.Join(tc.args, " "), out, errOut, tc.want)
			}
			keptNowhere(t, w, out+errOut, "plain-token-value")
			keptNowhere(t, w, out+errOut, cutStart)
		})
	}
}

// keptNowhere fails the test when what kit printed, a run's log, or a file
// in kit's state holds text.
func keptNowhere(t *testing.T, w *world, printed, text string) {
	t.Helper()
	if strings.Contains(printed, text) {
		t.Errorf("kit printed %q", text)
	}
	logs, _ := filepath.Glob(filepath.Join(w.home, "Library", "Logs", "kit", "*.jsonl"))
	state, _ := filepath.Glob(filepath.Join(w.home, ".local", "state", "kit", "*"))
	if len(logs) == 0 {
		t.Fatal("no run's log was written")
	}
	for _, f := range slices.Concat(logs, state) {
		if data, _ := os.ReadFile(f); strings.Contains(string(data), text) {
			t.Errorf("%s holds %q", filepath.Base(f), text)
		}
	}
}

// A GitHub extension whose name is only shaped like a token is listed as
// gh lists it, with the token given: installed, so nothing reinstalls it.
func TestAnExtensionNamedLikeATokenIsListedWithTheToken(t *testing.T) {
	w := ghWorld(t, "shared", ghTokenFile)
	w.writeSection(t, "laptop", "github extensions", "someone-else/gh-token\n")
	w.fake.On("gh", "extension", "list").Prints("gh token\tsomeone-else/gh-token\tv2.0.4\n")
	out, _, _ := w.run(t, "status", "gh")
	if !strings.Contains(out, "gh ok 1 declared, all installed\n") {
		t.Errorf("kit status gh printed\n%s\nwant the extension installed", out)
	}
}

// A private tap's install that fails with Homebrew's token on its last
// line, long enough that its error cuts it short, keeps the token from the
// screen, the log and kit's state, whole and cut short.
func TestHomebrewsTokenCutShortIsKeptFromWhatKitRecords(t *testing.T) {
	w := privateWorld(t, "404")
	w.writeSection(t, "laptop", "homebrew casks --secret "+tokenName, privateCask+"\n")
	w.fake.On("brew", "install", "--cask", privateCask).Exits(1).PrintsToStderr(cutShort + "\n")
	out, errOut, _ := w.run(t, "apply")
	if !strings.Contains(out, "refused xxx") {
		t.Errorf("kit apply printed\n%s%s\nwant the install failing, saying brew refused", out, errOut)
	}
	keptNowhere(t, w, out+errOut, "plain-token-value")
	keptNowhere(t, w, out+errOut, cutStart)
}

// A token kit can't read, as a line in ~/.secrets.zsh kit didn't write, is
// none to give: gh and git run as they always have, and the run's log says
// why, once, never the value.
func TestAGitHubTokenThatWontReadIsLogged(t *testing.T) {
	w := ghWorld(t, "laptop", "export GH_TOKEN=plain-token-value\n")
	out, errOut, _ := w.run(t, "status")
	for _, c := range w.fake.Commands() {
		if ghTokens(c.Env) != nil {
			t.Errorf("%s was given %s", c, gh.TokenVariable)
		}
	}
	logs, _ := filepath.Glob(filepath.Join(w.home, "Library", "Logs", "kit", "*.jsonl"))
	var logged string
	for _, l := range logs {
		data, _ := os.ReadFile(l)
		logged += string(data)
	}
	if want := "gh and git run without GH_TOKEN: ~/.secrets.zsh holds GH_TOKEN otherwise than kit writes it"; strings.Count(logged, want) != 1 {
		t.Errorf("the run's log holds\n%s\nwant %q once, for the run's gh and git commands", logged, want)
	}
	noSecretKept(t, w, out+errOut)
}
