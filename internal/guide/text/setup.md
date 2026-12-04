# Setting up a Mac in use with kit

kit sets a Mac up from a config repository, kit-config, and keeps it that
way: packages, settings, files linked into the home folder, apps' settings,
secrets and checks, each declared in kit-config, so that a new Mac is set
up again from it with one line.

This guide is for a Mac already in use. `kit init` brings it onto kit, all
the way, in one command: GitHub, kit-config made or joined, the Mac's name,
everything on the Mac declared as it is, then `kit apply`. Follow the steps
below in order. A blank Mac takes the boot's one line in Terminal instead
(`kit bootstrap`), not this guide: `kit agent new-mac` says how it goes.

## 1. Check first

1. GitHub's CLI, installed (`gh --version`; else `brew install gh`) and
   signed in (`gh auth status`). That's the sign-in `kit init` takes.
   Without it, `kit init` waits for a code to be entered at
   github.com/login/device, and `--json` shows nothing till it ends: have
   the person run `gh auth login` in a terminal of their own first.
2. Run `kit init --json` with no flags, and let kit say where things
   stand. With GitHub's CLI signed in, it changes nothing before its
   first question.

| What it returns | What it means |
|---|---|
| Refused: the config folder holds a config | kit looks after this Mac |
| Refused: the config folder isn't a config | Something else is there |
| Steps carried on, or stopped on a question | A run stopped part-way |
| `kit-config` stopped on create or join | Nothing set up yet |

- kit looks after this Mac: there's nothing to set up. Run `kit status`,
  and read `kit agent` before changing anything.
- Something else is in the config folder: the person moves it aside, then
  you run it again. The config folder is the one `KIT_CONFIG` names, else
  `$XDG_CONFIG_HOME/kit`, else `~/.config/kit`.
- A run stopped part-way carries on with the answers given before, as far
  as they take it: to its next question, or on to the commit, the push
  and `kit apply` if the person answered everything then.
- Nothing set up yet: go on to step 2.

## 2. Talk to the person

Every question `kit init` asks has its flag; without a terminal it asks
nothing. Put each question to the person in their words, with its
suggested answer. Never answer for them.

| Question | Flags |
|---|---|
| Create kit-config, or join one | `--create <name>`, `--join owner/name` |
| This Mac's name | `--mac <name>`, `--from <mac>` for a new Mac |
| Folders a new Mac brings back | `--restore <path>`..., `--no-restore` |
| Apps' settings saved nightly | `--prefs`, `--no-prefs` |
| Files kit-config keeps, linked | `--link <path>`..., `--no-link` |
| Apps Homebrew takes over | `--adopt <cask>`..., `--no-adopt` |
| Joining: install what it declares | `--apply`, `--no-apply` |

- The first run stops on kit-config. A person with kit on another Mac
  joins that Mac's kit-config; anyone else creates one.
- `--create` makes a private repository on the person's account; suggest
  `kit-config`. `--join` refuses a repository that isn't private.
- `kit init` suggests this Mac's name from its model, as in
  `macbook-pro`. Joining, `--mac` is one of kit.toml's Macs, which the
  stop names, or a new one's name; a new one starts empty, or as a copy
  of another with `--from`.
- The rest are about what's on this Mac, which `kit init` reads for you:
  the folders, with their sizes and which are suggested; the files; and
  the apps. Each stop names them, as step 3 says.
- `--restore` and `--link` take a path each time they're given, `--adopt`
  a cask.
- The apps Homebrew can take over are the apps installed by hand that one
  of Homebrew's own casks installs, the cask naming the app's bundle id;
  the stop names each cask and its apps, all suggested. A cask kit-config
  declares already isn't offered, but counted: `kit apply` takes its app
  over too. Each given is declared in this Mac's file, and the `kit apply`
  after `kit init` takes its app over, at the versions its cask takes over
  (see `kit agent packages`). The rest are left by hand for good:
  `kit reconcile` won't ask about them, and `kit cask add <cask>` takes one
  over later.
- `--no-apply` stops once `kit init` has committed, for the person to look
  first; `kit apply` then installs the rest.

## 3. Run kit init

1. Run `kit init --json` with the flags the person has answered. It goes
   as far as they take it. A question its flag doesn't answer stops it:
   that step fails, its reason naming the flags and what they choose from
   (the folders, with sizes and which are suggested; the files; the
   casks), and kit exits 2. One run can stop on several questions at
   once: each of their steps fails, and the error after the document
   names them all, as in `answer with --restore …; --prefs …`.
2. Put every question it stopped on to the person, each with its
   suggested answer, before you run it again.
3. Run `kit init --json` again with the new flags. It carries on where it
   stopped: what's done stays done, and nothing is created twice.

Run again with a flag other than the one given before:

| When | Flag | What happens |
|---|---|---|
| Before the commit's edits | a question's | It replaces the answer |
| Before the commit's edits | `--create`, `--join` | It starts afresh |
| After the commit's edits | any of those | Refused, naming the answer |
| Once `mac` named this Mac | `--mac`, `--from` | Refused, naming it |

Refused, give the answer it names, or leave the flag out.

`kit init` is done once its commit is pushed. If the commit or the push
fails, the `commit` step says so, and running `kit init` again pushes it.
Never delete the config folder part-way: files are moved into it and
linked back.

Once it's pushed, `kit init` runs `kit apply`, and the document's `apply`
holds that run, as `kit apply --json` would. `kit init --no-apply` stops
at the commit instead, and the document has no `apply`.

## 4. Tell the person

Read the document's steps, then tell them:

- `snapshot` and `commit`: how much was declared, by part (`counts`), and
  that it's committed and pushed to kit-config. `paths` counts the
  folders added to this Mac's `[paths]`, as `kit path add` adds them:
  each holds a kind's program kit's PATH didn't, found on the PATH
  `kit init` ran with, so kit's later runs find it too.
- `commit`'s items: lines refused, and lines declared as they are because
  kit couldn't check whether they need a secret, each with why.
- `adopt`: how many apps Homebrew takes over in the `kit apply` that
  follows, those of casks declared already counted apart.
- `by-hand`: the apps left installed by hand, those no cask installs and
  those the person kept. kit doesn't look after them: if kit ever sets the
  Mac up again, they're the person's to install, and Homebrew or the App
  Store is the way to. An app a cask installs has that cask's add as its
  `detail`, as in `kit cask add editor`: it takes the app over later.
- `secrets`: kit keeps secrets in a store, never in kit-config. Point them
  at `kit secret add`. Never search their files for secrets.
- `apply`, when it ran: what it left for the person, the items that are
  `manual` or a `problem`, each with its `to_do`. What needs an
  administrator's password waits without a terminal: the person runs
  `kit apply` at one. With no `apply`, as after `kit init --no-apply`,
  the person looks first, then runs `kit apply`.
- `kit status` says how the Mac stands, now and from then on.

From now on, kit looks after this Mac: read `kit agent` before you change
anything about how it's set up.
