package kind

import (
	"cmp"
	"sync"

	"github.com/leeovery/kit/internal/config"
	"github.com/leeovery/kit/internal/engine"
	"github.com/leeovery/kit/internal/runner"
)

// Descriptor is everything kit's shared code knows of a kind, declared in
// the kind's own package: its names, the section declaring it, its command,
// where its step runs and how it's made. Adding a kind is its package and
// its descriptor in the list of kinds; nothing else names it.
type Descriptor struct {
	// Name names the kind, its things, its step and its command, as in
	// brew; the kind it makes is named so too.
	Name string
	// Label names its step and its row in kit's reports, as its section is
	// named, cased: Homebrew formulae for [homebrew formulae].
	Label string
	// Group is what its things are, as kit's help groups its command and
	// kit's reports count them.
	Group Group
	// Section is how its section in a declarations file reads, its Kind
	// the kind's Name.
	Section config.Section
	// Help is its command, kit <name>, adding and removing its things: nil
	// for a kind with a command of its own.
	Help *Help
	// Apps says its things are apps (Leaver): removing one asks what
	// becomes of the files and settings it leaves, and the settings kit
	// prefs kept for one not installed are restored once it is.
	Apps bool
	// Row is the row of applying's screen it sits in, as in Developer tools.
	Row string
	// Installing and Removing are putting one of its things on the Mac and
	// taking one off, in its own words: zero for InstallWords and
	// UninstallWords.
	Installing, Removing Words
	// Tool is what its commands run, as the person knows it, when its row's
	// raw view is that tool's own output, as Homebrew's is: "" for none.
	Tool string
	// Needs are the steps that must stand ok before it's checked or
	// applied: those its Setup makes.
	Needs []string
	// After are the kinds it's applied after, when the run has them, as
	// what they put in place is its own data: login items after the apps
	// they open; or kit's own steps, as the data restore, whose folders it
	// writes into.
	After []string
	// Setup makes the steps the kind needs that are its own, as Homebrew's
	// installs Homebrew for its formulae and casks: in a run only with a
	// kind needing them, once however many do. Nil for none.
	Setup func(*Deps) []engine.Step
	// New makes the kind.
	New func(*Deps) Kind
}

// Words are doing something to a thing, as kit says it: its label, a word
// or two, as a choice offers it; what it does, as the choice says; what
// it's called while it's done; and once it's done, as a result says.
type Words struct{ Label, Does, Doing, Done string }

// InstallWords and UninstallWords are installing and uninstalling a
// package or an app, as most kinds' things are put on the Mac and taken
// off.
var (
	InstallWords   = Words{Label: "Install", Does: "install it", Doing: "installing", Done: "installed"}
	UninstallWords = Words{Label: "Uninstall", Does: "uninstall it", Doing: "uninstalling", Done: "uninstalled"}
)

// Installs is putting one of its things on the Mac, in its words.
func (d Descriptor) Installs() Words { return cmp.Or(d.Installing, InstallWords) }

// Removes is taking one of its things off the Mac, in its words.
func (d Descriptor) Removes() Words { return cmp.Or(d.Removing, UninstallWords) }

// Group is what a kind's things are: packages, settings, or secrets.
type Group string

const (
	Packages Group = "packages"
	Settings Group = "settings"
	Secrets  Group = "secrets"
)

// Help is a kind's command in kit's help, kit <name>: what it manages, and
// what adding and removing do.
type Help struct {
	What, Add, Remove string
	// Leaves is, for a kind whose things are apps, what one leaves behind
	// when it's uninstalled, and Takes what removing that takes: "" for
	// another kind.
	Leaves, Takes string
	// Ties is, for a kind whose things install apps (AppInstaller), that
	// removing one finds the lines kit-config has for its app alone, and
	// offers to take them out too.
	Ties bool
	// Switch is, for a kind whose things can be declared off and kept
	// (Switcher), its commands turning them off and on: nil for none.
	Switch *SwitchHelp
	// Line is, for a kind whose command takes a line copied for its
	// program (Liner), what's in such a line: nil for none.
	Line *LineHelp
	// One is one of its things, as a line's results name what each name
	// installed as, when it could be more than one kind's: a cask.
	One string
}

// LineHelp is how a kind's command takes a line copied for its program,
// as a README gives it, with kit in front, as in kit brew install --cask
// firefox: the program, as typed; and its verbs that install and
// uninstall, each a command of kit's of the same words.
type LineHelp struct {
	Program            string
	Install, Uninstall LineVerb
	// Example is a line's arguments, as its help shows one; Declares says
	// what each name the line installed is declared as; Usage is what its
	// commands' usage shows after the verb: "<name>..." when "".
	Example, Declares, Usage string
	// Zap is the flag an uninstall removes what an app leaves with, as
	// kit's --zap does: "" for none.
	Zap string
	// Names are the names in a line's arguments, its flags and their
	// values left out: an error when there are none, or one is something
	// kit-config can't declare, as a file's path or an address.
	Names func(args []string) ([]string, error)
	// Kinds are the kinds' names a line's things can be, as its arguments
	// say, in the order the program takes a name more than one has: the
	// kind's own alone when nil.
	Kinds func(args []string) []string
}

// LineVerb is a verb of a program's a line starts with: its words, as in
// gh's extension install, each a command of kit's holding the next; the
// other words each goes by, by the word, as gh's ext for extension and
// npm's i for install; its flags that have the program only say what it
// would do, so a line with one declares and undeclares nothing; and what
// else its command's help says, of what kit does for the program.
type LineVerb struct {
	Words   []string
	Aliases map[string][]string
	DryRun  []string
	More    string
}

// SwitchHelp is what kit <name> on and off do, for a kind whose things can
// be declared off and kept.
type SwitchHelp struct {
	On, Off string
	// Naming says how a thing is named for them, when that needs saying, as
	// a project's MCP server is.
	Naming string
	// Holder is what has the kind's things on the Mac, as kit's words name
	// it when one's removed: Claude Code.
	Holder string
}

// Switcher is a kind whose things can be declared off, kept in the config
// but not installed (config.Entry.Off), and on again.
type Switcher interface {
	// SetOff is a thing's declared value, value, with it declared off, or
	// on.
	SetOff(value string, off bool) (string, error)
}

// Deps are what every kind is made from: the runner its commands go
// through, the user's home, XDG's config folder there ("" for the default)
// and kit's state folder, the backup tools the Mac uses, by the names its
// [backups] section gives them, the folders apps are installed in, whether
// kit prefs keeps a key of a domain, as a [prefs keys] line does (nil for
// none), and what kinds share, made once for them all.
type Deps struct {
	Run                        runner.Runner
	Home, ConfigHome, StateDir string
	Backups                    []string
	AppDirs                    []string
	PrefsKeeps                 func(domain, key string) bool

	mu     sync.Mutex
	shared map[any]any
}

// Key is what a thing kinds share is kept by: each NewKey makes is its own,
// holding a T alone, so no two kinds can take each other's by mistake.
type Key[T any] struct{ name string }

// NewKey is a key of its own for a T kinds share, named for what it is.
func NewKey[T any](name string) *Key[T] { return &Key[T]{name: name} }

// Share is the thing key keeps that the kinds made from d share, made by
// build the first time one asks for it: Homebrew's formulae and casks share
// Homebrew, taking turns with its lock.
func Share[T any](d *Deps, key *Key[T], build func() T) T {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v, ok := d.shared[key]; ok {
		return v.(T)
	}
	if d.shared == nil {
		d.shared = map[any]any{}
	}
	v := build()
	d.shared[key] = v
	return v
}
