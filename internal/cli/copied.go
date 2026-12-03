package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/kit/internal/kind"
	"github.com/leeovery/kit/internal/kinds"
	"github.com/leeovery/kit/internal/look"
	"github.com/leeovery/kit/internal/redact"
	"github.com/leeovery/kit/internal/runner"
)

// addLineCommands adds kit <kind> install and uninstall to cmd, for a kind
// whose command takes a line copied for its program (kind.LineHelp), as a
// README gives it, with kit and the kind's name in front: kit brew install
// --cask --force owner/tap/tool. The program runs it as given, then
// kit-config records each name it installed, or stops recording each it
// uninstalled: names alone, never the line's flags. A verb of more than
// one word has a command of kit's for each word before its last, as in kit
// gh extension install.
func addLineCommands(a *app, cmd *cobra.Command, d kind.Descriptor) {
	l := d.Help.Line
	noun, program := d.Name, l.Program
	install, uninstall := strings.Join(l.Install.Words, " "), strings.Join(l.Uninstall.Words, " ")
	installs := a.lineCommand(d, l.Install, true,
		fmt.Sprintf("Run a copied %s %s line, then declare what it installed", program, install),
		paragraphs(
			fmt.Sprintf("Run a line copied for %[1]s %[2]s, as a README gives it, with kit in front: kit %[3]s %[2]s %[4]s runs %[1]s %[2]s %[4]s, its output shown as it goes.", program, install, noun, l.Example),
			fmt.Sprintf("Then each name it installed is declared for this Mac, or every Mac with --shared, %s. "+
				"The line's flags are this install's alone: kit-config records the names. "+
				"A name installed already is declared too, and one that didn't install isn't. "+
				"%sThe change is committed and pushed to the config repository.", l.Declares, dryRunSaid(l.Install.DryRun, "declared")),
			fmt.Sprintf("Before anything runs, each name is checked as kit %[1]s add checks it, and the whole line is refused if one can't be declared. %[2]s", noun, l.Install.More),
			fmt.Sprintf("kit's own flags in the line are --shared, and --note, which records why after each name: %[1]s has neither. "+
				"kit's other flags, such as --plain, go before %[2]s, never in the line. "+
				"A file's path or an address, in place of a name, is refused before anything runs.", program, noun),
		))
	installs.Flags().Bool("shared", false, "declare for every Mac, not this one alone")
	installs.Flags().String("note", "", "why it's declared, kept after each name")
	uninstalls := a.lineCommand(d, l.Uninstall, false,
		fmt.Sprintf("Run a copied %s %s line, then undeclare what it uninstalled", program, uninstall),
		paragraphs(
			fmt.Sprintf("Run a line copied for %[1]s %[2]s, with kit in front, as kit %[3]s %[4]s does, "+
				"then take each name no longer installed out of this Mac's declarations file, by whichever name it's declared. "+
				"A name still installed stays declared. %[5]sThe change is committed and pushed to the config repository.", program, uninstall, noun, install, dryRunSaid(l.Uninstall.DryRun, "undeclared")),
			fmt.Sprintf("One declared for every Mac needs --shared, which takes it out of the shared file, every Mac's list: "+
				"without it, the whole line is refused before anything runs. %s", l.Uninstall.More),
			ownUninstallFlags(d),
		))
	uninstalls.Flags().Bool("shared", false, "take it out of the shared file, every Mac's list")
	if lineTies(d) {
		uninstalls.Flags().Bool("remove-lines", false, "take out the lines kit-config has for an app it uninstalls alone too, without asking")
		uninstalls.Flags().Bool("keep-lines", false, "keep the lines kit-config has for an app it uninstalls alone, without asking")
	}
	parentOf(cmd, l.Install, program).AddCommand(installs)
	parentOf(cmd, l.Uninstall, program).AddCommand(uninstalls)
}

// ownUninstallFlags is what an uninstall line's help says of kit's own
// flags in it.
func ownUninstallFlags(d kind.Descriptor) string {
	if !lineTies(d) {
		return fmt.Sprintf("kit's own flag in the line is --shared; kit's other flags go before %s.", d.Name)
	}
	return fmt.Sprintf("kit's own flags in the line are --shared, and --remove-lines and --keep-lines, which say what becomes of the lines kit-config has for an app it uninstalls alone, "+
		"as kit cask remove asks at a terminal: without a terminal, an app with such lines needs one. kit's other flags go before %s.", d.Name)
}

