# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.6.15] - 2026-12-30

🐛 Fixed
- macOS settings no longer show as changed just because macOS adds or removes its own input palettes, such as the character viewer — only your keyboard layouts and input methods are compared.
- Time Machine exclusions reached through a symlink now read as excluded — the folder no longer shows as missing, with the folder it points to shown as extra.

## [0.6.14] - 2026-12-16

🔧 Changed

- Claude skills now install through `npx --yes agntc@latest` — always the latest agntc, with no stale global copy to leave installs missing newer releases, and npx must be available.

## [0.6.13] - 2026-12-04

Agents can now set up a Mac already in use by following a guide that `kit setup` prints.

💥 Breaking
- `kit setup` is now `kit init` — scripts and habits that ran `kit setup` with flags such as `--create`, `--join` or `--mac` must call `kit init` instead.

✨ Added
- `kit setup` prints a step-by-step guide for an agent setting up a Mac in use, covering what to check, what to ask the person, running `kit init`, and what to tell them after.

🔧 Changed
- Messages, prompts, logs and the commit message from setup now say `kit init`, and boot errors tell you to paste "the boot's line" into Terminal again.
- The agent topic `kit agent in-use` is gone, folded into the `kit setup` guide.

## [0.6.12] - 2026-12-04

🔧 Changed
- Backup exclusion globs now stand for the folders they match, each kept out where it is — adding, removing or checking a glob acts on those folders instead of treating the pattern as a single path.

🐛 Fixed
- Removing a backup exclusion that was set where the folder is now works, so folders matched by a glob go back into backups.
- Removing a glob exclusion no longer leaves its matched folders excluded.
- Folder names that look like globs, such as `Backup [old]`, are now removed as the literal path when they were kept out fixed.
- The administrator password is now asked for when removing or adding exclusions only where it is needed.

## [0.6.11] - 2026-12-03

Removing an app now also offers to take out the config lines that exist only for it.

✨ Added
- `kit cask remove` and `kit brew uninstall` find the kit-config lines that exist only for the removed app (login items, MCP servers, prefs keys, files and apps) and ask whether to take them out too — at a terminal it lists them and asks once.
- `--remove-lines` and `--keep-lines` flags on cask removal and brew uninstall lines answer that question without asking, and are required when there is no terminal.
- `[prefs files]` lines accept `--restart <process>` — the process is restarted once a file the line names is restored, as Finder is for its sidebar file.

🔧 Changed
- kit's git commands now get the GitHub token kit-config keeps for gh, so git over https signs in with it — for an https remote the token needs write access to kit-config's repository.
- Uninstalling an app is held back, with the reason shown, if removing its login item fails first.

🐛 Fixed
- Settings that macOS manages itself, or whose values hold dates, no longer show up as changed settings in drift reports.
- `kit prefs restore` now works when only settings files are stored, instead of reporting no settings stored.

## [0.6.10] - 2026-12-03

🔧 Changed
- More keyboard input-source settings (current, saved and selected layouts) are now ignored as noise in macOS preferences — fewer spurious differences when switching keyboards.

## [0.6.9] - 2026-12-02

🔧 Changed
- Finder window-position settings are now ignored more broadly in defaults tracking — any window location preference is treated as noise, not just the two previously listed.

## [0.6.8] - 2026-12-02

A failed step now holds back the steps that come after it, instead of letting them run on regardless.

🔧 Changed
- A step that fails now holds back steps placed `--after` it or `--before` by another, list sections with `--after`, and `[manual]` lines — they're skipped that run, say which step failed, and are retried on the next `kit apply`.
- A failed restore now holds back only what's declared `--after restore` — MCP servers and skills carry on.
- Power settings now follow a changed line in kit-config at the next `kit apply`, as macOS defaults do, while drift on the Mac is still left for `kit reconcile`.

🐛 Fixed
- If one backup tool can't be inspected, the rest are still found and declared, with the problem reported separately.

## [0.6.7] - 2026-12-02

🔧 Changed

- Frequently changing macOS settings for the menu bar, keyboard input sources and Finder window layout are now ignored as noise — they no longer show up as spurious differences.

