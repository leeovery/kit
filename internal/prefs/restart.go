package prefs

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/runner"
	"github.com/leeovery/kit/internal/wildmatch"
)

// restartOption names the process a [prefs keys] or [prefs files] line
// restarts once what it names is put back, so the process reads it.
const restartOption = "--restart"

// readRestart reads the options of a line of section: --restart and a
// process's name, if any; and its other words, in order.
func readRestart(section, options string) (restart string, rest []string, err error) {
	words, err := config.Words(options)
	if err != nil {
		return "", nil, err
	}
	for i := 0; i < len(words); i++ {
		w := words[i]
		switch {
		case w == restartOption && restart != "":
			return "", nil, fmt.Errorf("%s is there twice: a line restarts one process", restartOption)
		case w == restartOption && (i+1 == len(words) || strings.HasPrefix(words[i+1], "-")):
			return "", nil, fmt.Errorf("%s needs a process's name after it, as in %s Dock", restartOption, restartOption)
		case w == restartOption:
			i++
			restart = words[i]
		case strings.HasPrefix(w, "-"):
			return "", nil, fmt.Errorf("%q isn't one of %s's options: %s", w, section, restartOption)
		default:
			rest = append(rest, w)
		}
	}
	return restart, rest, nil
}

// File is a settings file prefs keeps, as a [prefs files] line declares
// it: its path from ~ (or /), a folder or a glob standing for each file it
// holds or matches; and the process restarted once one is put back, so it
// reads it, if any.
type File struct {
	Path    string
	Restart string
}

// ParseFile reads a [prefs files] line: its path, then --restart and a
// process's name, if any. A line that doesn't read so is refused, saying
// where.
func ParseFile(e config.Entry) (File, error) {
	restart, rest, err := readRestart("[prefs files]", e.Value)
	if err == nil && len(rest) > 0 {
		err = fmt.Errorf("%q isn't one of [prefs files]'s options: %s", rest[0], restartOption)
	}
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", e.Pos(), err)
	}
	return File{Path: e.Name, Restart: restart}, nil
}

// restartFor notes in restart the process each [prefs files] line naming
// target, a file put back, restarts: a line naming the file, or a folder
// holding it, or a glob matching either.
func (p *Prefs) restartFor(target string, restart map[string]bool) {
	for _, f := range p.Lists.Files {
		if f.Restart != "" && covers(filepath.Clean(p.expand(f.Path)), target) {
			restart[f.Restart] = true
		}
	}
}

// covers reports whether path, a [prefs files] line's, expanded, is
// target, or a folder holding it, a glob matching as rsync matches one.
func covers(path, target string) bool {
	for at := target; ; at = filepath.Dir(at) {
		if wildmatch.Match(path, at) {
			return true
		}
		if at == filepath.Dir(at) {
			return false
		}
	}
}

// restartAll restarts each process of restart, once.
func (p *Prefs) restartAll(ctx context.Context, restart map[string]bool) {
	for _, process := range slices.Sorted(maps.Keys(restart)) {
		// One not running reads its settings as it starts.
		_, _ = p.Run.Run(ctx, runner.Command{Name: "killall", Args: []string{process}})
	}
}
