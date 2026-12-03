# Secrets

A secret is a value kept in a secrets store (a password manager) and put in
place on each Mac by kit: an environment variable in `~/.secrets.zsh`, which
the shell sources, or a file. kit-config holds where each is kept, never
its value.

## Never on a command line

A value never goes on a command line, in a file in kit-config, in a commit,
or in what you print. `kit secret add <name> --stdin` takes it on standard
input; at a terminal, kit asks for it unshown. kit never prints a value, and
hides the values it sets from what it logs.

## Adding one

`kit secret add <name>` keeps a value in its store, reads it back to
compare, declares it, and puts that one secret in place, reading no other
from its store. `<name>` is what it fills: a variable's name, as in
API_TOKEN, or a file's path, from ~ or /. Quote a path with spaces for the
shell; kit quotes it on its line too. A variable's value of many lines is
refused: declare it as a file.

- The value comes typed at a terminal, on standard input (`--stdin`), from
  a file (`--from`, kept as an attachment), or is in a store already
  (`--ref` and where it's kept, in full: nothing is stored then).
- A new value goes where you say: `--in` and a block's name, or `--item`
  and the store's item, in full; told neither, in its file's block for an
  item when that's the file's one. `--field` says where in the item.
  `kit secret places` lists the blocks, with the item's sections their
  lines name, as this guide's facts do.
- `--mode` sets a file's permissions (600 otherwise).
- `--shared` declares it for every Mac.

`kit secret add --help` says how the stores kit knows write their
references.

## The person's approval

Reading, keeping or deleting a value may have the person approve it, at
their store's prompt, as 1Password's app asks for a fingerprint on the
Mac's screen once its last approval has lapsed. A command waits up to 10
minutes for that: tell the person to look for the prompt. Only they can
answer it.

## The person away from the Mac

While the Mac's screen is locked, as with the person away, kit asks for no
approval there: a command that needs one fails at once, saying to sign in
with `kit secret signin` and leave it open. Then:

1. Ask the person to run `kit secret signin` in a terminal of their own,
   and leave it open. Their store asks for their password there; never ask
   for it yourself.
2. Carry on once they say it's done. The sign-in holds only in their
   terminal, so kit stays open there and runs the store's commands for
   every other kit command, in any shell, yours included.
3. Run `kit secret signout` once the work that needed secrets is done. The
   person closing that terminal, or pressing ctrl-C there, ends it too.

kit keeps the sign-in in memory alone, never in a file, but while it's
open, anything running as the person can use it. The store ends it
by itself once it's unused a while, as 1Password does after 30 minutes:
the next command that needs a secret finds it over, ends
`kit secret signin`, and fails at once, saying to sign in again.

## How they're declared

Secrets sit in secrets sections of a declarations file: a block for a
store's item, its lines short, or the plain `[secrets]`, each line's
reference in full:

    [secrets op://vault/item --as tokens]
    API_TOKEN Section/token
    "~/Library/Application Support/App/key" key

    [secrets]
    OTHER_TOKEN op://vault/other/token

## What uses one

- A step of your own names it with `--secret NAME`: its apply waits till
  it has synced, and runs with it set when it's a variable. Its check may
  run before then, without it.
- A list section held for it, as in `[homebrew formulae --secret NAME]`:
  its lines install once it has synced, with it set for those commands
  alone. `kit brew add` and `kit cask add` put a package from a private
  repository there by themselves.
- git's settings are applied after the secrets, which they can sign with.
- `GH_TOKEN`, a variable declared for the Mac, is given to kit's gh and
  git commands: every command kit runs whose command is gh or git itself.
  That's listing, installing and removing GitHub CLI extensions; proving
  kit-config and apps' settings private before a push; syncing kit-config;
  and the lines of the person's own checks and jobs whose command is gh or
  git. A script, or `sh -c` around either, doesn't get it. It wins over
  gh's own sign-in for them, so they need none, the hourly run included.
  gh auth's own commands never get it. The token must be able to read
  kit-config's repository: without that, the privacy check and every push
  fail with "Could not resolve to a Repository". git over https signs in
  through gh's credential helper, which git starts itself, so that gets the
  token too, and pushes with it: for an https remote the token needs write
  access to kit-config's repository (Contents: read and write), or every
  push fails with a 403. An SSH remote needs no sign-in from gh, so read
  access is enough. Until the token has synced, gh and
  git sign in their own way.

Nothing else gets a secret: a step's environment is kit's, not the shell's,
so a token your shell has is not there unless it's declared and named.

## On a new Mac

Secrets sync once the password manager is signed in, a card the person
answers partway through the run. Until then, what needs a secret waits. A
store that isn't signed in fails its own secrets alone, and a value that
fails to read keeps the one it had.

## Changing and removing

After changing a value in its store, `kit secret sync` puts every secret in
place again. `kit secret remove <name>` takes it off this Mac and
undeclares it; its value stays in the store (`--keep-value`) or goes
(`--delete-value`). Ask the person before removing one.
