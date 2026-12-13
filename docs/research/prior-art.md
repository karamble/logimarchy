# Prior art

What already exists for driving Logitech G devices on Linux, and what Logimarchy
takes from it. Surveyed in December 2026: the upstream tools, and the 124 plugins in
the Omarchy marketplace that configure a mouse, keyboard, headset or lighting
(44 Logitech, 80 other vendors).

Code is reused only from permissively licensed sources, with the source and licence
named in the file that carries it and in `THIRD_PARTY_NOTICES`. GPL and AGPL sources
are read for facts about the hardware and nothing else.

## Upstream tools

| Tool | Language | Licence | What it gives us |
|---|---|---|---|
| libratbag | C | MIT | 0x8100 onboard profile layout, CRC, write sequence, binding and macro encodings, the device database (`data/devices`) |
| omalogi | Rust | MIT or Apache-2.0 | G502 family quirks verified on hardware, patch-only edits, write, verify and roll back, directory repair from ROM, per-app switching |
| logirgb | Go | MIT | HID++ transport, sysfs discovery, 0x8070, 0x8071 and 0x8040 lighting, LED blocks inside profiles |
| OpenLogi | Rust | MIT or Apache-2.0 | 0x8071 software control leases |
| Solaar | Python | GPL-2.0 | facts: feature dumps per device (`docs/devices`), receiver protocol |
| OpenRGB | C++ | GPL-2.0 | facts: 0x8080 per-key protocol, ack pacing, c339 detection |
| g810-led | C++ | GPL-3.0 | facts: G Pro key ids, startup mode, logo and indicator addressing |
| cvuchener/hidpp | C++ | GPL-3.0 | facts: onboard profile and macro formats |
| keyd | C | MIT | evdev grab and uinput design (root daemon, so not used directly) |
| input-remapper | Python | GPL-3.0 | facts: grab and forward model |

Facts that shaped the design:

- The G502 SE HERO (c08b) speaks HID++ 4.2 with 0x8070, 0x1300, 0x2201, 0x8060,
  0x8100 and 0x8110, and no 0x1B04 or 0x8071 (Solaar's dump of the same firmware,
  U1 27.03.B0010). That dump also reads "Device Mode: Host".
- Onboard memory on c08b is layout (1,2): 5 profiles, 11 buttons, 255-byte sectors.
  Its factory bindings store firmware actions as `90 xx ff ff`, which must be kept
  as they are unless the action itself changes.
- The G Pro keyboard (c339) has no short HID++ report. Per-key colour is 0x8080 on
  report 0x12 and is lost at power-off, so it is reapplied on every plug-in.
- Nothing anywhere implements 0x4522 (Game Mode keys) or writes onboard macros.

## Logitech plugins

