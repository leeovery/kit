# A new Mac

What a change has to survive: a blank Mac, set up from kit-config months
from now, by a person who may not be watching.

## The boot

One line pasted into Terminal downloads kit and runs `kit bootstrap`: it
signs in to GitHub on the person's phone, asks which Mac this is and for
the administrator's password once, then installs Homebrew, the terminal
kit.toml names and kit-config, links its files, and installs kit itself
through Homebrew. It carries on in that terminal with the whole of
`kit apply`, from Homebrew's kit; the download is removed.

The config is the person's repository named kit-config, or the one
`--config owner/name` names; the one-line install gives no flags. With
neither, at a terminal, the boot asks in GitHub's row: one of their
private repositories, picked from a list (never looked inside), one named
as owner/name, or a new one created, private, kit-config suggested. One
without a kit.toml is refused and the question asked again. A new or
empty one starts kit-config on this Mac: the boot asks which terminal the
Mac uses, then, once it's cloned, writes kit.toml (this Mac the primary,
that terminal) and the Mac's folder with an empty declarations file (no
shared folder: kit makes it with the first `--shared`), commits them and
pushes, only to a repository proven private. Without a terminal, the
question of which is the config stops it, naming `--config`: a new config
is made at a terminal, or with `kit setup` on a Mac in use.
An empty one named with `kit bootstrap --config` starts with no terminal,
the boot staying in Terminal; `kit terminal <name>` names one after.

So when `kit apply` starts: Homebrew, its kit and the terminal are there,
gh is signed in to GitHub, kit-config is cloned and its files linked, and
nothing else of the person's is.

## The run

`kit apply` builds its steps from kit-config for that Mac, and orders them:

- by what kit itself needs: Homebrew before its formulae and casks, git's
  settings after the secrets, login items and apps' settings after the
  casks and App Store apps;
- by what kit-config says: `--after` and `--before` on steps, on steps
  done by hand, on features' and list sections' headers, and `--secret`;
- and nothing else. The rest runs side by side, a few at a time, in no
  order you can rely on, whatever order it ran in last time.

A step waiting for one of another step's things (`--after cask:firefox`)
starts once that thing is in, or once its step has finished, failed or
not: a wait never hangs the run. A thing that didn't come leaves the step
unapplied.

A step that fails holds back what kit-config places after it: a step
`--after` it, or one it's `--before`, a list section's lines and a
`[manual]` line `--after` it aren't applied that run, each saying which
step failed, and the next kit apply tries again. A step held back holds
back what's placed after it in turn, down the chain, naming the step that
failed. One that ends needing attention holds nothing back, and nor do
kit's own orders.

Partway through:

- The password manager's sign-in is a card the person answers; secrets
  sync after it, and what's held for a secret waits for it.
- Steps done by hand that something waits on come up as cards when their
  turn comes; the rest come up at the end. The person may be away.
- Installs that need an administrator's password use the one asked for at
  the start.
- Apps' settings are restored once every cask and App Store app is in.

Name what a step needs (`--after`, `--secret`) so it's there in the first
run. A step whose check exits 3 isn't applied for the rest of that run: the
person runs `kit apply` again later, and it's applied then. Exit 3 is only
the safety net. A check that needs one of its own secrets says not
done (exit 1) when it hasn't synced yet, never 3: kit waits for it inside
apply.

## The person's data

The boot is the one trigger for the data restore, which brings the paths
`[restore]` lists back: code, history, ledgers, tools' state. Nothing else
comes: kit rebuilds the rest from kit-config. It runs on a Mac the boot has
just named, in one of two cases:

- A Mac started from another (the boot's "start from a Mac", or
  `kit machine add --from`), which carries its `[restore]` list in its
  copied declarations: from the Mac it started from, over the local
  network, while it answers, reached at the local hostname kit-config
  records for it and known by its SSH host key (`local_hostname` and
  `host_key` in kit.toml, which `kit apply` on that Mac records with its
  remote-login feature on; without them, the old Mac isn't reached);
  else its Time Machine disk, attached, or Arq's backup, which the person
  restores in Arq for kit to put in place
  (`kit apply --restore-from time-machine|arq`; `mac` goes back to the old
  Mac).
- A Mac clean-installed under its own name (the boot naming a Mac
  kit-config has, with no `from`): from its own backups, a card asking at
  once for its Time Machine disk or Arq, or to restore nothing, the answer
  for a Mac already in use, or one starting afresh.

- When: once Homebrew's rsync is installed and, copying from the old Mac,
  the secrets have synced. Claude Code's MCP servers and skills, and a
  step declared `--after restore` wait for it; nothing else does, so a
  step of your own that writes into a listed folder must say
  `--after restore`. If the restore fails, what's declared
  `--after restore` waits for the next kit apply; MCP servers and skills
  go on. Linked files and apps' settings don't wait: the
  copy leaves them out. It runs beside the rest, so the long copy holds up
  nothing quick. Once it's done, it leaves `kit apply` and `kit status`. A
  Mac whose `[restore]` lists nothing at the boot is done at its first
  `kit apply`.
- What it leaves out: what kit links, prefs saves or a kind puts in place
  (Claude Code's skills, the files secrets fill), which kit brings itself;
  kit's own folders; what the backups leave out (`[backup exclusions]`,
  and, from the old Mac, folders marked excluded from backups, though one
  holding git checkouts is copied whole); Finder's .DS_Store and .localized
  files; and what its line's `--skip` names.
- What it never touches: on a Mac in use, or for a line added once the
  restore's begun, a path holding files of its own, never merged into. On
  a Mac in set-up, whatever a listed path holds before its copy, however
  old, as a shell's history, is set aside in kit's state first, never
  deleted.
- Projects' dependencies the backups leave out, such as `node_modules` or
  `vendor`, stay out: kit never installs them again. The person installs
  them when working on the project.

A new Mac started fresh, a Mac in use (whatever its `from`), a line added
once the restore's done, or one restored nothing on the card, restores
nothing unless
`kit apply --restore-from` says so (`time-machine` or `arq`; `mac` too, on
a Mac with a `from`), and then only while the path is absent or empty: one
holding data is never touched.

## What isn't there

- Most apps have never been opened. A first launch is slow, may show
  onboarding or macOS's question about apps from the internet, and the app
  may not answer a URL, AppleScript or its command line for a while.
- No setting has been restored till the prefs step runs, near the end.
- No secret has synced till the password manager's card is answered.
- No repository is there but kit-config till the data restore brings the
  person's projects, no tool is signed in but gh, and no cache is warm:
  Homebrew downloads everything afresh.
- No file made by hand on the old Mac is there, but what `[restore]` lists,
  once the restore has brought it.
- Your shell isn't there: steps run in kit's environment.

The Mac is busy, dozens of installs at once, and the network is shared:
what waits on the network or an app gets minutes, trying again, not one
try after a fixed sleep.

## Thinking a change through

1. `kit agent order <name>`: what's done by the time it applies, and what
   comes after it, secrets and apps' settings always placed.
2. For each thing it uses, ask whether it's in that list. If not, name it
   (`--after`, `--secret`), or check for it (exit 3) and say why.
3. Ask whether it passes here only because of something this Mac has: an
   app opened long ago, a cached download, a token in your shell, a file
   made by hand.
4. Run it here: `kit apply <name>`, then `kit status <name>`.
5. Tell the person what this Mac can't prove: the next rehearsal of a new
   Mac, set up from scratch, is where it's proven.
