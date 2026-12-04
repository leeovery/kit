<div align="center">

<img src="docs/images/kit.png" alt="kit's logo: seven upright bars on a dark rounded square, five lit from pink to orange and two unlit" width="128">

# kit

**Declarative setup for your Macs.**

Still rebuilding your Mac from a dotfiles repo and a pile of scripts? kit does it from one private repository: your apps, settings, files and data, on every Mac you own. And it's built agent-first: Claude, or any agent, runs it with the same commands you do.

A blank Mac is one pasted line away: sign in to GitHub on your phone, and kit installs everything and copies your data across from the Mac it replaces. Secrets come from 1Password, never the repository. Change something by hand and kit shows you, to keep or put back, and every night it saves your apps' settings without being asked.

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8.svg)](https://go.dev)
[![Platform: macOS 15+ on Apple silicon](https://img.shields.io/badge/platform-macOS%2015%2B%20%C2%B7%20Apple%20silicon-lightgrey.svg)](#install)

[Docs](docs/README.md) · [Commands](docs/commands.md) · [Configuration](docs/configuration.md) · [Troubleshooting](docs/troubleshooting.md)

<img src="art/new-mac.png" alt="A new Mac set up by kit: the boot in Terminal, its splash decoding into the wordmark, signing in to GitHub with the phone, then the boot order; then Ghostty, where kit's look arrives in colour, and kit apply runs through 1Password's sign-in, Homebrew's installs and the to-dos to its record" width="820">

</div>

---

## Why kit?

- **A new Mac from one line.** The boot installs Homebrew, your terminal, kit-config and kit,
  and pasting the line again after a failure picks up where it stopped.
  [A new Mac](docs/new-mac.md)
- **Built for agents.** `kit agent` gives Claude the rules for changing your Mac, and every
  command that checks or changes something answers in JSON with `--json`.
  [Agents](docs/agents.md)
- **Drift you can keep or undo.** A package you installed with brew gets its own line in
  `kit status` after a day, and `kit reconcile` declares it or uninstalls it. [Drift](docs/drift.md)
- **Everything you install, declared.** `kit brew add jq` installs jq and declares it in
  kit-config, across nine kinds, from Homebrew formulae to Claude's skills.
  [Packages](docs/packages.md)
- **macOS settings, kept.** `kit defaults add com.apple.dock:tilesize` keeps the Dock size you
  set, on every Mac it's declared for. [Settings](docs/settings.md)
- **Secrets from 1Password.** kit-config holds only where each secret is kept, and each Mac
  gets the value as a shell variable or file, never printed. [Secrets](docs/secrets.md)

More: [Apps' settings](docs/apps-settings.md) · [Linked files](docs/linked-files.md) ·
[Your data](docs/your-data.md) · [Steps](docs/steps.md) ·
[Running by itself](docs/running-by-itself.md) · [Backups](docs/backups.md)

## Screens

|  |  |
|:---:|:---:|
| <a href="docs/new-mac.md"><img src="art/boot-sign-in.webp" alt="The boot in Terminal signing in to GitHub: a QR code filling the window, and the code to enter on the phone" width="410"></a><br>**The boot**<br>A new Mac, signed in from your phone | <a href="docs/new-mac.md"><img src="art/apply-card.webp" alt="kit apply's screen: the rows at work on the left, 1Password's sign-in as a card on the right, the log under it" width="410"></a><br>**kit apply**<br>What needs you, as a card |
| <a href="docs/new-mac.md"><img src="art/apply-todos.webp" alt="The to-dos at kit apply's end: the list on the left, the first done, the second's card on the right" width="410"></a><br>**To-dos**<br>What only you can do, one at a time | <a href="docs/drift.md"><img src="art/status.webp" alt="kit status on a Mac in daily use: backups, the disk and the config fine, a tool installed outside kit and an app not yet installed waiting on you" width="410"></a><br>**kit status**<br>How this Mac stands |
| <a href="docs/drift.md"><img src="art/reconcile.webp" alt="kit reconcile at a terminal: what to do with ffmpeg chosen, then the next thing asked, with what can be done about it" width="410"></a><br>**kit reconcile**<br>Keep or undo what changed by hand | <a href="docs/running-by-itself.md"><img src="art/log.webp" alt="kit log: today's and yesterday's runs, kit's hourly runs folded a line a stretch, the runs by hand between them, two needing you" width="410"></a><br>**kit log**<br>Every run, the hourly ones included |

## Install

You need macOS 15 or later on Apple silicon, the Macs Homebrew supports. On an Intel Mac,
Homebrew gives only its best effort. On a Mac you already use, you need Homebrew too. You also
need a GitHub account, where kit makes a private kit-config if you have none. 1Password is
needed only for secrets.

On a Mac you already use, with Homebrew, give this prompt to Claude Code or another agent:

```text
Install kit with `brew install leeovery/tools/kit`,
then run `kit setup` and follow what it prints.
```

Your agent reads the guide `kit setup` prints, asks you what `kit init` needs, then runs it.

<details>
<summary>Set it up yourself</summary>

```bash
# Install kit with Homebrew
brew install leeovery/tools/kit
# Make or join kit-config, declaring this Mac
kit init
```

`kit init` asks a few questions, then runs `kit apply`.
[Your first kit-config](docs/first-config.md) says what it declares.

</details>

<details>
<summary>Removing kit</summary>

kit has no uninstall command. Before `brew uninstall kit`, delete
`~/Library/LaunchAgents/com.leeovery.kit.nightly.plist`, or launchd keeps opening kit.app every
hour. Uninstalling kit leaves:

- what kit installed and set on the Mac;
- kit-config's clone in `~/.config/kit`, and the links into it from your home folder;
- kit.app and kit's state, in `~/.local/share/kit` and `~/.local/state/kit`;
- the values of your secrets, in `~/.secrets.zsh` and their files;
- the logs, in `~/Library/Logs/kit`.

</details>

On a blank Mac, skip all this: [one line in Terminal](#a-blank-mac-from-one-line) sets it up.

## Quick start

Once kit looks after your Mac, however it was set up:

```bash
# See how this Mac stands against kit-config
kit status
# Install jq, and declare it for this Mac
kit brew add jq
# Keep or undo what you changed by hand
kit reconcile
```

## A blank Mac, from one line

Paste one line into Terminal on a blank Mac, and kit sets it up from kit-config. If you have no
kit-config yet, kit asks which repository to use, or creates one. You sign in to GitHub on your
phone, and kit installs the rest, ending in `kit apply`.

```bash
# On a blank Mac, in Terminal
/bin/bash -c "$(curl -fsSL \
https://raw.githubusercontent.com/leeovery/kit/main/install.sh)"
```

[A new Mac from one line](docs/new-mac.md) says what it asks, and what waits for what.

## Questions you may have

- **I have one Mac.** kit.toml can name a single Mac, and a reinstall rebuilds it from kit-config
  and its own backups. [Your data](docs/your-data.md)
- **I don't use 1Password.** kit runs without it until you declare a secret, and 1Password is
  the one store today.
  [Secrets](docs/secrets.md)
- **I install things with brew myself.** They show up as drift after a day, for you to keep or
  remove. Put kit in front, as in `kit brew install jq`, and it declares them too.
  [Drift](docs/drift.md)
- **Can an agent break my Mac?** `kit agent` tells it to ask you before it removes anything.
  Installs that need your password wait for you at a terminal, and sign-ins are yours. [Agents](docs/agents.md)
- **Is my kit-config public?** It must be private: the boot stops at a public kit-config, and
  `kit status` flags one. [Troubleshooting](docs/troubleshooting.md)

## Where next

- [The docs](docs/README.md), grouped by the job in front of you.
- [Commands](docs/commands.md): every command, and the page that covers it.
- [Configuration](docs/configuration.md): kit-config file by file.
- [Troubleshooting](docs/troubleshooting.md): what kit says when something's wrong.

To work on kit, read [the design](docs/design.md) and [CLAUDE.md](CLAUDE.md).

## License

MIT: see [LICENSE](LICENSE).