| Plugin | Licence | Talks through | Devices | Notable | Reuse |
|---|---|---|---|---|---|
| elberacasa/omalogi | MIT or Apache-2.0 | own Rust HID++ | G502 family, G mice | read-only probe of unlisted mice, setup cards | code |
| micahelj/deskset | MIT | own Python HID++ | G502 Lightspeed, SteelSeries | the UI Logimarchy is modelled on | code |
| rvcabc/omarchy-logitech | MIT | Solaar | MX, G915, PRO X | curated popup over a full settings window | nothing new |
| tantuyutty/oma-logitech-g-mouse | MIT | own Rust HID++ | G304, G305, HITS mice | 0x2202, 0x8061, 0x1B0C handlers, DPI list step encoding, committed reproducible binary | code |
| pughouselabs/omarchy-maestro | MIT (art CC BY-NC) | own Python HID++ | MX mice | 0x1B04 diversion with an ownership record, fail-closed write guard, socket2 | code, not the art |
| axelfontaine/omarchy-logitech-bolt and -unifying | MIT | own HID++ 1.0 | Bolt, Unifying | pairing, slot info registers, cold-link ping retry | code |
| gexavi/omarchy-peripheral-battery | MIT | own Python HID++ | receivers, G headsets | receiver or direct by ping, LIGHTSPEED receiver ids, battery fallback chain | code |
| mryll/logibar | MIT | hidapi | LIGHTSPEED, Unifying | read-modify-write of receiver register 0x00, busy versus asleep | code |
| TheOlympusCloud/oma-logitech | MIT | own Python HID++ | G733 headset | per-app profiles in QML, EEPROM-only EQ, skip writes that change nothing | code |
| keasbeexd/omarchy-mouse-ctrl | MIT | own HID, libratbag | non-Logitech mice | proof tiers per capability | code |
| Enoret/omarchy-mousekit | MIT | ratbagctl | PRO X Superlight | per-app via ToplevelManager, rewrites flash on every focus change (avoid) | nothing new |
| leonavas/omarchy-superstrike | GPL-2.0 | own Python HID++ | PRO X2 Superstrike | full 0x8100 writer, format 8 layout, reload by fn1 then fn3 | facts only |
| luizeof/omarchy-logicenter | GPL-2.0 | Solaar | MX | first raw XY event after a press on 0x1B04 v5 is noise | facts only |
| zachwilke/omarchy-mxcontrol | GPL-2.0 | Solaar | MX | shortcuts sent to a window address through Hyprland | facts only |
| mfabijanic/hyprlogi-omarchy | GPL-3.0 | external CLI | MX Master 4 | haptics front end | facts only |
| Quarezz/omarchy-g502x | MIT | Solaar, sysfs | G502 X Lightspeed | 0x2201 can report current DPI 0 | nothing new |
| 0atxl/g102-logitech-omarchy-plugin | MIT | ratbagd | G102 | libratbag misses DPI button presses, colour picker writes on release | nothing new |
| C50NK4/Solaarchy | MIT | Solaar | MX, G403 | LED zone state not readable on some mice, haptics waveforms | nothing new |
| Z1Z0R/Logitech-Device-Manager | MIT | Solaar, HeadsetControl, V4L2 | mixed | an active onboard profile overrides host settings | nothing new |
| foamrider/foamy-bolt | MIT | Solaar listener | receivers | link events 0x41, 0x42, 0x4B, avoiding query and event loops | nothing new |
| filipechagas/omarchy-mx-master-3s | MIT | own Python HID++ | MX Master 3S | 0x1B04 diversion | code |
| uBruckhaus/omarchy-bluetooth-monitor | MIT | own Python HID++ | receivers, MX | connection map, 8 languages | code |
| Proxy1967/omarchy-logi-battery | MIT | own Python HID++ | G603 | the kernel hides battery percent without the mileage flag | nothing new |
| 69Harold69/omarchy-gadget-batteries | MIT | Solaar, UPower | any | kernel battery goes stale when the mouse is on its cable | nothing new |
| others (Litra, webcams, MX Ergo, battery widgets, OpenLogi panels, ratbag wrappers) | mostly MIT | various | various | thin wrappers | nothing new |

No Logitech plugin implements per-key lighting, Game Mode keys, G-keys or onboard
macros. G keyboards are reached only through Solaar or deskset.

## Other vendors

| Plugin | Licence | Talks through | Notable | Reuse |
|---|---|---|---|---|
| HoppCX/OP1we-Control | MIT | hidraw EEPROM | validate, back up, write, check the ack echo, read back; revision token; opcode allowlist; click-safe write order | code |
| jeremiahjohnston/omanaga | MIT | hidraw | skips writes that already match, reads every record back, undoes all on failure, flock | code |
| Dankestrick/OmaGravastar | MIT | hidraw | writes only differing chunks, macro model and recorder that measures real delays | code |
| a77lic7ion/omarchy-redragon-m908 | MIT | evdev grab, uinput | pure ioctl grab and uinput, releases held keys on exit | code |
| AeonArcHQ attack-shark-x3, delux-m900 | MIT | hidraw | write-only mice: ack wait and a shadow of the last acked profile | code |
| TraiNguyenVan/omarchy-x11se-mouse | MIT | hidraw, BLE | model catalogue with verified values, structured error codes, a capabilities verb | code |
| Steezy-code/omarchy-mousemap | MIT | Hyprland binds | device-scoped binds, hold-sniper, leader label layout that never crosses | code |
| kolbenhans/qmk-vial-keycolors-omarchy | MIT (layout parser derived from Vial) | Vial raw HID | per-key matrix, RAM preview versus save with a dirty dot, diagnostics stepper | code, not the parser |
| dreamsgarage/OmasteelRGB | MIT | hidapi | layered presets base, groups, keys; keymap files with provenance | code |
| paulsp94/omakeychron | MIT | VIA raw HID | theme colour to onboard, LED colour correction, no reapply on shell restart | code |
| huacnlee/omarchy-theme-rgb | MIT | OpenRGB | watches `theme.name`, palette to key layouts | code |
| fewhnhouse/omarchy-rgb | MIT | OpenRGB SDK | PrepareForSleep, udev monitor and periodic rediscovery with staged recovery | code |
| 3mrgnc3/omarchy-alienfx-plugin | MIT | hidraw | reads `keyboard.rgb` and `colors.toml` | code |
| Goomba41/omarchy-scrollmode | MIT | evdev, own HID++ | grabs only while active, avoids waking ratbagd | code |
| OnurByte/OmaLecoo | MIT | hidraw | rule scheduler on activewindow, fullscreen and idle with coalescing | code |
| M8SON/omarchy-razer | MIT | OpenRazer | HSV colour wheel | code |
| CommanderTurtle/omarsket, macrohelp | AGPL-3.0 | libevdev | wait for keys released before grabbing, escape combo, forward LED state | facts only |
| omakeeb, legion-super-key-rgb, zorya-rgb, trofeo, inzone | GPL-3.0 | various | shortcut keys lit while Super is held, resume restore | facts only |
| remaining mouse, headset and RGB plugins | mostly MIT | OpenRGB, OpenRazer, rivalcfg, HeadsetControl | thin wrappers | nothing new |

