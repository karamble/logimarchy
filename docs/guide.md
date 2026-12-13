# Logimarchy guide

Everything the [README](../README.md) leaves out: what is supported, how
the build and the device writes are kept safe, and how macros, per-app
profiles and the command line work.

## Devices

Developed and verified against a **G502 SE HERO** (046d:c08b) and a **G Pro
keyboard** (046d:c339). On the mouse, the built-in self-test wrote its onboard
memory, read it back and restored every byte; every feature was then used on
both, and the results are in [hardware-tests.md](hardware-tests.md).

Other G-series devices are detected by what they report about themselves, and
whatever they offer is shown. Writing to the memory of a mouse whose layout has
not been verified waits for you: run the self-test, which writes a spare
profile, reads it back and puts every byte back, or accept the risk. Either
is remembered for that model, so it is asked once, and its card says whether
it is verified, accepted or untested. A keyboard's Lighting tab is one of two things, switched at its top: the
keyboard's own **Effect**, which Save can keep in the keyboard, or keys
coloured **Per key**, which Logimarchy draws while it runs. The keyboard shows
whichever was sent last and cannot lay one over the other, so the tab never
shows both; each keeps its setup when the other is picked.

Newer devices light up through newer features: RGB effects (0x8071)
instead of 0x8070, per-key colours v2 (0x8081) instead of 0x8080, and a
brightness control (0x8040), which the panel shows as a slider. None was at
hand, so these follow Logitech's specifications and the projects that use
them, and were tested against emulated devices only. To show its own
effect, Logimarchy takes over a newer device's lighting, never its profiles,
so its buttons and DPI keys keep working; while it runs the firmware does
not dim the lights on its own, and when it stops the firmware takes them
back. Such an effect is not kept in the device's memory yet, and flowing
patterns on an 0x8081 keyboard may run slower than on an 0x8080 one.

Devices behind a receiver are reached through it and handled like wired ones:
LIGHTSPEED, Unifying and the Nano receivers built like them, and Bolt, which
all list their devices the same way. They were tested against an emulated
receiver, as none was at hand; the protocol follows OpenLogi and Solaar, which
use it on real ones. While Solaar runs, Logimarchy reads but does not write.

## Installing, in detail

The install is two steps: `omarchy plugin add`, then `make` in the plugin's
folder. **The `make` matters.** No binaries are shipped here, so the helper is
compiled on your own machine. It needs Go 1.26 or newer and nothing else. If
you skip it, the panel says the helper is not built and offers a Build button
that runs it in a terminal, and the helper starts by itself once it is built.
Without Go, or with an older one, the build says how to get it; Omarchy ships
mise, so `mise use -g go@latest` is usually all it takes.

`omarchy plugin add` clones the folder and nothing else: Omarchy's plugin
commands deliberately run nothing from a plugin, which is why the build is a
step of its own.

### What the build guarantees

`make` runs in your shell, with your PATH, because that is what building from
source means. Within that, the build is pinned:

- `GOTOOLCHAIN=local` means the go command uses the toolchain you installed. It
  will not fetch a different one over the network.
- `-mod=readonly` refuses to edit `go.mod` or `go.sum`, and `make verify` runs
  `go mod verify` before anything compiles.
- cgo is off, so the helper needs no C toolchain, hidapi or libusb: devices are
  reached through plain system calls.
- `-trimpath` and `-buildvcs=false` keep local paths and the git revision out,
  so two builds of the same commit with the same Go are byte-identical.

There is no service to install. Omarchy runs the helper for as long as the
plugin is enabled and stops it when it is not.

### Device access