// dryRunSaid says a line with one of dryRun, a verb's flags for a dry run,
// has nothing done, as done says: "" for a verb without one.
func dryRunSaid(dryRun []string, done string) string {
	if len(dryRun) == 0 {
		return ""
	}
	return fmt.Sprintf("With %s, nothing is %s. ", strings.Join(dryRun, " or "), done)
}

// parentOf is the command under cmd that holds the command of v's last
// word: one for each word before it, going by its aliases too, made when
// it isn't there yet. A command of kit's own of the word holds nothing:
// another is made, so the two clash.
func parentOf(cmd *cobra.Command, v kind.LineVerb, program string) *cobra.Command {
	for _, word := range v.Words[:len(v.Words)-1] {
		i := slices.IndexFunc(cmd.Commands(), func(c *cobra.Command) bool { return c.Name() == word && !c.Runnable() })
		if i >= 0 {
			cmd = cmd.Commands()[i]
			continue
		}
		sub := &cobra.Command{Use: word, Aliases: v.Aliases[word], Short: fmt.Sprintf("Run a copied %s %s line", program, word)}
		cmd.AddCommand(sub)
		cmd = sub
	}
	return cmd
}

// paragraphs is a command's long help, of paragraphs, each wrapped to fit
// its plain help, as cobra prints it, whose text is the words given.
func paragraphs(paras ...string) string {
	wrapped := make([]string, len(paras))
	for i, p := range paras {
		wrapped[i] = strings.Join(look.Wrap(p, 78), "\n")
	}
	return strings.Join(wrapped, "\n\n")
}

// lineCommand is kit <kind> <verb>, running a line copied for d's
// program's verb v, which installs or uninstalls. cobra reads none of its
// flags, as the line's are the program's: kit's own in it are picked out
// by hand (readLine), and kit's other flags, before its name, are read as
// it starts (lineAfter).
func (a *app) lineCommand(d kind.Descriptor, v kind.LineVerb, installs bool, short, long string) *cobra.Command {
	var named, given []string
	h := d.Help.Line
	return &cobra.Command{
		Use:                v.Words[len(v.Words)-1] + " " + cmp.Or(h.Usage, "<name>..."),
		Aliases:            v.Aliases[v.Words[len(v.Words)-1]],
		Short:              short,
		Long:               long,
		DisableFlagParsing: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) (err error) {
			named, given, err = a.lineAfter(cmd)
			return err
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := readLine(given, installs, lineTies(d))
			switch {
			case err != nil:
				return usageError{err}
			case l.help:
				return cmd.Help()
			}
			if l.names, err = h.Names(l.args); err != nil {
				return errors.New(redact.Text(err.Error()))
			}
			l.names, l.verb, l.installs = once(l.names), v.Words, installs
			l.typed = named[len(named)-len(v.Words):]
			l.dryRun = slices.ContainsFunc(l.args, func(arg string) bool { return slices.Contains(v.DryRun, arg) })
			command := strings.Join(slices.Concat([]string{d.Name}, v.Words, l.args), " ")
			return a.preparedAs(cmd.Context(), command, d.Name+"-"+strings.Join(v.Words, "-"), func(ctx context.Context, r *run) error {
				return a.runLine(ctx, r, d, l)
			})
		},
	}
}

// lineAfter reads kit's own flags before cmd's name in kit's command line,
// cmd being one that takes a line copied for a program, as kit starts, and
// returns the words that named cmd, as typed, aliases and all, and the
// line: what's after them. cobra gives cmd both, run together, and the
// line can hold flags of kit's names, as brew's --verbose, which are the
// program's. kit's own take no values, so a word that isn't a flag is a
// command's name.
func (a *app) lineAfter(cmd *cobra.Command) (named, line []string, err error) {
	words := len(strings.Fields(cmd.CommandPath())) - 1
	var before []string
	for i, arg := range a.args {
		if strings.HasPrefix(arg, "-") {
			before = append(before, arg)
			continue
		}
		if named = append(named, arg); len(named) < words {
			continue
		}
		if err := cmd.InheritedFlags().Parse(before); err != nil {
			return nil, nil, usageError{err}
		}
		a.ready(cmd)
		return named, a.args[i+1:], nil
	}
	return nil, nil, fmt.Errorf("%s isn't in kit's command line", cmd.CommandPath())
}