## Marketplace and install findings

- The marketplace scan reads files statically. `docs/` is outside it; the root
  README, QML, shell, Python, TOML and YAML files are in it; `.go` and `.rules`
  files are not scanned. Words such as sudo or pkexec outside `docs/` raise the
  `privilege` capability; any path named install, setup or uninstall raises
  `installer`; a committed executable raises `bundled-executable-binary`.
- "Manual setup" is a maintainer label for a plugin that cannot work after a
  standard install, which includes a mandatory build step. Plugins that build from
  source mostly carry it. tantuyu ships a committed binary that CI rebuilds and
  compares byte for byte, and is Available.
- Plugins that need a udev rule split between an in-panel pkexec button, a
  terminal installer, and README instructions. None of those fits our boundary
  rule. Logimarchy shows an in-panel card with the rule, a copy button, a link to
  `docs/device-access.md` and a check-again button, and reprobes when a hidraw
  device appears.
- A rule must sort before `73-seat-late.rules` for `uaccess` to apply, so it is
  named `70-logimarchy.rules`. Bluetooth devices need `KERNELS=="0005:046D:*"`. The
  access control list appears after a replug or a `trigger --action=add`.
- Omarchy themes carry a keyboard colour in
  `~/.local/state/omarchy/current/theme/keyboard.rgb`, and Omarchy's own
  `omarchy-theme-set-keyboard` applies it to ASUS ROG, Framework 16 and Razer
  keyboards. `theme.name` in the same directory is written last on a theme switch.

## What changes in the plan

- P1 HID++ core: the transport carries an allowlist of features and functions, so
  firmware update features can never be called. Interface choice reads the report
  descriptor (vendor page plus report 0x11, short reports only when 0x10 is
  declared). Replies are matched on device, feature, function and software id;
  an error frame for another request is not a failure of ours. The probe also
  reads 0x2202, 0x8061 and 0x1B0C when present, and records whether the mouse
  boots into host or onboard mode, since prior art disagrees on whether host mode
  survives a power cycle.
- P2 daemon: hotplug reacts to the udev rebroadcast, not the kernel event, so the
  access control list is in place. Resume is detected, and devices are
  rediscovered periodically because a wake does not always produce a udev event.
- P3: 0x2201 can report a current DPI of 0; fall back to the profile's default.
  The daemon listens for the mouse's own DPI and profile events, which libratbag
  never sees.
- P4 flash writes: validate the whole plan before the first byte, back up, write
  only the chunks that differ, read each back, roll everything back on failure,
  check device identity before writing, reject a stale draft, never remove the
  last left click, debounce.
- P5 bindings: keystroke bindings arrive on the mouse's own keyboard interface,
  so host binds are device scoped. The leader label layout comes from mousemap.
- P6 lighting: theme follow uses `keyboard.rgb` first and the accent second,
  reacts to `theme.name`, and does not reapply on a shell restart. Colour pickers
  preview while dragging and write on release. No theme hooks, which would write
  outside our two directories.
- P7 per-key: keyboard geometry comes from our own per-model layout files; the
  data model is base, groups, keys.
- P8 macros: grab only while needed, wait for every key to be released first,
  release held keys on exit, record in a focused panel from Qt key events.
- P9 per-app: switch between profiles already written, never rewrite flash on a
  focus change. Debounce focus and keep the last app when focus goes to a shell
  surface.
- Distribution: building from source, as the sibling plugins do, will likely
  carry "Manual setup". A committed binary that CI rebuilds and compares would
  likely stay Available. To be decided before publishing.
