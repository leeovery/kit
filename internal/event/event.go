// Package event is what happens in a run, as kit's core emits it: the faces
// show it, and the run log records it. The core never prints.
package event

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/redact"
	"github.com/leeovery/kit/internal/runner"
)

// Event is something that happened in a run.
type Event interface {
	// At is when it happened.
	At() time.Time
}

// RunStarted is a run starting.
type RunStarted struct {
	Time time.Time
	// Command is kit's command, as in status.
	Command string
	Machine string
	Version string
	// Steps are the steps the run will take, in order.
	Steps []Step
	// Only are the steps named, as in kit apply remote-session: none when the
	// run takes every step.
	Only []string
}

// Step names a step, and titles it for people.
type Step struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Area is what the step is about, as the at-a-glance view groups steps:
	// Backups, Mac, Drift, Config, Checks.
	Area string `json:"area"`
	// Part is what the step counts towards in a view rolling its area up:
	// Packages, Settings, Files, Secrets, or the config repository.
	Part string `json:"part,omitempty"`
	// Row is the row of applying's screen it sits in, when it says, as a
	// kind's step does: else the face places it.
	Row string `json:"row,omitempty"`
	// Tool is what its commands run, as the person knows it, when it says:
	// Homebrew.
	Tool string `json:"tool,omitempty"`
	// Verb is what one of its things on the Mac as declared is, in its
	// kind's words, as in excluded: "" for its part's.
	Verb string `json:"verb,omitempty"`
	// Waiting is what the step says while it waits its turn, when that's
	// more than that it's waiting: what it'll need of you, or do.
	Waiting string `json:"waiting,omitempty"`
	// Waits are the steps it waits for, by name: those it needs, those it's
	// applied after, and those it waits for, finished, partway through
	// applying.
	Waits []string `json:"waits,omitempty"`
	// ByHand are the steps by hand it raises, in order, known before it
	// runs: a list of what may need the person at the Mac.
	ByHand []Hand `json:"by_hand,omitempty"`
	// Did is what it says it did to each thing it put in place, as in
	// installed, set or synced, when it says.
	Did string `json:"did,omitempty"`
	// Weight is how many things applying it has to do, as known as the run
	// started: its share of the run's bar. None counts as one.
	Weight int `json:"weight,omitempty"`
}

// Hand is a step by hand, as a step that raises it lists it: its line's
// name, as its NeedsYou's Item; and what to do, as its Title.
type Hand struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// UnmarshalJSON reads a step as it's written, and as logs written before
// its fields had names of their own have it: ByHand for by_hand, the one
// name that doesn't match whatever its case.
func (s *Step) UnmarshalJSON(data []byte) error {
	type step Step
	var read struct {
		step
		Before []Hand `json:"ByHand"`
	}
	if err := json.Unmarshal(data, &read); err != nil {
		return err
	}
	*s = Step(read.step)
	if s.ByHand == nil {
		s.ByHand = read.Before
	}
	return nil
}

// Preparing is kit getting a run ready, before it starts, as applying works
// out what will need an administrator's password: a face shows the run's
// heading at once, and what kit's doing. Doing "" says it's done, as before
// a question at the terminal.
type Preparing struct {
	Time    time.Time
	Command string
	Machine string
	Doing   string
	// Steps are the steps the run will run, when they're known before it
	// starts: a face can show the run's lights meanwhile.
	Steps []Step
}

func (e Preparing) At() time.Time { return e.Time }

// StepStarted is a step's check, or its apply, starting.
type StepStarted struct {
	Time time.Time
	Step string
	// Doing is what's starting: checking or applying.
	Doing string
}

// StepFinished is a step done, checked, failed or deferred: its Result says
// which.
type StepFinished struct {
	Time     time.Time
	Step     string
	Result   check.Result
	Duration time.Duration
}

// CommandRan is a program kit ran, for a step, as runner reports it,
// secrets hidden.
type CommandRan struct {
	Time time.Time
	Step string
	// Command is the program and its arguments, as a shell would take them.
	Command  string
	Exit     int
	Duration time.Duration
	Stdout   string
	Stderr   string
	// Error is what went wrong, when it didn't run or exited other than 0.
	Error string
}

// SelfTest is what a new Mac's boot found as it started: the Mac's name on
// the network, and its tests, in order.
type SelfTest struct {
	Time  time.Time
	Mac   string
	Tests []Test
}

// Test is something the self-test found: ok when it's there, attention when
// kit needs it and it isn't there yet, failed when the boot can't go on
// without it. Says is what it says, a part each.
type Test struct {
	Name  string
	State check.State
	Says  []string
}

// Doing is a step saying what it's doing, as it goes.
type Doing struct {
	Time time.Time
	Step string
	Says string
	// Todo is what the person's to do meanwhile, when there's something:
	// what the step waits on, as macOS asking before an app first opens.
	Todo string
	// Done and Of are how far it's got, when it counts what it's doing:
	// Done of Of things, as in 38 of 129 installed.
	Done, Of int
	// Far is how far it's got, of 1, when it counts and that's more than
	// Done of Of: an install that downloads everything first moves through
	// downloading, then installing, each half the way.
	Far float64
}