// copiedLine is a line copied for a kind's program: the program's verb, as
// words, and as typed, which the program runs, an alias perhaps, as npm's
// i; whether it installs; the arguments after it, kit's own flags taken
// out: --shared; --note, for an install; --remove-lines and --keep-lines,
// for an uninstall whose things can be apps with lines of their own; and
// -h or --help, which show kit's help; the names in it; and whether it's a
// dry run.
type copiedLine struct {
	verb, typed            []string
	args, names            []string
	installs, dryRun       bool
	shared, help           bool
	removeLines, keepLines bool
	note                   string
}

// errNoteUninstalling is --note given to an uninstall; errLinesInstalling,
// --remove-lines or --keep-lines given to an install.
var (
	errNoteUninstalling = errors.New("--note records why a name's declared: an uninstall declares nothing, so takes none")
	errLinesInstalling  = errors.New("--remove-lines and --keep-lines say what becomes of an uninstalled app's lines: an install takes neither")
)

// readLine takes kit's own flags out of args, a line copied for a program,
// --note among them for an install, its value after it or after an =, and,
// for a program whose things can be apps with lines of their own (ties),
// --remove-lines and --keep-lines.
func readLine(args []string, installs, ties bool) (copiedLine, error) {
	var l copiedLine
	for i := 0; i < len(args); i++ {
		arg := args[i]
		note, noted := strings.CutPrefix(arg, "--note=")
		lines := ties && (arg == "--remove-lines" || arg == "--keep-lines")
		switch {
		case arg == "--shared":
			l.shared = true
		case lines && installs:
			return l, errLinesInstalling
		case lines:
			l.removeLines = l.removeLines || arg == "--remove-lines"
			l.keepLines = l.keepLines || arg == "--keep-lines"
		case arg == "-h" || arg == "--help":
			l.help = true
		case (noted || arg == "--note") && !installs:
			return l, errNoteUninstalling
		case noted:
			l.note = note
		case arg == "--note" && i+1 < len(args):
			i++
			l.note = args[i]
		case arg == "--note":
			return l, errors.New("--note needs a value: why it's declared")
		default:
			l.args = append(l.args, arg)
		}
	}
	if l.removeLines && l.keepLines {
		return l, errors.New("--remove-lines or --keep-lines, not both")
	}
	return l, nil
}

// lineTies reports whether d's line can name things whose apps have lines
// of their own, as a cask's in brew's does (kind.Help's Ties).
func lineTies(d kind.Descriptor) bool {
	names := []string{d.Name}
	if d.Help.Line.Kinds != nil {
		names = d.Help.Line.Kinds(nil)
	}
	return slices.ContainsFunc(names, func(name string) bool {
		k, _ := kinds.Named(name)
		return k.Help != nil && k.Help.Ties
	})
}

// copiedKinds are the run's kind d describes, which runs a line, as a kind
// and as what runs it; and the kinds the things args, its line, names can
// be, in the order its program takes a name more than one has: its own
// alone, unless its help says otherwise.
func copiedKinds(r *run, d kind.Descriptor, args []string) (kind.Kind, kind.Liner, []kind.Kind, error) {
	k, err := r.kindNamed(d.Name)
	if err != nil {
		return nil, nil, nil, err
	}
	liner, ok := k.(kind.Liner)
	if !ok {
		return nil, nil, nil, fmt.Errorf("kit %s runs no line of %s's", d.Name, d.Help.Line.Program)
	}
	names := []string{d.Name}
	if d.Help.Line.Kinds != nil {
		names = d.Help.Line.Kinds(args)
	}
	var ks []kind.Kind
	for _, name := range names {
		k, err := r.kindNamed(name)
		if err != nil {
			return nil, nil, nil, err
		}
		ks = append(ks, k)
	}
	return k, liner, ks, nil
}

// lookup finds what a line's names are installed as, of kinds, the kinds
// its things can be, each kind's things listed once, and each name's full
// name resolved once.
type lookup struct {
	kinds  []kind.Kind
	names  []string
	listed map[string]listing
	full   map[string]string
}

// newLookup is a lookup of names, things of kinds, as they are now.
func newLookup(kinds []kind.Kind, names []string) *lookup {
	return &lookup{kinds: kinds, names: names, listed: map[string]listing{}, full: map[string]string{}}
}

// listing is what a kind has installed, as listed, or why it couldn't be.
type listing struct {
	all []kind.Installed
	err error
}

