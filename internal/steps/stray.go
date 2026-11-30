package steps

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/kit/internal/check"
	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/runner"
)

// Repo is the config repository the lines of the user's own run in: its
// folder, and the Macs kit.toml names.
type Repo struct {
	Dir  string
	Macs []string
}

// Stray is a path a line of the user's own names in a Mac's folder other
// than its own: copied with a Mac's folder, the line still runs the first
// Mac's file, and fails once that folder's gone.
type Stray struct {
	// Path is where it is in the config repository, as in
	// laptop/jobs/go-cache; Copy is where the same path is in the line's
	// own folder, as in studio/jobs/go-cache, and There whether it's there.
	Path, Copy string
	There      bool
	// Instead is the copy as the line can name it, as in jobs/go-cache, or
	// ./tidy, as a bare name is found on kit's PATH.
	Instead string
}

// Strays are the paths cmd, the command of e, names in a Mac's folder other
// than the one of e's declarations file, each once: a Mac's that kit.toml
// names, or a folder the repository no longer has, as a removed Mac's. A
// relative one is the path it is as cmd runs, from its folder.
func (r Repo) Strays(e config.Entry, cmd runner.Command) []Stray {
	if cmd.Name == "" {
		return nil
	}
	var strays []Stray
	for _, w := range slices.Concat([]string{cmd.Name}, cmd.Args) {
		s, ok := r.stray(e.Scope, cmd.Dir, w)
		if ok && !slices.ContainsFunc(strays, func(t Stray) bool { return t.Path == s.Path }) {
			strays = append(strays, s)
		}
	}
	return strays
}

// stray is the stray word is, in a line of scope's run in dir, if it is one.
func (r Repo) stray(scope, dir, word string) (Stray, bool) {
	path := word
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	rel, err := filepath.Rel(r.Dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return Stray{}, false
	}
	folder, within, _ := strings.Cut(rel, string(filepath.Separator))
	if strings.HasPrefix(folder, ".") || strings.EqualFold(folder, scope) || !r.macFolder(folder, within != "") {
		return Stray{}, false
	}
	s := Stray{Path: rel, Copy: filepath.Join(scope, within), Instead: within}
	_, err = os.Stat(filepath.Join(r.Dir, s.Copy))
	s.There = err == nil
	if !strings.Contains(within, string(filepath.Separator)) {
		s.Instead = "./" + within
	}
	if strings.HasSuffix(word, "/") {
		s.Path, s.Copy = s.Path+"/", s.Copy+"/"
		if !strings.HasSuffix(s.Instead, "/") {
			s.Instead += "/"
		}
	}
	return s, true
}

// macFolder reports whether folder, at the top of the repository, is a
// Mac's: one kit.toml names, its case aside, as the Mac's disk has it; or,
// for a word naming a path within it, one the repository doesn't have, as
// a removed Mac's.
func (r Repo) macFolder(folder string, within bool) bool {
	if slices.ContainsFunc(r.Macs, func(m string) bool { return strings.EqualFold(m, folder) }) {
		return true
	}
	_, err := os.Stat(filepath.Join(r.Dir, folder))
	return within && errors.Is(err, fs.ErrNotExist)
}

// Item is the stray as kit status says it: an item, its id within id,
// named for e, the line naming it, saying what the line can say instead.
func (s Stray) Item(id string, e config.Entry) check.Item {
	whose := "another Mac's"
	if e.Scope == config.Shared {
		whose = "a Mac's"
	}
	instead := e.Pos() + " can say " + s.Instead + ", the copy at " + s.Copy
	if !s.There {
		instead = "copy it to " + s.Copy + ", then " + e.Pos() + " can say " + s.Instead
	}
	return check.Item{
		ID: id + ":" + s.Path, State: Problem,
		Name:   e.Name + ": " + s.Path + " is in " + whose + " folder",
		Detail: instead,
	}
}
