package runner

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/redact"
)

// Hidden returns r with the secrets each command's context sets
// (SecretValues) hidden in all the command gives back: each line it prints
// as it runs, its output (but a secret's, which its caller keeps whole),
// and its error (HideIn). It sees what's set by the runners above it, so it
// goes beneath any that add a secret.
func Hidden(r Runner) Runner {
	return hidden{runner: r}
}

type hidden struct{ runner Runner }

func (h hidden) Find(name string) (string, error) { return Find(h.runner, name) }

func (h hidden) Has(name string) bool { return Has(h.runner, name) }

func (h hidden) Environ(ctx context.Context, cmd Command) ([]string, bool) {
	return Environ(ctx, h.runner, cmd)
}

func (h hidden) Run(ctx context.Context, cmd Command) (Result, error) {
	secrets := SecretValues(ctx)
	if len(secrets) == 0 {
		return h.runner.Run(ctx, cmd)
	}
	if lines := cmd.Lines; lines != nil {
		cmd.Lines = func(line string) { lines(Hide(line, secrets...)) }
	}
	res, err := h.runner.Run(ctx, cmd)
	res.Stderr = []byte(Hide(string(res.Stderr), secrets...))
	if !cmd.Secret {
		res.Stdout = []byte(Hide(string(res.Stdout), secrets...))
	}
	return res, HideIn(err, secrets...)
}

// Hide is text with each of secrets replaced by redact's placeholder: their
// exact values alone, never what's only shaped like a token, so what reads
// text, as a program's output, still reads it as it was. The longest go
// first, so one that holds another is hidden whole.
func Hide(text string, secrets ...string) string {
	for _, secret := range longestFirst(secrets) {
		text = strings.ReplaceAll(text, secret, redact.Placeholder)
	}
	return text
}

// longestFirst are secrets but the empty, the longest first.
func longestFirst(secrets []string) []string {
	out := slices.DeleteFunc(slices.Clone(secrets), func(s string) bool { return s == "" })
	slices.SortFunc(out, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return out
}

// HideIn is err with each of secrets hidden in it (Hide), through all it
// wraps or joins. Each ExitError in it is made again, its command hidden
// and its last line taken again from what it printed once that's hidden,
// so a secret the line's cut split can't show its start; what wraps one
// says the new one's words. What it wraps that holds no secret is kept as
// it was, for errors.Is and errors.As.
func HideIn(err error, secrets ...string) error {
	if err == nil || len(longestFirst(secrets)) == 0 {
		return err
	}
	h := hider{secrets: secrets}
	hid, _ := h.hide(err)
	return hid
}

// hider hides secrets in an error's tree, noting each ExitError it made
// again with the one it was made from, for what wraps it to say.
type hider struct {
	secrets []string
	exits   [][2]*ExitError
}

// hide is err with the secrets hidden in it, and whether that changed it:
// errors aren't all comparable, as a slice of them isn't.
func (h *hider) hide(err error) (error, bool) {
	switch e := err.(type) {
	case *ExitError:
		made := NewExitError(Hide(e.Command, h.secrets...), e.Code, []byte(Hide(e.FullStderr, h.secrets...)))
		if e.FullStderr == "" {
			made.Stderr = Hide(e.Stderr, h.secrets...)
		}
		h.exits = append(h.exits, [2]*ExitError{e, made})
		return made, true
	case interface{ Unwrap() []error }:
		return h.wrapping(err, e.Unwrap())
	case interface{ Unwrap() error }:
		return h.wrapping(err, []error{e.Unwrap()})
	}
	if text := Hide(err.Error(), h.secrets...); text != err.Error() {
		return hiddenError{text: text}, true
	}
	return err, false
}

// wrapping is err, which wraps inner, with the secrets hidden in it and in
// each of inner: err itself when none holds one.
func (h *hider) wrapping(err error, inner []error) (error, bool) {
	changed := false
	hid := make([]error, 0, len(inner))
	for _, e := range inner {
		if e == nil {
			continue
		}
		made, did := h.hide(e)
		changed = changed || did
		hid = append(hid, made)
	}
	text := err.Error()
	for _, pair := range h.exits {
		text = strings.ReplaceAll(text, pair[0].Error(), pair[1].Error())
	}
	text = Hide(text, h.secrets...)
	if !changed && text == err.Error() {
		return err, false
	}
	return hiddenError{text: text, errs: hid}, true
}

// hiddenError is an error said with secrets hidden, wrapping what it wraps
// with them hidden too.
type hiddenError struct {
	text string
	errs []error
}

func (e hiddenError) Error() string   { return e.text }
func (e hiddenError) Unwrap() []error { return e.errs }