// Logged is a line of kit's own words for the run's log: something a step
// did, as it did it, as in "Installed jq"; or, an Alert, something to look
// at, as a command that's said nothing for minutes.
type Logged struct {
	Time  time.Time
	Step  string
	Line  string
	Alert bool
}

func (e Logged) At() time.Time { return e.Time }

// NeedsYou is a step by hand come up for the person at the Mac, front and
// centre on applying's screen, or one of the to-dos at its end: its line's
// name, or the to-do's item's id (Item); what to do (Title); why, as the
// notes above its line say; its steps, in
// order; whether kit tells by itself when it's done (the line's --test, or
// a to-do's check), else the person says so, and what kit watches for, in
// words, when it says; the keys of a choice, when it's one, and the one
// it's being answered with, while kit does what that key says (Answering),
// none of them offered meanwhile; and how many more by hand wait after it.
// Its CardDown, the step finishing, or another NeedsYou for the step, takes
// it down.
type NeedsYou struct {
	Time      time.Time
	Step      string
	Item      string
	Title     string
	Why       string      `json:",omitempty"`
	Steps     []string    `json:",omitempty"`
	Tells     bool        `json:",omitempty"`
	Watch     string      `json:",omitempty"`
	Keys      []check.Key `json:",omitempty"`
	Answering string      `json:",omitempty"`
	More      int         `json:",omitempty"`
}

func (e NeedsYou) At() time.Time { return e.Time }

// CardDown is the card of a step by hand taken down the moment it's done,
// or the person stopped there, before anything its step does after: its
// step and its item, as its NeedsYou had them. A card found done before it
// ever went up has none, nor one taken down by the run stopping: its step
// finishing says so.
type CardDown struct {
	Time time.Time
	Step string
	Item string
}

func (e CardDown) At() time.Time { return e.Time }

// ToDos are what's left for the person at the Mac to do as applying ends,
// worked through on its screen one at a time, in kit's order, by the step
// raising them: the list, and the one up, by its place (-1 for none, once
// they're over). Emitted as the list starts, and as each comes up.
type ToDos struct {
	Time time.Time
	Step string
	List []ToDo
	Up   int
}

func (e ToDos) At() time.Time { return e.Time }

// ToDo is one of the to-dos at a run's end, as the list has it: the step
// whose check found it and its item's id; what to do (Title); the group
// it's in, if any; how to do it, as the record says, its steps or what its
// item says; whether it's done, with what kit saw when it was, in words, if
// it has some; whether the person left it for later (Skipped), still to
// do; and whether what it came to is still coming (Settling): kit
// finishing what it waited for, found done, or, the person having stopped
// there, what was under way still to say whether it's done. The list's
// emitted again once it's come.
type ToDo struct {
	Step     string   `json:"step"`
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Group    string   `json:"group,omitempty"`
	How      []string `json:"how,omitempty"`
	Done     bool     `json:"done,omitempty"`
	Saw      string   `json:"saw,omitempty"`
	Skipped  bool     `json:"skipped,omitempty"`
	Settling bool     `json:"settling,omitempty"`
}

// Queued is what a step by hand says, in a Doing, while its card waits its
// turn: said again once its card's up, it's been set aside for another,
// still to do.
const Queued = "needs you"

// Asking is macOS asking the person at the Mac something, in a window of
// its own, as "asking for a permission": the run's time limits wait on the
// answer. Nothing once it's been answered.
type Asking struct {
	Time time.Time
	Says string
}

func (e Asking) At() time.Time { return e.Time }

// DeviceCode is a sign-in waiting for its code to be entered: where, the
// code, and when it expires.
type DeviceCode struct {
	Time    time.Time
	Step    string
	URI     string
	Code    string
	Expires time.Time
}

// Finding is a part of what a step looks at, as it looks, as kit setup's
// snapshot looks at the Mac a kind at a time: waiting its turn, it says
// nothing; being looked at, what's being done (Doing); once Found, how many
// things it found (Count), by name when they have names of their own
// (Names), or why it couldn't look (Err), or why it couldn't look at some
// of it (Missed).
type Finding struct {
	Time   time.Time
	Step   string
	Part   string
	Doing  string
	Found  bool
	Count  int
	Names  []string
	Err    string
	Missed string
}

func (e Finding) At() time.Time { return e.Time }

func (e SelfTest) At() time.Time   { return e.Time }
func (e Doing) At() time.Time      { return e.Time }
func (e DeviceCode) At() time.Time { return e.Time }

// RunFinished is a run done.
type RunFinished struct {
	Time     time.Time
	Duration time.Duration
	// Counts are its steps by how they stand.
	Counts map[check.State]int
}

func (e RunStarted) At() time.Time   { return e.Time }
func (e StepStarted) At() time.Time  { return e.Time }
func (e StepFinished) At() time.Time { return e.Time }
func (e CommandRan) At() time.Time   { return e.Time }
func (e RunFinished) At() time.Time  { return e.Time }

// Sink receives a run's events.
type Sink interface {
	Emit(e Event)
}

