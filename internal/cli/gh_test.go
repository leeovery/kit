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

// Every gh command kit runs is given the GitHub token kit-config declares
// for this Mac, as kit's secrets file holds it, so gh needs no sign-in of
// its own; no other command is. Without the token declared for the Mac,
// or synced, gh runs as it always has, whatever the file holds.
func TestGHCommandsAreGivenTheDeclaredGitHubToken(t *testing.T) {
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
			ranGH := 0
			for _, c := range w.fake.Commands() {
				values, isGH := ghTokens(c.Env), c.Name == gh.Program
				switch {
				case isGH && tc.given && !slices.Equal(values, []string{"plain-token-value"}):
					t.Errorf("%s was given %d values of %s, want the synced one", c, len(values), gh.TokenVariable)
				case (!isGH || !tc.given) && values != nil:
					t.Errorf("%s was given %s", c, gh.TokenVariable)
				}
				if isGH {
					ranGH++
				}
			}
			if ranGH < 2 {
				t.Errorf("ran %q; want gh for the extensions and kit-config's privacy", w.fake.Calls())
			}
			if tc.given {
				noSecretKept(t, w, out+errOut)
			}
		})
	}
}

// What gh prints, and how it fails, with the token in it, never shows it:
// not on the screen, in the run's log or in kit's state, its failure said
// all the same; kit's own gh commands, and those of the person's checks and
// jobs alike.
func TestTheGitHubTokenIsKeptFromWhatKitRecords(t *testing.T) {
	for _, tc := range []struct {
		name    string
		section string
		args    []string
		want    string
	}{
		{"kit-config's privacy", "", []string{"status"}, "refused [redacted]"},
		{"a check of the person's", "checks", []string{"status", "checks"}, "checks problem gh-api: refused [redacted]"},
		{"a job of the person's", "nightly", []string{"nightly"}, "nightly:gh-api failed refused [redacted]"},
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
			refused.Exits(1).PrintsToStderr("refused plain-token-value\n")

			out, errOut, _ := w.run(t, tc.args...)
			if !strings.Contains(out, tc.want) {
				t.Errorf("kit %s printed\n%s%s\nwant %q", strings.Join(tc.args, " "), out, errOut, tc.want)
			}
			noSecretKept(t, w, out+errOut)
			state, _ := filepath.Glob(filepath.Join(w.home, ".local", "state", "kit", "*"))
			for _, f := range state {
				if data, _ := os.ReadFile(f); strings.Contains(string(data), "plain-token-value") {
					t.Errorf("kit's state %s holds the token's value", filepath.Base(f))
				}
			}
		})
	}
}

// A token kit can't read, as a line in ~/.secrets.zsh kit didn't write, is
// none to give: gh runs as it always has, and the run's log says why,
// never the value.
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
	if want := "gh runs without GH_TOKEN: ~/.secrets.zsh holds GH_TOKEN otherwise than kit writes it"; !strings.Contains(logged, want) {
		t.Errorf("the run's log holds\n%s\nwant %q", logged, want)
	}
	noSecretKept(t, w, out+errOut)
}