## [0.6.6] - 2026-12-02

✨ Added

- kit's gh commands use the `GH_TOKEN` secret declared for your Mac — gh needs no sign-in of its own, including on the hourly run.

🔧 Changed

- The "gh isn't signed in" error now also suggests declaring a `GH_TOKEN` secret.

🐛 Fixed

- Secret values no longer leak into command output, errors or logs, including when one secret contains another.

## [0.6.5] - 2026-12-01

✨ Added
- A changed `kit defaults` line in kit-config is now set at the next `kit apply` while the Mac still has the value kit last saw as declared — a real change on the Mac is still drift for `kit reconcile`.
- `kit defaults add` and `kit why` now find a setting that hasn't changed since kit began watching its domain, so it can be declared as the Mac has it.
- `kit defaults add` explains why it can't declare a setting: not set on this Mac, kept by kit prefs, or a dictionary entry that must be added whole.

🔧 Changed
- With prefs on, keys named by a `[prefs keys]` line belong to kit prefs alone — the defaults kind no longer reports them as new, changed or removed settings, and `kit defaults add` refuses them.
- Removing a default now makes kit forget it had seen it as declared, so a line declaring it again is set on the next apply.
- `kit why` suggests `kit <kind> add` for an installed setting that `kit reconcile` wouldn't offer.

🐛 Fixed
- The `AKLastLocale` setting is treated as noise in global defaults rather than excluded outright, so it no longer shows up as a spurious change.

## [0.6.4] - 2026-11-30

Your own checks and jobs now run from the folder of the declarations file that declares them, and `kit status` flags paths that point into another Mac's folder.

💥 Breaking
- Your own checks, hourly jobs and nightly jobs now run from the folder of the declarations file that declares them, not kit's own directory — relative paths in those commands now resolve there, so rewrite any that relied on the old location.

✨ Added
- `kit status` flags a check or job whose command names a path in another Mac's folder — it says what to write instead, or where to copy the file first.

🔧 Changed
- A missing script in a check or job is now reported with its folder, as in `laptop/jobs/go-cache isn't there`, so it's clear where kit looked.
- `kit check add`, `kit hourly add` and `kit nightly add` help now explains where the command runs from.

## [0.6.3] - 2026-11-29

🔧 Changed
- Screen Sharing is now checked for whether viewers can take control, not just whether the service is on — if it's off or viewers can only watch, `kit apply` at a terminal opens System Settings at Sharing for you to turn it on.
- `kit reconcile` now refuses Screen Sharing with an explanation, since it's yours to do rather than drift.
- `kit setup` snapshots declare Screen Sharing once its service is on, without needing Full Disk Access.
- `kit setup` now declares the features it could read when another can't be checked, and flags the one it missed instead of failing the whole group.

## [0.6.2] - 2026-11-28

🐛 Fixed

- Secrets and other entries whose names contain spaces, such as a path under `~/Library/Application Support`, are now accepted, quoted on their config line and read back correctly.
- Suggested commands in messages (`kit reconcile`, `kit secret add`) now quote names with spaces or special characters, so you can paste them straight into a shell.

## [0.6.1] - 2026-11-28

✨ Added
- Screen sharing feature — switch it on with `kit feature on screen-sharing` and kit checks and turns on the Mac's Screen Sharing service, alongside remote login and file sharing.

## [0.6.0] - 2026-11-27

💥 Breaking
- The dependency reinstall step after a restore is gone, along with `kit apply reinstall` — restored projects' dependencies are no longer installed again, so run your package manager in each project yourself.

🔧 Changed
- Messages for a path missing from a restore source now read "not present on/in" the source instead of "hadn't it" or "hasn't it".

## [0.5.8] - 2026-11-27

🔧 Changed
- Output now uses wider terminals, up to 120 columns instead of stopping at 80 — help, status, apply and log views fill the extra room; the boot screens stay at 80.
- Long commands shown in running and failed step rows are now cut in the middle to fit the line, keeping the end (such as a package or file name) visible.

