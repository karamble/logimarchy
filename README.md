# Logimarchy

> **lo·gi·mar·chy** *(n.)*: Logitech, Omarchy. G HUB's job, done from the bar.

Your Logitech G mouse and keyboard, set up from the Omarchy bar. A G mark sits
in the bar with your DPI beside it; click it and every device gets a tab of
its own, split into DPI, buttons, macros, lighting and the rest. No G HUB, no Windows, no cloud: Logimarchy talks HID++ to the devices
directly and keeps what it can in their own memory, so a mouse set up here
works the same on any computer.

<p align="center">
  <img src="preview.png" alt="The mouse's buttons, on the G502 drawing" width="49%">
  <img src="preview-lighting.png" alt="The keyboard's lighting, per key: a gradient across an ISO board" width="49%">
</p>

## Install

```bash
omarchy plugin add https://github.com/karamble/logimarchy.git --enable
cd ~/.config/omarchy/plugins/karamble.logimarchy && make
```

The helper is built on your machine from source (Go 1.26 or newer; no
binaries are shipped). Skip the `make` and the panel offers a Build button.
Then add each device once: click its card and the panel shows the one
command that opens that device's HID++ interface to you, and nothing more.
[docs/device-access.md](docs/device-access.md) explains it.

To update: `omarchy plugin update karamble.logimarchy`, then `make` again.

## What it does

- **DPI**: up to five steps per profile, on a G HUB-style track.
- **Buttons**: any button as a mouse button, a key or shortcut, a media key
  or a firmware action, on both the normal and the G-Shift layer.
- **Profiles**: the mouse's onboard profiles, switched on, off and between.
- **Lighting**: your Omarchy theme's colour, any colour of your own, breathing,
  a colour wave or a spotlight, per device.
- **Per-key colours**: key by key, or gradients and flowing patterns, drawn in
  your keyboard layout.
- **Macros**: typed by the helper, or stored in the mouse itself, where they
  play with nothing running.
- **Per-app profiles**: focus a game and the mouse and lights follow.
- **Game mode**: pick the keys the keyboard's game lock switches off.
- **Safe writes**: a backup before every write, everything read back, and
  Undo.

Developed on a G502 SE HERO and a G Pro keyboard; other G-series devices, and
whatever sits behind a LIGHTSPEED, Unifying or Bolt receiver, are detected by
what they report.

## Remove

```bash
omarchy plugin remove karamble.logimarchy --yes
```

The helper stops and lets go of every device. Your settings and the backups
of your devices' memory stay in `~/.config/logimarchy`, and the access rules
you added stay until you remove them: see
[docs/device-access.md](docs/device-access.md#removing-access).

## More

- [docs/guide.md](docs/guide.md): devices, how writes are kept safe, macros,
  per-app profiles, the command line, and removal
- [docs/device-access.md](docs/device-access.md): adding a device, and
  taking its access back
- [docs/FAQ.md](docs/FAQ.md): the toolchain and common questions
- [docs/hardware-tests.md](docs/hardware-tests.md): what was tried on real
  hardware, and how it went

## Licence

ISC, see [LICENSE](LICENSE). Code adapted from other projects carries their
licence and is listed in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).

Not affiliated with Logitech. Logitech, G HUB, LIGHTSYNC and the G mark are
trademarks of Logitech.