Logitech's HID interfaces belong to root until a rule gives your login session
access to them. Each device is added once, by you, with a rule for its own
HID++ interface alone: a device not added yet has a dimmed card, and its page
shows the command, which needs your password. Logimarchy never runs it for
you. [device-access.md](device-access.md) explains what the command does and
how to take the access back; `logimarchy access` says which interfaces can be
opened, and `logimarchy access --commands` prints the command for each device
not added yet. If an earlier version's rule, which opened every Logitech
device, is still installed, the panel says so at the top and shows the command
that takes it out; the devices then need plugging in again, or a restart, to
lose the access it gave, and the panel says so until they have.
[device-access.md](device-access.md#coming-from-an-earlier-version) explains
it.

Macros also need your user in the `input` group, for the mouse's keys and the
virtual keyboard they are typed on. The panel says when that is missing.

## Updating

```bash
omarchy plugin update karamble.logimarchy
cd ~/.config/omarchy/plugins/karamble.logimarchy && make
```

The update is a git pull inside the plugin folder, and the helper is built
locally, so the `make` is needed every time. Skip it and the panel notices
the helper is older than its source and offers Rebuild and restart.

## Writing to the devices

Switching a profile, a DPI step or the lighting takes effect at once and writes
nothing. Saving DPI steps, buttons, a profile switched on or off, or a mouse's
lighting writes the mouse's onboard memory, and every such write is careful:

- **A backup first.** All of the mouse's onboard memory is saved to
  `~/.config/logimarchy/backups` before the first byte is written. Nothing is
  written if the backup fails.
- **Only what changed.** An edit patches the bytes it is about and leaves the
  rest of the profile as it was.
- **Read back, or rolled back.** Every sector is read back after it is
  written; if one does not match, everything written is put back.
- **Nothing outside the list.** Each device gets an allowlist of the calls it
  may receive, so nothing else, such as a firmware update, can ever be sent.

A keyboard keeps a saved lighting effect in its own memory, which saving
replaces; it has no profile memory to back up.

`logimarchy check` says whether a mouse's memory can be edited safely without
writing anything, and `logimarchy selftest` writes a spare profile, reads it
back and restores every byte.

## Macros

Pick one of F13 to F24 for a mouse button in the panel, then give that key a
macro: steps separated by commas, such as `ctrl+c, 50ms, ctrl+v` or
`"some text"`. The mouse stores the key; the helper hears it on the mouse's
own keyboard interface and types the macro through a virtual keyboard, in the
keyboard layout Hyprland reports, so `ctrl+z` is undo on any keyboard. Layouts
are read from the system's XKB data, the same files the desktop builds its
keymap from, so any layout and variant Omarchy can be set to works.

The helper reads that one interface, never a keyboard's, and looks at nothing
but F13 to F24 on it. It never grabs it either: with the plugin off, the
button just sends its F key.

**Store in mouse** on a macro's card writes it into the mouse instead, bound to
the button you pick in the profile shown. The mouse keeps it in a spare sector
of its memory and plays it by itself: no helper, no plugin, any computer. It
is compiled for the keyboard layout of this desktop, so it types the same text
on a computer set to the same layout. A stored macro holds about 40 plain
characters, fewer with capitals and symbols, and media keys stay host macros.
It is written like any other change, after a backup and read back, and Undo
takes it out again.

## Per-app profiles

Off until you switch them on, behind the cog in the panel's header. While
they are off, Logimarchy does not watch which window has the focus at all.

While they are on, a rule per app picks a mouse profile and, if you like, a
colour for the lights: focus a game and the mouse switches to its profile,
focus anything else and it goes back. Apps are named by their window class,
with `*` for anything, so `steam_app_*` covers every Steam game. Switching
selects a profile the mouse already holds and writes nothing to it.

While the panel is open the rules rest, so the mouse is on its usual profile
and what you change shows; closing it brings the focused app's rule back.

## From a terminal

The binary is `bin/logimarchy` in the plugin folder. Each command prints JSON,
or one line on stderr and a non-zero exit when it cannot. Those that switch or
change something go through the running helper, as the panel does.

```bash
logimarchy status                  # every device, as the helper sees it
logimarchy profile 2               # switch to profile 2, for now
logimarchy dpi 3                   # switch to DPI step 3, counted from 1
logimarchy light theme             # every device in the theme's colour
logimarchy light '#ff6a00' --device KEY --save
                                   # one device in orange, kept in its memory
logimarchy macro list              # the macros, and what they listen on
logimarchy macro play NAME         # play one now, into the focused window
logimarchy macro store NAME --button 9
                                   # store one in the mouse, on button 9 of
                                   # the active profile
logimarchy apps on                 # per-app profiles on, or off
logimarchy bar profile             # the bar shows the profile, dpi, or icon
logimarchy watch                   # the helper's events as they happen
logimarchy edit --profile 1 --dpi 400,800,1600 --default 2
                                   # three steps, starting on 800, after a
                                   # check and a backup
logimarchy access                  # which interfaces can be opened, and why not
logimarchy access --commands       # the command that adds each device not
                                   # added yet
logimarchy probe                   # what each device is and can do; reads only
logimarchy backup                  # save each device's onboard memory
logimarchy backups                 # the mouse's backups, newest first
logimarchy restore NAME            # put one back
logimarchy undo                    # take back the last change to its memory
```

The panel can be opened from a hotkey too: `omarchy-shell karamble.logimarchy
toggle` opens and closes it, and `omarchy-shell karamble.logimarchy tab
lighting` opens it on a tab: `dpi`, `buttons`, `macros`, `lighting`, `game`,
`profiles` or `memory`.

`KEY` is a device's key from `logimarchy status`. `logimarchy help` lists
every command and flag.

## Where it writes

Two places, and nowhere else: this plugin's folder, and `~/.config/logimarchy/`
for its settings, macros, per-app rules and the backups it takes before
writing to a device. While any macro exists it also keeps a virtual keyboard,
which goes away with the last macro or when the plugin stops.

## Removal

```bash
omarchy plugin remove karamble.logimarchy --yes
```

Removing or disabling the plugin stops the helper by itself, which lets go of
every device and removes the virtual keyboard. What stays is
`~/.config/logimarchy`, with your settings and the backups of your devices'
memory, and the device access rules you added; deleting either without being
asked would be the wrong default. [device-access.md](device-access.md#removing-access)
shows how to remove the rules. What you saved into a device stays in it, which is the
point.

## Building and testing

```bash
make            # build bin/logimarchy
make validate   # vet, gofmt, the race suite and a QML parse
make lint       # qmllint against the Omarchy shell
```

The tests run every device path against emulated devices, so none needs
hardware. See [FAQ.md](FAQ.md) for the toolchain.