🐛 Fixed
- Truncating long commands no longer splits wide characters, so cut text stays intact.
- The setup offer and the "nothing decided" row now fit the terminal width instead of a fixed 80 columns.

## [0.5.7] - 2026-11-27

🔧 Changed
- Long rows in the run record, logs, setup and boot output now wrap in full instead of being cut at the terminal width — names, details and commands stay readable once the screen is in scrollback.

🐛 Fixed
- Wrapped lines no longer end with stray trailing spaces.

## [0.5.6] - 2026-11-27

Keep chosen keys of any settings domain, Apple's included, such as the Dock's apps and folders, across Macs.

✨ Added
- `[prefs keys]` section in kit-config — save only the keys you name from a domain, even one prefs normally skips like Apple's, and merge them back on restore without touching the domain's other keys.
- `--restart <process>` option on a `[prefs keys]` line — restarts that process (such as Dock) after its keys are restored, only if something changed.
- Restore leaves out items pointing at files not on this Mac, such as Dock tiles of uninstalled apps — they are put back where they were once the apps are installed, on `kit apply` or the hourly run.

🔧 Changed
- Restore, capture and status summaries now report domains waiting for apps to put their items back, and keys you changed since kit restored them are left as you arranged them, with capture saving them as they are.
- `kit prefs history` for a domain kept by its keys shows the history of its saved keys.
- `kit prefs pending --json` no longer includes kit's own bookkeeping about kept keys.

## [0.5.5] - 2026-11-26

🔧 Changed
- Terminal output now uses your terminal theme's own colours for text, greys, yellow, red and cyan — it stays readable on light and dark backgrounds, including themes like Solarized Dark.
- "Needs you" prompts and markers are now yellow instead of orange.
- QR codes are drawn in the terminal's text colour instead of fixed white or dark.

## [0.5.4] - 2026-11-26

Read your secrets while away from the Mac by signing in once with your password and leaving it open.

✨ Added
- `kit secret signin` — sign in to your secrets' stores with your password in a terminal of your own, and kit's other commands, in any shell or from an agent, use that sign-in while it stays open.
- `kit secret signout` — ends an open `kit secret signin` and signs out of the stores.

🔧 Changed
- While the Mac's screen is locked, kit no longer waits for a 1Password approval nobody can give — a command that needs one fails at once and says to use `kit secret signin`.
- The agent guide now explains how to have the person sign in with `kit secret signin` and sign out when the work is done.
- `kit secret remove` checks each store is ready once before deleting values, so you're asked for approval at most once per store.

🐛 Fixed
- Commands that ask for a password at the terminal, such as a store's sign-in, can now read what you type and show their prompts.

## [0.5.3] - 2026-11-24

🐛 Fixed

- A flag's leading dashes no longer get split across a line break in wrapped output, even when the flag is wider than the line.

## [0.5.2] - 2026-11-23

✨ Added
- `kit status` now flags when a newer kit release is out — the scheduled run checks GitHub once a day, and `kit status kit-version` points you to `brew upgrade leeovery/tools/kit`; nothing upgrades kit by itself.

## [0.5.1] - 2026-11-23

🐛 Fixed
- Spotlight checks no longer fail for a folder that doesn't exist yet, such as on a new Mac before a restore creates it — the folder is now treated as holding nothing instead of causing an error.

## [0.5.0] - 2026-11-23

Run a copied install line through kit, and keep apps you installed by hand in step with Homebrew.

✨ Added
- Put kit in front of a copied install or uninstall line, as in `kit brew install jq`, `kit npm install -g typescript`, `kit mas install <id>`, `kit gh extension install owner/gh-tool` or `kit composer global require vendor/pkg` — the program runs it, then kit declares or undeclares what changed and commits and pushes once.
- Apps installed by hand that a Homebrew cask installs now show up as drift — adopt them (`kit reconcile cask:<name> --adopt`), or use `--leave` to keep one by hand and stop being asked about it.
- `kit setup` asks which apps installed by hand Homebrew should take over, with `--adopt <cask>` and `--no-adopt` — chosen casks are declared and the following apply takes the apps over, and the rest are left by hand.
- Installing a cask now takes over an app already in /Applications that is the cask's, or replaces an older copy of the same major version — a clear reason is given when it won't.
- Settings kit prefs saved are restored for each app a line installs, naming the app when several are installed at once.

