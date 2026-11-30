package steps_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/runner/runnertest"
	"github.com/leeovery/kit/internal/steps"
)

// strayRepo is a config repository of the Macs laptop and studio, with
// files of their own, the shared folder, and a folder and files no Mac's.
func strayRepo(t *testing.T) steps.Repo {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"kit.toml", "shared/declarations", "laptop/jobs/go-cache", "studio/jobs/go-cache", "studio/tidy", "bin/sweep", ".git/HEAD"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return steps.Repo{Dir: dir, Macs: []string{"laptop", "studio"}}
}

// A path a line names in a Mac's folder other than its own is a stray: a
// Mac kit.toml names, or a folder the repository no longer has. The rest,
// the shared folder for a Mac's line included, are the line's to name.
func TestStrays(t *testing.T) {
	repo := strayRepo(t)
	at := func(rel string) string { return filepath.Join(repo.Dir, rel) }
	tests := []struct {
		name, scope string
		words       []string
		want        []steps.Stray
	}{
		{"its own folder's", "laptop", []string{at("laptop/jobs/go-cache")}, nil},
		{"its own folder's, relative", "laptop", []string{"nice", "-n", "10", "jobs/go-cache"}, nil},
		{"its own folder's, in another case", "laptop", []string{at("Laptop/jobs/go-cache")}, nil},
		{"the shared folder's", "laptop", []string{"nice", at("shared/declarations")}, nil},
		{"outside the repository", "laptop", []string{"/Users/someone/bin/sweep", "/tmp/x"}, nil},
		{"a file of the repository's own", "laptop", []string{"cat", at("kit.toml")}, nil},
		{"a folder no Mac's", "laptop", []string{at("bin/sweep")}, nil},
		{"a dot folder", "laptop", []string{"cat", at(".git/HEAD")}, nil},
		{"another Mac's, copied", "laptop", []string{"nice", "-n", "10", at("studio/jobs/go-cache")},
			[]steps.Stray{{Path: "studio/jobs/go-cache", Copy: "laptop/jobs/go-cache", There: true, Instead: "jobs/go-cache"}}},
		{"another Mac's, in another case", "laptop", []string{at("Studio/jobs/go-cache")},
			[]steps.Stray{{Path: "Studio/jobs/go-cache", Copy: "laptop/jobs/go-cache", There: true, Instead: "jobs/go-cache"}}},
		{"another Mac's, not copied, at its top", "laptop", []string{at("studio/tidy")},
			[]steps.Stray{{Path: "studio/tidy", Copy: "laptop/tidy", Instead: "./tidy"}}},
		{"another Mac's, relative", "laptop", []string{"../studio/jobs/go-cache"},
			[]steps.Stray{{Path: "studio/jobs/go-cache", Copy: "laptop/jobs/go-cache", There: true, Instead: "jobs/go-cache"}}},
		{"another Mac's folder, named itself", "laptop", []string{"ls", "../studio/"},
			[]steps.Stray{{Path: "studio/", Copy: "laptop/", There: true, Instead: "./"}}},
		{"a folder in another Mac's, its slash kept", "laptop", []string{"ls", at("studio/jobs") + "/"},
			[]steps.Stray{{Path: "studio/jobs/", Copy: "laptop/jobs/", There: true, Instead: "./jobs/"}}},
		{"a removed Mac's", "laptop", []string{at("old/jobs/go-cache")},
			[]steps.Stray{{Path: "old/jobs/go-cache", Copy: "laptop/jobs/go-cache", There: true, Instead: "jobs/go-cache"}}},
		{"a shared line, any Mac's", "shared", []string{at("laptop/jobs/go-cache")},
			[]steps.Stray{{Path: "laptop/jobs/go-cache", Copy: "shared/jobs/go-cache", Instead: "jobs/go-cache"}}},
		{"the same path twice", "laptop", []string{at("studio/tidy"), "../studio/tidy"},
			[]steps.Stray{{Path: "studio/tidy", Copy: "laptop/tidy", Instead: "./tidy"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := runner.Command{Name: tt.words[0], Args: tt.words[1:], Dir: filepath.Join(repo.Dir, tt.scope)}
			if got := repo.Strays(config.Entry{Name: "job", Scope: tt.scope}, cmd); !slices.Equal(got, tt.want) {
				t.Errorf("Strays(%s) = %+v, want %+v", cmd, got, tt.want)
			}
		})
	}
}

// A stray says the line, the path, and what the line can say instead: the
// copy in its own folder, or, with none there, to copy it there first.
func TestStraySays(t *testing.T) {
	tests := []struct {
		name, scope string
		stray       steps.Stray
		want        check.Item
	}{
		{"copied", "studio", steps.Stray{Path: "laptop/jobs/go-cache", Copy: "studio/jobs/go-cache", There: true, Instead: "jobs/go-cache"}, check.Item{
			ID: "nightly:nightly:go-cache:laptop/jobs/go-cache", State: steps.Problem,
			Name:   "go-cache: laptop/jobs/go-cache is in another Mac's folder",
			Detail: "studio/declarations:4 can say jobs/go-cache, the copy at studio/jobs/go-cache",
		}},
		{"not copied", "studio", steps.Stray{Path: "laptop/tidy", Copy: "studio/tidy", Instead: "./tidy"}, check.Item{
			ID: "nightly:nightly:go-cache:laptop/tidy", State: steps.Problem,
			Name:   "go-cache: laptop/tidy is in another Mac's folder",
			Detail: "copy it to studio/tidy, then studio/declarations:4 can say ./tidy",
		}},
		{"a shared line's", "shared", steps.Stray{Path: "laptop/jobs/go-cache", Copy: "shared/jobs/go-cache", Instead: "jobs/go-cache"}, check.Item{
			ID: "nightly:nightly:go-cache:laptop/jobs/go-cache", State: steps.Problem,
			Name:   "go-cache: laptop/jobs/go-cache is in a Mac's folder",
			Detail: "copy it to shared/jobs/go-cache, then shared/declarations:4 can say jobs/go-cache",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.stray.Item("nightly:nightly:go-cache", config.Entry{Name: "go-cache", Scope: tt.scope, Line: 4}); got != tt.want {
				t.Errorf("Item() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// A check naming another Mac's file needs attention, though it still runs,
// and passes, from its own folder.
func TestOwnCheckNamingAnotherMacsFile(t *testing.T) {
	repo := strayRepo(t)
	fake := runnertest.New(t)
	fake.On(filepath.Join(repo.Dir, "studio", "tidy"))
	list := config.List{Kind: "checks", Entries: []config.Entry{{Name: "tidy", Value: "-- " + filepath.Join(repo.Dir, "studio", "tidy"), Scope: "laptop", Line: 4}}}
	res := steps.Own(fake, "/Users/someone", repo, list).Check(t.Context())
	if res.State != check.Attention || res.Summary != "1 check, passing" || len(res.Items) != 1 || res.Items[0].ID != "checks:tidy:studio/tidy" {
		t.Errorf("Check() = %s %q, items %+v; want attention, the stray its item", res.State, res.Summary, res.Items)
	}
	if cmds := fake.Commands(); len(cmds) != 1 || cmds[0].Dir != filepath.Join(repo.Dir, "laptop") {
		t.Errorf("ran %+v, want it run from laptop's folder", cmds)
	}
}

// A program that isn't there is named where kit looked for it: a relative
// one in its folder, its folder's name first.
func TestOutcomeNamesWhereItLooked(t *testing.T) {
	const dir = "/Users/someone/.config/kit/laptop"
	for name, want := range map[string]string{
		"jobs/go-cache":            "laptop/jobs/go-cache isn't there",
		"/Users/someone/bin/sweep": "sweep isn't there",
		"tidy-up":                  "tidy-up isn't there",
	} {
		if got := steps.Outcome(runner.Command{Name: name, Dir: dir}, runner.Result{ExitCode: -1}, runner.ErrNotFound); got != want {
			t.Errorf("Outcome(%s) = %q, want %q", name, got, want)
		}
	}
}
