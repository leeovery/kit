# Settings

Settings are lines in list sections too, each a setting and its value. The
way to declare one: change it on this Mac first, the way you would by hand,
then add it, and kit declares it as this Mac has it.

| Kind | Section | Named as |
| --- | --- | --- |
| defaults | `[macos settings]` | domain:key, as com.apple.dock:autohide |
| power | `[power settings]` | source:setting, as charger:sleep |
| git-config | `[git config]` | a key, as pull.rebase |
| backup-exclusion | `[backup exclusions]` | a folder |
| spotlight-exclusion | `[spotlight exclusions]` | a folder |

`kit defaults add com.apple.dock:autohide` reads the value this Mac has,
however long ago it was changed, and declares it, with `--shared` for every
Mac and `--note` saying what it is. A setting of the current host only
starts `currentHost:`. Lines are written as `defaults write` and `pmset`
take them; read the section when unsure.

Removing differs by kind: `kit defaults remove` unsets the setting, so
macOS's default comes back; `kit power remove` undeclares it and leaves the
value as it is. Read the command's `--help` first.

## macOS's settings, apps' settings

A macOS setting, in one of Apple's domains, is a defaults line. An app's
own settings, in its domain, are kit prefs': it captures every domain that
isn't Apple's or the system's, whole, and restores it on a new Mac (see
`kit agent prefs`). Declaring an app's setting as a defaults line as well
has two of kit's mechanisms writing it.

Each time kit sets, unsets or puts back a defaults line, it restarts what
reads the line's domain, so the change shows at once:

| Domain | kit restarts |
| --- | --- |
| com.apple.dock, com.apple.spaces, com.apple.WindowManager | the Dock |
| com.apple.finder | Finder |
| com.apple.controlcenter, com.apple.menuextra.clock | Control Center |
| com.apple.screencapture | the menu bar (SystemUIServer) |
| com.apple.symbolichotkeys | nothing: it reloads keyboard shortcuts |

A line in any other domain, the global domain included, is written and
nothing restarts. If such a setting needs an app restarted, or a logout,
that's a step of your own, or a note saying so.

## Features

`kit feature on <feature>` switches on a piece of kit with nothing to list:
apps' settings (prefs), remote login, file sharing, screen sharing, Touch ID
for sudo.
`kit feature --help` lists them. They're kit-config's `[features]`.

Screen sharing is ok only when its service is enabled and macOS grants
viewers control: screen capture and posting events, both allowed for
com.apple.screensharing.agent in the system's privacy database (TCC.db).
Only System Settings grants control, so kit never turns screen sharing on
itself. Off, or on with viewers only able to watch, it's a to-do: at the
end of a whole `kit apply` at a terminal, kit opens System Settings at
Sharing, and the person turns Screen Sharing on, or off and on again if it
shows on. kit watches, and moves on once viewers can take control. Reading
the grants needs Full Disk Access; without it, the check fails, saying so.
`kit reconcile` has nothing to settle of it: it isn't drift. A snapshot
(`kit setup`) declares it once its service is enabled, reading no grants.

## On a new Mac

Settings are set as declared by `kit apply`, in no order with the rest, but
git's settings, which come after the secrets they can sign with. A setting
changed by hand afterwards is drift, which `kit reconcile` settles: adopt
the new value (`kit reconcile <id> --adopt`), or put back the declared one
(`kit reconcile <id> --revert`).

A defaults line changed in kit-config takes effect at the next `kit apply`
while the Mac still has the value kit last saw as declared: kit sets the
new one. If the Mac changed too, it's drift, as above. Power and git
settings don't do this: a changed line is drift there.

A setting that needs an app installed, or a file in place, isn't promised
either on a new Mac: what depends on another step is a step of your own,
with `--after`.