🔧 Changed
- Homebrew's folders are now added to kit's and the shell's PATH automatically, after the folders you declare — new configs no longer write them into a shared declarations file.
- A new kit-config no longer starts with a shared folder — it is created with the first `--shared` declaration.
- Finding which apps casks installed is faster, read from Homebrew's install receipts rather than `brew info`.
- Credentials in npm settings and passwords or tokens in addresses are now hidden in kit's output.

🐛 Fixed
- Failed installs no longer skip restoring saved settings for apps that did get installed.

## [0.4.3] - 2026-11-22

🐛 Fixed
- The hourly run now checks kit.app's Full Disk Access after the kinds that need it, so a refused one is reported correctly instead of being missed.
- Flags such as `--visibility-change` are no longer split at their hyphens when kit wraps long lines of text.
- A check's own output is no longer cut into separate pieces at each semicolon in a step's summary row.

## [0.4.2] - 2026-11-20

✨ Added
- Releases now ship a signed kit.app, which kit copies into place and `install.sh` installs alongside kit — Full Disk Access carries over across kit updates instead of being re-requested for each new build.

🔧 Changed
- `kit secret add` puts only the secret you add in place, rather than syncing every secret — no other secret is read from its store.
- `kit secret add` shows progress steps as it stores, reads back, declares and puts the secret in place.
- `kit secret add` refuses a multi-line variable value before storing it — declare it as a file instead.
- `kit secret add --ref` reads the value from its store, so a file secret is placed as a file would hold it.

🐛 Fixed
- A link into the repository whose file has moved is now treated as fixable and relinked on apply, instead of being reported as a differing file.
- Links whose target path runs through a non-directory are now recognised as dead links and cleaned up.

## [0.4.1] - 2026-11-20

Keep folders out of Time Machine backups once Full Disk Access is in place, with a clear prompt to grant it when it isn't.

✨ Added
- Full Disk Access step for the terminal or SSH session kit runs in — it tells you exactly what to turn on in System Settings, and over SSH names the Remote Login switch.
- `disablesleep` is now a supported power setting — set it once and it applies to every power source.

🔧 Changed
- Backup exclusions wait until Full Disk Access is granted, then apply with `kit apply` — kit no longer tries and fails folder by folder.
- Apps are named when kit asks for access, including iTerm, instead of "your terminal".
- Rows waiting on Full Disk Access show what they are waiting for on the apply screen.

🐛 Fixed
- A refusal from Time Machine for lack of Full Disk Access is reported once, instead of as a separate failure for every excluded folder.

## [0.4.0] - 2026-11-20

Raise a directory on one Mac's PATH ahead of every Mac's, by adding it to that Mac too.

🔧 Changed
- This Mac's PATH directories now come ahead of every Mac's, then the system's — before, every Mac's came first.
- `kit path add` for a directory every Mac already has, run without `--shared`, now moves it ahead on this Mac instead of being refused.
- `kit path remove` without `--shared` takes a directory out of this Mac's file alone when every Mac also has it, and says where it stays on the PATH.

## [0.3.0] - 2026-11-19

Changes from other Macs reach each Mac within the hour, because runs now bring in kit-config's remote commits first.

✨ Added
- `kit apply`, `kit status`, `kit reconcile` and the hourly nightly run first bring in kit-config's remote commits — what another Mac pushed is applied within the hour, and uncommitted edits are left as they are.
- A run that can't read the config because another Mac pushed a fix now brings in the remote's commits and reads it again, instead of failing.
- `kit status` reports how many commits were brought in, and says why none could be, quiet on its first day.

🔧 Changed
- Two kits at once no longer interleave commits, pulls and pushes in the config repository — one waits its turn for the other.
- Pushing and pulling now refuse when the remote's history was rewritten and dropped a commit this Mac has — bring it in by hand.
- Pulling now refuses when the remote's commits would overwrite a file that git ignores on this Mac — move it aside first.
- A remote that doesn't answer in time now reports a timeout rather than a generic failure.

