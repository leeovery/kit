package steps_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/runner/runnertest"
	"github.com/leeovery/kit/internal/steps"
)

func own(lines ...[2]string) config.List {
	l := config.List{Kind: "checks"}
	for i, line := range lines {
		l.Entries = append(l.Entries, config.Entry{Name: line[0], Value: line[1], File: "laptop", Line: i + 2})
	}
	return l
}

func TestOwnChecks(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("dig", "+short", "@127.0.0.1", "example.com").Prints("93.184.215.14\n")
	fake.On("/home/someone/bin/check-containers").Exits(1).Prints("plex isn't running\nsonarr isn't running\n")
	fake.On("quiet").Exits(3)
	fake.On("gone").Fails(runner.ErrNotFound)
	fake.On("slow").Fails(context.DeadlineExceeded)

	step := steps.Own(fake, "/home/someone", "/home/someone/.config/kit", "laptop", own(
		[2]string{"dns", "-- dig +short @127.0.0.1 example.com"},
		[2]string{"containers", "-- ~/bin/check-containers"},
		[2]string{"quiet", "-- quiet"},
		[2]string{"gone", "-- gone"},
		[2]string{"slow", "-- slow"},
		[2]string{"odd", "dig example.com"},
	))
	if step.Name != "checks" || step.Area != steps.AreaChecks {
		t.Errorf("step = %s in %s", step.Name, step.Area)
	}
	res := step.Check(t.Context())
	got := map[string]string{}
	for _, it := range res.Items {
		got[it.ID] = it.Name
		if it.Detail == "" {
			t.Errorf("%s: no detail saying whose check it is", it.ID)
		}
	}
	want := map[string]string{
		"checks:containers": "containers: plex isn't running",
		"checks:quiet":      "quiet: it exited 3, saying nothing",
		"checks:gone":       "gone: gone isn't there",
		"checks:slow":       "slow: it didn't finish: " + context.DeadlineExceeded.Error(),
		"checks:odd":        "odd: its line isn't a name, then -- and a command",
	}
	if res.State != check.Attention || res.Summary != "5 of 6 failing" || len(got) != len(want) {
		t.Errorf("Check() = %s %q, items %q", res.State, res.Summary, got)
	}
	for id, name := range want {
		if got[id] != name {
			t.Errorf("%s = %q, want %q", id, got[id], name)
		}
	}
	if cmds := fake.Commands(); !slices.ContainsFunc(cmds, func(c runner.Command) bool { return c.Name == "dig" && c.Timeout > 0 }) {
		t.Errorf("ran %+v, want each check given a timeout", cmds)
	}
}

func TestOwnChecksPassing(t *testing.T) {
	fake := runnertest.New(t)
	fake.On("true")
	res := steps.Own(fake, "/home/someone", "/home/someone/.config/kit", "laptop", own([2]string{"fine", "-- true"})).Check(t.Context())
	if res.State != check.OK || res.Summary != "1 check, passing" {
		t.Errorf("Check() = %+v", res)
	}
}

// A line's command runs in the folder of the declarations file declaring
// it, its words as a shell has them: ~ the home, the rest as they are.
func TestOwnCommandRunsFromItsFolder(t *testing.T) {
	const home, repo = "/Users/someone", "/Users/someone/.config/kit"
	tests := []struct {
		name, scope, value string
		want               runner.Command
	}{
		{"shared", "shared", "-- jobs/tidy --all", runner.Command{Name: "jobs/tidy", Args: []string{"--all"}, Dir: repo + "/shared"}},
		{"a Mac's", "laptop", "-- nice -n 10 jobs/go-cache", runner.Command{Name: "nice", Args: []string{"-n", "10", "jobs/go-cache"}, Dir: repo + "/laptop"}},
		{"from the home", "studio", "-- ~/bin/sweep ~/Downloads", runner.Command{Name: home + "/bin/sweep", Args: []string{home + "/Downloads"}, Dir: repo + "/studio"}},
		{"absolute", "laptop", "-- /usr/bin/true /tmp/x", runner.Command{Name: "/usr/bin/true", Args: []string{"/tmp/x"}, Dir: repo + "/laptop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := steps.OwnCommand(home, repo, config.Entry{Name: "job", Value: tt.value, Scope: tt.scope}, time.Minute)
			tt.want.Timeout = time.Minute
			if err != nil || got.Name != tt.want.Name || !slices.Equal(got.Args, tt.want.Args) || got.Dir != tt.want.Dir || got.Timeout != tt.want.Timeout {
				t.Errorf("OwnCommand(%q) = %+v, %v; want %+v", tt.value, got, err, tt.want)
			}
		})
	}
}

