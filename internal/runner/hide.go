package runner

import (
	"errors"
	"strings"

	"github.com/leeovery/kit/internal/redact"
)

// Hide is text with each of secrets replaced by redact's placeholder: their
// exact values alone, never what's only shaped like a token, so what reads
// text, as a program's output, still reads it as it was.
func Hide(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, redact.Placeholder)
		}
	}
	return text
}

// HideIn is err with each of secrets hidden in it (Hide). An ExitError in
// it is made again from what its command printed, once that's hidden, so a
// secret its last line cut short can't show its start; an error wrapping
// one says the new one's words, and finds it first (errors.As), the rest
// still in it.
func HideIn(err error, secrets ...string) error {
	if err == nil || len(secrets) == 0 {
		return err
	}
	text := err.Error()
	exit, ok := errors.AsType[*ExitError](err)
	if !ok {
		if hidden := Hide(text, secrets...); hidden != text {
			return hiddenError{text: hidden, errs: []error{err}}
		}
		return err
	}
	hidden := NewExitError(exit.Command, exit.Code, []byte(Hide(exit.FullStderr, secrets...)))
	if error(exit) == err {
		return hidden
	}
	text = Hide(strings.ReplaceAll(text, exit.Error(), hidden.Error()), secrets...)
	return hiddenError{text: text, errs: []error{hidden, err}}
}

// hiddenError is an error said with secrets hidden, wrapping what it hides
// them in.
type hiddenError struct {
	text string
	errs []error
}

func (e hiddenError) Error() string   { return e.text }
func (e hiddenError) Unwrap() []error { return e.errs }