// Fanout sends each event to every sink, one event at a time, so sinks see
// events whole and in one order however many goroutines emit them.
type Fanout struct {
	mu    sync.Mutex
	sinks []Sink
}

// NewFanout returns a fanout to sinks.
func NewFanout(sinks ...Sink) *Fanout {
	return &Fanout{sinks: sinks}
}

func (f *Fanout) Emit(e Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sinks {
		s.Emit(e)
	}
}

type stepKey struct{}

// WithStep returns ctx for running step's check or apply: what runs in it is
// attributed to the step.
func WithStep(ctx context.Context, step string) context.Context {
	return context.WithValue(ctx, stepKey{}, step)
}

// WithChanging returns ctx for a step changing things, applying or adding:
// what its commands print may be shown as it comes.
func WithChanging(ctx context.Context) context.Context {
	return context.WithValue(ctx, changingKey{}, true)
}

// WithChecking returns ctx for a step looking at how things stand while it
// changes them, as after an install that failed: what its commands print
// isn't shown, as a check's never is.
func WithChecking(ctx context.Context) context.Context {
	return context.WithValue(ctx, changingKey{}, false)
}

// WithSaying returns ctx for running a step that says what it's doing as it
// goes: each thing it says is given to say.
func WithSaying(ctx context.Context, say func(Doing)) context.Context {
	return context.WithValue(ctx, sayingKey{}, say)
}

// Say has the step ctx is running say what it's doing: nothing when ctx
// isn't a step's.
func Say(ctx context.Context, d Doing) {
	if say, ok := ctx.Value(sayingKey{}).(func(Doing)); ok {
		say(d)
	}
}

type sayingKey struct{}

// WithDoing returns ctx for a step doing does, as it says as it starts:
// what it says again once what it says meanwhile is over (Meanwhile).
func WithDoing(ctx context.Context, does string) context.Context {
	return context.WithValue(ctx, doingKey{}, does)
}

// Meanwhile has the step ctx is running say d for a while, as while it
// waits for a person, with what they're to do: what it returns has it say
// again what it's doing (WithDoing), nothing left for them to do. Nothing
// when ctx isn't a step's.
func Meanwhile(ctx context.Context, d Doing) (over func()) {
	Say(ctx, d)
	return func() {
		if does, ok := ctx.Value(doingKey{}).(string); ok {
			Say(ctx, Doing{Says: does})
		}
	}
}

type doingKey struct{}

// WithLogging returns ctx for running a step that tells the run's log what
// it did, in lines of kit's own: each line is given to log.
func WithLogging(ctx context.Context, log func(Logged)) context.Context {
	return context.WithValue(ctx, loggingKey{}, log)
}

// Log has the step ctx is running tell the run's log l: nothing when ctx
// isn't a step's.
func Log(ctx context.Context, l Logged) {
	if log, ok := ctx.Value(loggingKey{}).(func(Logged)); ok {
		log(l)
	}
}

type loggingKey struct{}

// Changing reports whether ctx is a step changing things.
func Changing(ctx context.Context) bool {
	changing, _ := ctx.Value(changingKey{}).(bool)
	return changing
}

type changingKey struct{}

// Output is a line a command printed, as it printed it, while its step
// changed things: never a secret's, and with anything shaped like a token
// hidden.
type Output struct {
	Time time.Time
	Step string
	// Command is the command that printed it.
	Command string
	Line    string
}

func (e Output) At() time.Time { return e.Time }

// StepOf is the step ctx is running, or "".
func StepOf(ctx context.Context) string {
	step, _ := ctx.Value(stepKey{}).(string)
	return step
}

// Command is what a runner reports of a command, as an event, attributed to
// the step ctx is running, with secrets (those given, and the values of the
// variables ctx sets for it), and anything shaped like a token, hidden. The
// command's standard input and environment are never part of it, nor the
// output of one whose output is a secret.
func Command(ctx context.Context, rep runner.Report, secrets ...string) CommandRan {
	secrets = append(slices.Clone(secrets), runner.SecretValues(ctx)...)
	e := CommandRan{
		Time:     rep.Started,
		Step:     StepOf(ctx),
		Command:  redact.Text(rep.Command.String(), secrets...),
		Exit:     rep.Result.ExitCode,
		Duration: rep.Result.Duration,
		Stdout:   redact.Text(string(rep.Result.Stdout), secrets...),
		Stderr:   redact.Text(string(rep.Result.Stderr), secrets...),
	}
	if rep.Command.Secret {
		e.Stdout = fmt.Sprintf("(a secret, %d bytes, not kept)", len(rep.Result.Stdout))
	}
	if rep.Err != nil {
		e.Error = redact.Text(runner.HideIn(rep.Err, secrets...).Error(), secrets...)
	}
	return e
}

// Tally counts results by how they stand.
func Tally(results ...check.Result) map[check.State]int {
	counts := make(map[check.State]int)
	for _, r := range results {
		counts[cmp.Or(r.State, check.Failed)]++
	}
	return counts
}

// ErrStopped is the reason a step gives when the run was stopped before it,
// or while it ran.
var ErrStopped = errors.New("the run was stopped")