## [0.2.0] - 2026-11-19

Set up a Mac you already use with one command, `kit setup`, which makes or joins your kit-config and declares everything on the Mac as it is.

💥 Breaking
- The `prefs_repo` setting in kit.toml is no longer accepted, and kit stops reading kit.toml while it's there — take the line out, as apps' settings are now saved on kit-config's own `prefs` branch.
- A Mac can no longer have `shared` or `add` as its name when you add or boot it, as those are reserved.

✨ Added
- `kit setup` brings a Mac in use onto kit in one run — signs in to GitHub, creates or joins kit-config, names the Mac, declares its apps, settings, git config, features and backups, then commits, pushes and runs `kit apply`.
- `kit setup` asks which folders a new Mac brings back, whether to save apps' settings nightly, which shell files kit-config keeps and whether to install what the config declares, each with its own flag (`--restore`, `--prefs`, `--link`, `--apply` and their `--no-` forms) for use without a terminal.
- The new-Mac boot lets you create a kit-config or join one of your private repositories when you have none named kit-config, and starts an empty one with your Mac and chosen terminal.
- `kit terminal` shows or sets the terminal a new Mac's boot hands over to, and `--none` takes it out.
- `kit nightly at` shows or sets when the nightly run falls due.
- Bare `kit` on a Mac that isn't set up, or whose setup stopped part-way, offers to run or carry on `kit setup`.
- `kit agent in-use` guide tells agents how to run `kit setup` for a person.
- A new kit-config declares Homebrew's folders in the shared `[paths]`, so kit's runs find brew.

🔧 Changed
- Apps' settings are saved on a `prefs` branch of kit-config itself rather than a separate repository, and the boot clones only kit-config's own branch.
- Uninstalling an app now says its saved settings weren't looked at when the settings store can't be read, instead of silently skipping them.
- `kit status` marks the config repository as needing you while part of it does, and says plainly what to do when it isn't proven private.
- Declaring Homebrew formulae and casks from tapped packages checks whether a private download needs a GitHub token without tapping or updating, and checks GitHub's package registry anonymously as Homebrew does.
- The save-panel expanded state and the menu-bar clock's date setting are now watched as your own choices rather than ignored as noise.

🐛 Fixed
- Pushing kit-config no longer reports "nothing changed" when it couldn't tell what's waiting to be pushed; it asks for attention instead.
- Long or multi-line errors no longer leave stray lines behind on in-place screens.
- Tall question cards in `kit apply` no longer break the log pane.
- Signing in with a QR code fits short terminal windows, keeping the code and its expiry visible.
- Cancelling a key read at the terminal no longer swallows the next question's keys.

## [0.1.2] - 2026-11-17

🔧 Changed
- Bootstrap now installs kit itself through Homebrew last, after kit-config is cloned and its files linked — a Homebrew trust file that kit-config links is no longer blocked by one Homebrew writes first.

🐛 Fixed
- Private apps from a tap already added are now found when the tap is newer than Homebrew's last fetch — the tap is updated once per run before its contents are checked.

## [0.1.1] - 2026-11-17

Install kit on a new Mac through Homebrew, so it stays up to date.

🔧 Changed
- The install script runs kit from a temporary download that is removed afterwards, instead of leaving it in `~/.local/bin` — kit itself comes from Homebrew.
- Bootstrap now installs kit through Homebrew and carries on from Homebrew's kit, unless you run a build of your own with `KIT_FROM`.
- The hourly launch now looks for kit after Homebrew's formulae are applied, so it picks up a kit installed earlier in the same run.
- Bootstrap errors and help now tell you to paste the install line into Terminal again, instead of running `kit bootstrap` again.

✨ Added
- A "kit" step in the boot installs or upgrades kit through Homebrew, and upgrades it when Homebrew's copy is older than the running kit.
- Install kit with `brew install leeovery/tools/kit`.

🐛 Fixed
- The hourly launch now works when kit is applied by a kit other than the one on kit's PATH, instead of being skipped.

## [0.1.0] - 2026-11-17

Initial release.
