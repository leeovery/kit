package runner

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/leeovery/kit/internal/hold"
)

// waitDelay is how long a command's output is waited for once it has exited
// or been ended: a child it started could hold its output open for good.
const waitDelay = 5 * time.Second

// Exec is the runner that runs real programs: each found on Path, kit's own,
// and run in Env alone, never the environment kit inherited, the command's
// own variables over it, then those its context sets (WithSecretEnv); and
// without kit's terminal, but kit's own sudo (detach).
type Exec struct {
	Path []string
	Env  []string
	Now  func() time.Time
	// In and Err are the terminal a command run at it (Command's Terminal)
	// reads and shows its errors on: kit's standard input and error when
	// nil.
	In, Err *os.File
	// clock keeps the time of what it runs: the real clock when nil, as
	// it is but in tests, which can't wait as long as kit gives a command.
	clock *clock
}

// clock is what Exec keeps a command's time by.
type clock struct {
	// limit is ctx, ended once timeout has passed.
	limit func(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc)
	// after calls f once d has passed, unless stop is called first.
	after func(d time.Duration, f func()) (stop func() bool)
	// wait is how long a command's output is waited for (waitDelay).
	wait time.Duration
}

var realClock = clock{
	limit: hold.WithTimeout,
	after: func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop },
	wait:  waitDelay,
}

// timed is the clock e keeps a command's time by.
func (e Exec) timed() *clock {
	if e.clock == nil {
		return &realClock
	}
	return e.clock
}