// Through kit's own runner, a relative program and a relative argument are
// both the files of the folder the line's declared in.
func TestOwnCommandRunsItsFolderFiles(t *testing.T) {
	repo := t.TempDir()
	for name, body := range map[string]string{"studio/jobs/tidy": "#!/bin/sh\nread -r line < \"$1\"; echo \"$line\"\n", "studio/jobs/list": "studio's own\n"} {
		path := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cmd, err := steps.OwnCommand("/Users/someone", repo, config.Entry{Name: "tidy", Value: "-- jobs/tidy jobs/list", Scope: "studio"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	res, err := runner.Exec{Env: []string{}, Now: time.Now}.Run(t.Context(), cmd)
	if err != nil || string(res.Stdout) != "studio's own\n" {
		t.Errorf("Run(%s) = %q, %v; want what studio/jobs/list holds", cmd, res.Stdout, err)
	}
}

// A path a line names in a Mac's folder but this one's is a stray: by its
// path in the config repository, and as the line could say it instead.
func TestStrays(t *testing.T) {
	const repo = "/Users/someone/.config/kit"
	tests := []struct {
		name string
		cmd  runner.Command
		want []steps.Stray
	}{
		{"this Mac's folder", runner.Command{Name: repo + "/laptop/jobs/go-cache", Dir: repo + "/laptop"}, nil},
		{"the shared folder", runner.Command{Name: "nice", Args: []string{repo + "/shared/jobs/tidy"}, Dir: repo + "/laptop"}, nil},
		{"its own folder's, relative", runner.Command{Name: "jobs/go-cache", Args: []string{"-n", "10"}, Dir: repo + "/laptop"}, nil},
		{"outside the repository", runner.Command{Name: "/Users/someone/bin/sweep", Args: []string{"/tmp/x"}, Dir: repo + "/laptop"}, nil},
		{"a file of the repository's own", runner.Command{Name: "cat", Args: []string{repo + "/kit.toml"}, Dir: repo + "/laptop"}, nil},
		{"another Mac's", runner.Command{Name: "nice", Args: []string{"-n", "10", repo + "/studio/jobs/go-cache"}, Dir: repo + "/laptop"},
			[]steps.Stray{{Path: "studio/jobs/go-cache", Instead: "jobs/go-cache"}}},
		{"a removed Mac's", runner.Command{Name: repo + "/old/jobs/go-cache", Dir: repo + "/shared"},
			[]steps.Stray{{Path: "old/jobs/go-cache", Instead: "jobs/go-cache"}}},
		{"another Mac's, relative", runner.Command{Name: "../studio/jobs/go-cache", Dir: repo + "/laptop"},
			[]steps.Stray{{Path: "studio/jobs/go-cache", Instead: "jobs/go-cache"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := steps.Strays(repo, "laptop", tt.cmd); !slices.Equal(got, tt.want) {
				t.Errorf("Strays(%s) = %+v, want %+v", tt.cmd, got, tt.want)
			}
		})
	}
}

// A check naming another Mac's file needs attention, saying which line and
// what it could say instead, though it still runs, and passes.
func TestOwnCheckNamingAnotherMacsFile(t *testing.T) {
	const repo = "/Users/someone/.config/kit"
	fake := runnertest.New(t)
	fake.On(repo + "/laptop/checks/disk")
	list := config.List{Kind: "checks", Entries: []config.Entry{{Name: "disk", Value: "-- ~/.config/kit/laptop/checks/disk", Scope: "studio", Line: 4}}}
	res := steps.Own(fake, "/Users/someone", repo, "studio", list).Check(t.Context())
	want := check.Item{
		ID: "checks:disk:laptop/checks/disk", State: steps.Problem,
		Name:   "disk: laptop/checks/disk is in another Mac's folder",
		Detail: "studio/declarations:4 can say checks/disk, which runs from studio/",
	}
	if res.State != check.Attention || res.Summary != "1 check, passing" || len(res.Items) != 1 || res.Items[0] != want {
		t.Errorf("Check() = %s %q, items %+v; want attention, item %+v", res.State, res.Summary, res.Items, want)
	}
	if cmds := fake.Commands(); len(cmds) != 1 || cmds[0].Dir != repo+"/studio" {
		t.Errorf("ran %+v, want it run from studio's folder", cmds)
	}
}
