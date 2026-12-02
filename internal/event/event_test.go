package event_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/event"
	"github.com/leeovery/kit/internal/runner"
)

type recorder struct {
	events []event.Event
}

func (r *recorder) Emit(e event.Event) { r.events = append(r.events, e) }

func TestFanoutSendsEveryEventToEverySink(t *testing.T) {
	a, b := &recorder{}, &recorder{}
	f := event.NewFanout(a, b)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { f.Emit(event.StepStarted{Step: "brew"}) })
	}
	wg.Wait()
	if len(a.events) != 50 || len(b.events) != 50 {
		t.Errorf("sinks got %d and %d events, want 50 each", len(a.events), len(b.events))
	}
}

func TestStepOf(t *testing.T) {
	if got := event.StepOf(t.Context()); got != "" {
		t.Errorf("StepOf() outside a step = %q, want none", got)
	}
	if got := event.StepOf(event.WithStep(t.Context(), "cask")); got != "cask" {
		t.Errorf("StepOf() = %q, want cask", got)
	}
}

func TestSay(t *testing.T) {
	event.Say(t.Context(), event.Doing{Says: "outside a step, said to no one"})
	var said []event.Doing
	ctx := event.WithSaying(t.Context(), func(d event.Doing) { said = append(said, d) })
	event.Say(ctx, event.Doing{Says: "installing jq", Done: 1, Of: 2})
	if want := []event.Doing{{Says: "installing jq", Done: 1, Of: 2}}; !slices.Equal(said, want) {
		t.Errorf("said %+v, want %+v", said, want)
	}
}

func TestLog(t *testing.T) {
	event.Log(t.Context(), event.Logged{Line: "outside a step, logged nowhere"})
	var logged []event.Logged
	ctx := event.WithLogging(t.Context(), func(l event.Logged) { logged = append(logged, l) })
	event.Log(ctx, event.Logged{Line: "Installed jq"})
	if want := []event.Logged{{Line: "Installed jq"}}; !slices.Equal(logged, want) {
		t.Errorf("logged %+v, want %+v", logged, want)
	}
}

func TestCommand(t *testing.T) {
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	rep := runner.Report{
		Command: runner.Command{Name: "gh", Args: []string{"auth", "token"}, Input: "never logged"},
		Started: started,
		Result:  runner.Result{Stdout: []byte("gho_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123\n"), Stderr: []byte("value hunter2-value\n"), ExitCode: 1, Duration: time.Second},
		Err:     errors.New("gh auth token exited 1: value hunter2-value"),
	}

	e := event.Command(event.WithStep(context.Background(), "kit-config"), rep, "hunter2-value")
	want := event.CommandRan{
		Time: started, Step: "kit-config", Command: "gh auth token", Exit: 1, Duration: time.Second,
		Stdout: "[redacted]\n", Stderr: "value [redacted]\n", Error: "gh auth token exited 1: value [redacted]",
	}
	if e != want {
		t.Errorf("Command() = %+v\nwant %+v", e, want)
	}
}

// A command run with a secret in its environment is reported without its
// value, wherever the command printed it, and without its environment.
func TestCommandHidesTheSecretsItsContextSets(t *testing.T) {
	ctx := runner.WithSecretEnv(event.WithStep(context.Background(), "brew"), "TOKEN=plain-words-value")
	rep := runner.Report{
		Command: runner.Command{Name: "brew", Args: []string{"install", "owner/tap/tool"}, Env: runner.SecretEnv(ctx)},
		Result:  runner.Result{Stdout: []byte("fetching with plain-words-value\n"), Stderr: []byte("denied: plain-words-value\n"), ExitCode: 1},
		Err:     errors.New("brew install owner/tap/tool exited 1: denied: plain-words-value"),
	}
	e := event.Command(ctx, rep)
	want := event.CommandRan{
		Step: "brew", Command: "brew install owner/tap/tool", Exit: 1,
		Stdout: "fetching with [redacted]\n", Stderr: "denied: [redacted]\n", Error: "brew install owner/tap/tool exited 1: denied: [redacted]",
	}
	if e != want {
		t.Errorf("Command() = %+v\nwant %+v", e, want)
	}
}

// A secret on the last line a failing command printed is hidden in its
// error whole, even where the line is long enough that the error cuts it
// short: no start of it left.
func TestCommandHidesASecretItsErrorCutShort(t *testing.T) {
	const value = "plain-words-value"
	ctx := runner.WithSecretEnv(context.Background(), "HOMEBREW_GITHUB_API_TOKEN="+value)
	stderr := strings.Repeat("x", 195) + value + "\n"
	cmd := runner.Command{Name: "brew", Args: []string{"install", "owner/tap/tool"}}
	rep := runner.Report{Command: cmd, Result: runner.Result{Stderr: []byte(stderr), ExitCode: 1}, Err: runner.NewExitError(cmd.String(), 1, []byte(stderr))}
	if e := event.Command(ctx, rep); strings.Contains(e.Error, value[:5]) || !strings.Contains(e.Error, "exited 1") {
		t.Errorf("Command()'s error = %q; want its exit, and no start of the secret", e.Error)
	}
}

func TestTally(t *testing.T) {
	got := event.Tally(check.Result{State: check.OK}, check.Result{State: check.OK}, check.Result{State: check.Attention}, check.Result{})
	want := map[check.State]int{check.OK: 2, check.Attention: 1, check.Failed: 1}
	if !maps.Equal(got, want) {
		t.Errorf("Tally() = %v, want %v", got, want)
	}
}

func TestASecretsOutputIsNeverKept(t *testing.T) {
	rep := runner.Report{
		Command: runner.Command{Name: "op", Args: []string{"read", "op://vault/item/field"}, Secret: true},
		Result:  runner.Result{Stdout: []byte("plain words no pattern would catch\n")},
	}
	if e := event.Command(context.Background(), rep); e.Stdout != "(a secret, 35 bytes, not kept)" {
		t.Errorf("Stdout = %q", e.Stdout)
	}
}