// as is the kind of kinds name is installed as: the first listing it by
// the name given; else the first listing it by its full name, as that
// kind resolves it, as an alias names a formula; nil for none.
func (l *lookup) as(ctx context.Context, name string) (kind.Kind, error) {
	for _, resolve := range []bool{false, true} {
		for _, k := range l.kinds {
			if in, err := l.lists(ctx, k, name, resolve); err != nil || in {
				return k, err
			}
		}
	}
	return nil, nil
}

// lists reports whether k has name installed: by the name given; or, with
// resolve, by its full name, as k resolves it.
func (l *lookup) lists(ctx context.Context, k kind.Kind, name string, resolve bool) (bool, error) {
	all, err := l.list(ctx, k)
	switch {
	case err != nil:
		return false, err
	case listsName(k, all, name):
		return true, nil
	case !resolve:
		return false, nil
	}
	full, err := l.resolved(ctx, k, name)
	return full != "" && listsName(k, all, full), err
}

// settle is the kind of kinds name is, and whether it's installed: the
// one it's installed as; else the first that knows it, as its program
// installs a name more than one kind has; nil when none does.
func (l *lookup) settle(ctx context.Context, name string) (kind.Kind, bool, error) {
	if k, err := l.as(ctx, name); err != nil || k != nil {
		return k, k != nil, err
	}
	for _, k := range l.kinds {
		full, err := l.resolved(ctx, k, name)
		if err != nil || full != "" {
			return k, false, err
		}
	}
	return nil, false, nil
}

// resolved is name's full name, as k resolves it, once: "" when k doesn't
// know it.
func (l *lookup) resolved(ctx context.Context, k kind.Kind, name string) (string, error) {
	key := k.Name() + ":" + name
	if full, ok := l.full[key]; ok {
		return full, nil
	}
	full, err := kind.Resolve(ctx, k, []string{name})
	if err != nil {
		return "", err
	}
	l.full[key] = full[name]
	return full[name], nil
}

// list is what k has installed, listed the first time it's asked: nothing
// while k's program isn't installed.
func (l *lookup) list(ctx context.Context, k kind.Kind) ([]kind.Installed, error) {
	if got, ok := l.listed[k.Name()]; ok {
		return got.all, got.err
	}
	all, err := kind.InstalledOf(ctx, k, l.names)
	if errors.Is(err, runner.ErrNotFound) {
		all, err = nil, nil
	}
	l.listed[k.Name()] = listing{all: all, err: err}
	return all, err
}

// listsName reports whether all, k's things, holds name, by k's key, in
// any case, as a package's name is taken: npm's typescript@5 is the
// typescript it lists.
func listsName(k kind.Kind, all []kind.Installed, name string) bool {
	key := kind.KeyOf(k)
	return slices.ContainsFunc(all, func(it kind.Installed) bool { return strings.EqualFold(key(it.Name), key(name)) })
}

// sameName reports whether a and b, names of k's things, are the same
// thing: by k's key, in any case, for a kind that matches by key (Keyed);
// else as sameThing has them, a tap's thing by its short name or its full
// one. A key never goes by a short name, as npm's @scope/tool isn't tool.
func sameName(k kind.Kind, a, b string) bool {
	if kd, ok := k.(kind.Keyed); ok {
		return strings.EqualFold(kd.Key(a), kd.Key(b))
	}
	return sameThing(strings.ToLower(a), strings.ToLower(b))
}

// declaredAs are the names each of names, things of k, is declared by in
// this Mac's list, shared or its own: as given, as k matches them
// (sameName); else, with resolve, by any that's the same thing as k
// resolves them, as an alias, resolved all at once.
func declaredAs(ctx context.Context, r *run, k kind.Kind, names []string, resolve bool) (map[string][]string, error) {
	declared := r.lists[k.Name()].Names()
	key := kind.KeyOf(k)
	as := map[string][]string{}
	var unmatched []string
	for _, name := range names {
		if i := slices.IndexFunc(declared, func(d string) bool { return sameName(k, d, name) }); i >= 0 {
			as[name] = declared[i : i+1]
		} else {
			unmatched = append(unmatched, name)
		}
	}
	if !resolve || len(unmatched) == 0 || len(declared) == 0 {
		return as, nil
	}
	full, err := kind.Resolve(ctx, k, once(slices.Concat(unmatched, declared)))
	if err != nil {
		return nil, err
	}
	for _, name := range unmatched {
		if thing, ok := full[name]; ok {
			as[name] = slices.DeleteFunc(slices.Clone(declared), func(d string) bool { return !strings.EqualFold(key(full[d]), key(thing)) })
		}
	}
	return as, nil
}