func (e Exec) Run(ctx context.Context, cmd Command) (Result, error) {
	program, err := e.Find(cmd.program())
	if err != nil {
		return Result{ExitCode: -1}, err
	}
	stopping := ctx
	ctx, cancel := e.timed().limited(ctx, cmd.Timeout)
	defer cancel()
	started := e.Now()
	r, err := e.start(ctx, program, cmd)
	res := Result{Stdout: r.stdout, Stderr: r.stderr, ExitCode: -1, Duration: e.Now().Sub(started), Group: r.group}
	ctxErr := ctx.Err()
	// Ended by kit, or with the run, it may still exit as it chooses, as
	// sudo does with what it ran.
	if err != nil && ctxErr != nil && (r.ended || stopping.Err() != nil) {
		return res, fmt.Errorf("%s: %w", cmd, ctxErr)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.Exited() {
		res.ExitCode = exit.ExitCode()
		exited := NewExitError(cmd.String(), res.ExitCode, r.stderr)
		if errors.Is(err, ErrAnsweredLate) {
			return res, errors.Join(exited, ErrAnsweredLate)
		}
		return res, exited
	}
	if err != nil {
		if ctxErr != nil {
			return res, fmt.Errorf("%s: %w", cmd, ctxErr)
		}
		return res, fmt.Errorf("run %s: %w", cmd, err)
	}
	res.ExitCode = 0
	return res, nil
}

// ran is what running a command came to: what it printed; the process
// group it ran in, detached; and whether kit ended it.
type ran struct {
	stdout, stderr []byte
	group          int
	ended          bool
}

// done is what c, the command run detached as d readied it, came to.
func done(c *exec.Cmd, d *detached, stdout, stderr []byte) ran {
	r := ran{stdout: stdout, stderr: stderr, ended: d.ended.Load()}
	if c.Process != nil {
		r.group = c.Process.Pid
	}
	return r
}

// limited is ctx for a command given timeout, as Command's Timeout says.
func (k *clock) limited(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout == Unlimited {
		return context.WithCancel(ctx)
	}
	return k.limit(ctx, cmp.Or(timeout, DefaultTimeout))
}

// start runs program as cmd says.
func (e Exec) start(ctx context.Context, program string, cmd Command) (ran, error) {
	c := exec.CommandContext(ctx, program, cmd.Args...)
	c.Env, _ = e.Environ(ctx, cmd)
	c.Dir = cmd.Dir
	if cmd.Answer != nil {
		return converse(ctx, c, cmd, e.timed())
	}
	if cmd.Terminal {
		return atTerminal(c, cmp.Or(e.In, os.Stdin), cmp.Or(e.Err, os.Stderr), e.timed())
	}
	if cmd.Input != "" {
		c.Stdin = strings.NewReader(cmd.Input)
	}
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	if cmd.Lines != nil {
		l := &lines{each: cmd.Lines}
		stdout, stderr := l.stream(cmd.Redraws), l.stream(cmd.Redraws)
		c.Stdout, c.Stderr = io.MultiWriter(&out, stdout), io.MultiWriter(&errOut, stderr)
		if cmd.LinesOnly {
			c.Stdout = stdout
		}
		defer func() {
			stdout.end()
			stderr.end()
		}()
	}
	d := detach(c, cmd, e.timed())
	defer d.stop()
	err := c.Start()
	if err == nil {
		exited := running(c, cmd)
		err = c.Wait()
		exited()
	}
	return done(c, d, out.Bytes(), errOut.Bytes()), err
}

// atTerminal runs c at kit's terminal, in and errs (Command's Terminal),
// in kit's process group, the terminal's foreground, where a program may
// read what the person types: its output kept, the rest the terminal's.
// Ended, it's sent SIGTERM alone, as its group is kit's; it leads no group
// of its own.
func atTerminal(c *exec.Cmd, in, errs *os.File, k *clock) (ran, error) {
	var out bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = in, &out, errs
	var ended atomic.Bool
	c.WaitDelay = k.wait
	c.Cancel = func() error {
		ended.Store(true)
		return c.Process.Signal(syscall.SIGTERM)
	}
	err := c.Run()
	return ran{stdout: out.Bytes(), ended: ended.Load()}, err
}

// running tells cmd, its process c started, that it's running (Running):
// what it returns tells it it's exited.
func running(c *exec.Cmd, cmd Command) (exited func()) {
	if cmd.Running == nil {
		return func() {}
	}
	return cmd.Running(c.Process.Pid)
}

// detach has c, the command cmd, run in a process group of its own, ended
// with everything it started, as os/exec ends the command alone, by the
// clock k: a child left running would outlive it, holding its output open
// until waitDelay passed. Ended, the group's sent SIGTERM, for what it runs
// to clean up, as git takes its lock files away, the command's own children
// included, whether or not it's exited; and what's left of it is killed
// endGrace after. Unless it's kit's own sudo (ownSudo), or shares kit's
// session (SharesSession), it runs in a session of its own too, without
// kit's terminal: a program that asks there, as a program's own sudo asks
// for a password, fails at once, where in the background of kit's terminal
// it would stop, unseen, for good.
func detach(c *exec.Cmd, cmd Command, k *clock) *detached {
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if ownSudo(cmd) || cmd.SharesSession {
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	d := &detached{group: func(sig syscall.Signal) error { return syscall.Kill(-c.Process.Pid, sig) }}
	term := func() error { return d.group(syscall.SIGTERM) }
	grace := endGrace
	c.WaitDelay = k.wait
	if ownSudo(cmd) {
		// What kit's sudo runs runs as root, which kit can't signal: killed,
		// sudo would end alone, and leave it running. sudo passes SIGTERM
		// on to it, given as long as kit waits for a command's output once
		// ended.
		term = func() error { return c.Process.Signal(syscall.SIGTERM) }
		grace = k.wait
		c.WaitDelay = 2 * k.wait
	}
	c.Cancel = func() error {
		d.ended.Store(true)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.stopFallback = k.after(grace, func() { _ = d.group(syscall.SIGKILL) })
		return term()
	}
	return d
}

// endGrace is how long a command kit ends, and what it started, have to
// end themselves, once sent SIGTERM, before what's left is killed.
const endGrace = 2 * time.Second

// detached is a command detach readied: whether kit ended it, what stops
// the fallback that kills what's left of its group once it's been ended a
// while, and what signals that group.
type detached struct {
	ended        atomic.Bool
	mu           sync.Mutex
	stopFallback func() bool
	group        func(syscall.Signal) error
}

// stop stops the fallback once the command's exited, when nothing's left
// of its group to kill: what is still has the rest of its grace.
func (d *detached) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopFallback != nil && errors.Is(d.group(0), syscall.ESRCH) {
		d.stopFallback()
	}
}

// ownSudo reports whether cmd is sudo as kit runs it, never asking at the
// terminal: -n never asks, -S asks on its input, -A asks kit (askpass). It
// stays in kit's session, as sudo holds a password only for the session
// it's given in (proven on macOS 26: a time stamp of another session isn't
// current), so that kit's sudos share the one kit gave it.
func ownSudo(cmd Command) bool {
	return filepath.Base(cmd.Name) == "sudo" && len(cmd.Args) > 0 && slices.Contains([]string{"-n", "-S", "-A"}, cmd.Args[0])
}

// converse runs c, the command cmd, detached by the clock k, answering
// what it asks on its standard error, as cmd says, on its standard input;
// what it printed, its prompts taken out.
func converse(ctx context.Context, c *exec.Cmd, cmd Command, k *clock) (ran, error) {
	in, err := c.StdinPipe()
	if err != nil {
		return ran{}, err
	}
	errs, err := c.StderrPipe()
	if err != nil {
		return ran{}, err
	}
	var out bytes.Buffer
	c.Stdout = &out
	d := detach(c, cmd, k)
	defer d.stop()
	if err := c.Start(); err != nil {
		return ran{}, err
	}
	defer running(c, cmd)()
	prompt := []byte(cmd.Asks)
	var said, pending []byte
	var answerErr error
	buf := make([]byte, 4096)
	for asked := 0; ; {
		n, readErr := errs.Read(buf)
		pending = append(pending, buf[:n]...)
		for answerErr == nil {
			i := bytes.Index(pending, prompt)
			if i < 0 {
				break
			}
			said, pending = append(said, pending[:i]...), pending[i+len(prompt):]
			answer, err := cmd.Answer(ctx, asked)
			asked++
			if err != nil {
				answerErr = err
				_ = in.Close()
				break
			}
			if _, err := io.WriteString(in, answer+"\n"); err != nil {
				answerErr = ErrAnsweredLate
				break
			}
		}
		// What could begin a prompt waits for what follows it.
		keep := min(len(pending), len(prompt)-1)
		said, pending = append(said, pending[:len(pending)-keep]...), pending[len(pending)-keep:]
		if readErr != nil {
			break
		}
	}
	said = append(said, pending...)
	_ = in.Close()
	err = c.Wait()
	switch {
	case errors.Is(answerErr, ErrAnsweredLate):
		err = errors.Join(err, answerErr)
	case answerErr != nil && err == nil:
		err = answerErr
	}
	return done(c, d, out.Bytes(), said), err
}

// Become replaces kit with the program at path, run with args in env, at
// kit's own terminal, as if it had been run there: it returns only when it
// can't.
func Become(path string, args, env []string) error {
	return syscall.Exec(path, append([]string{filepath.Base(path)}, args...), env)
}

// BecomeLoginShell replaces this process with shell, as a login shell, the
// way a terminal starts one: its name led by a dash. It returns only when
// it can't.
func BecomeLoginShell(shell string, env []string) error {
	return syscall.Exec(shell, []string{"-" + filepath.Base(shell)}, env)
}

// Environ is the environment cmd runs in: Env, cmd's own variables over
// it, then those its context sets; empty, never nil, with none, as exec
// takes nil for kit's own.
func (e Exec) Environ(ctx context.Context, cmd Command) ([]string, bool) {
	env := slices.Concat(e.Env, cmd.Env, SecretEnv(ctx))
	if env == nil {
		env = []string{}
	}
	return env, true
}

// Has reports whether the program name is on Path, or is a path to one.
func (e Exec) Has(name string) bool {
	_, err := e.Find(name)
	return err == nil
}

// program is the program c names, to find: a relative path from its Dir, as
// it runs there, never from kit's own directory.
func (c Command) program() string {
	if c.Dir != "" && strings.Contains(c.Name, "/") && !filepath.IsAbs(c.Name) {
		return filepath.Join(c.Dir, c.Name)
	}
	return c.Name
}

// Find finds the program name on Path, or checks a path to it.
func (e Exec) Find(name string) (string, error) {
	if strings.Contains(name, "/") {
		if executable(name) {
			return name, nil
		}
		return "", fmt.Errorf("%s: %w", name, ErrNotFound)
	}
	for _, dir := range e.Path {
		if program := filepath.Join(dir, name); executable(program) {
			return program, nil
		}
	}
	return "", fmt.Errorf("%s: %w on kit's PATH", name, ErrNotFound)
}

// executable reports whether path is a file anyone may run.
func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// lines splits what a command prints into lines as they come, giving each
// to each, one at a time: its output's and its errors' apart.
type lines struct {
	mu   sync.Mutex
	each func(string)
}

func (l *lines) stream(redraws bool) *lineStream { return &lineStream{lines: l, redraws: redraws} }

// lineStream is one of a command's streams, split into lines: a carriage
// return starts the line again, as a progress bar redraws it, but before a
// new line only ends it, as a terminal has it. returned is whether the last
// byte written was a carriage return: what comes next, in this write or the
// next, says which. redraws has each line a carriage return ends given too,
// as Command's Redraws says.
type lineStream struct {
	lines    *lines
	line     []byte
	returned bool
	redraws  bool
}

func (s *lineStream) Write(p []byte) (int, error) {
	s.lines.mu.Lock()
	defer s.lines.mu.Unlock()
	for _, b := range p {
		if s.returned && b != '\n' && b != '\r' {
			s.line = s.line[:0]
		}
		s.returned = b == '\r'
		switch b {
		case '\n':
			s.give()
		case '\r':
			if s.redraws {
				s.give()
			}
		default:
			s.line = append(s.line, b)
		}
	}
	return len(p), nil
}

// end gives what's left of the line, once the command is done.
func (s *lineStream) end() {
	s.lines.mu.Lock()
	defer s.lines.mu.Unlock()
	s.give()
}

func (s *lineStream) give() {
	if line := strings.TrimSpace(string(s.line)); line != "" {
		s.lines.each(string(s.line))
	}
	s.line = s.line[:0]
}
