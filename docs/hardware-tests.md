# Hardware tests

What was run on real devices, what they answered, and what it changed. Unit
ids and serial numbers are left out. Raw captures stay on the machine they
were taken on, except where a sanitised copy became a test fixture.

## 2026-12-12: first contact, read only

Devices, both wired through a USB-C hub that also carries the machine's
Ethernet, Omarchy on Hyprland:

- Logitech G502 SE HERO, USB 046d:c08b, HID++ on interface 1 (page 0xFF00,
  reports 0x10 and 0x11). Firmware U1 27.03.B0010, bootloader BOT 81.00.B0002.
- Logitech PRO Gaming Keyboard, USB 046d:c339, HID++ on interface 1 (page
  0xFF43, reports 0x11 and 0x12, no short report). Firmware U1 13.04.B0019,
  bootloader BOT 14.00.BC4B1.

Helper at the P1 milestone: `access`, `probe` and `backup`, all under the
read-only allowlist. Access came from `70-logimarchy.rules`; the trigger was
narrowed to the four Logitech hidraw nodes, and the hub and its Ethernet
adapter, which enumerate on a different USB controller, were untouched.

### G502 SE HERO

| | |
|---|---|
| Protocol | HID++ 4.2 |
| Features | 0x0001, 0x8070, 0x0003, 0x0005, 0x1300, 0x18A1h, 0x1E00h, 0x1E22h, 0x1EB0h, 0x2201, 0x8060, 0x8100, 0x8110, 0x00C2, 0x1801h, 0x1802h, 0x1806h, 0x18B1h (h: hidden) |
| DPI | 100 to 25600 in steps of 50; live 3200, default 1000 |
| Report rate | 1, 2, 4 or 8 ms; live 1 ms |
| Lighting (0x8070) | zone 0 at location 1 and zone 1 at location 2, each off, fixed, breathing, cycle |
| Onboard | layout (1,2), macro format 1, 5 profiles, 5 in ROM, 11 buttons, 16 sectors of **256** bytes, mechanical layout 0x0A |
| Mode | **onboard** |
| Active | profile 4, DPI slot 0 |

The mouse was not in host mode. Host mode, which G HUB uses while it runs,
does not survive a power cycle. The profile directory is written and valid,
with five profiles enabled. G HUB wrote them; the settings its owner made in
G HUB were never stored on the mouse and live only in G HUB on Windows.

| Profile | DPI steps | Default, shift slot | Buttons 6 to 11 | Lighting |
|---|---|---|---|---|
| 1 "PROFILE_NAME_DEFAULT" | 1250, 2000, 3200, 6400 | 0, 0 | DPI shift, DPI down, DPI up, profile cycle, wheel right, wheel left | cycle |
| 2 | 400, 800, 1600, 2400 | 2, 0 | as profile 1 | breathing |
| 3 | 2400 | 0, 0 | G-Shift, Ctrl+C, Ctrl+V, profile cycle, wheel right, wheel left; a G-Shift layer of Ctrl shortcuts | fixed white |
| 4 (active) | 3200 | 0, 0 | as profile 1 | fixed amber |
| 5 | 6400 | 0, 0 | as profile 1 | fixed violet |

Buttons 1 to 5 are left, right, middle, back and forward in every profile.

**Why the DPI buttons seemed dead:** the active profile holds one DPI step,
and its shift slot points at that same step. DPI up, DPI down and the shift
button all switch to the 3200 DPI already in use. Nothing is broken; the
profile has nothing to step through.

Firmware actions in profile 1 store `90 xx 00 00`; in profiles 2, 4 and 5
the same actions store `90 xx ff ff`, the tail omalogi documents for the
HERO. Both read as the same action.

Sectors 0x0006 to 0x000F, past the profiles, hold only zeros. The factory
sectors 0x0100 to 0x0105 carry no checksum: the directory at 0x0100 lists
0x0101 to 0x0105 with flags `01 ff` and is followed by an ASCII string, and
the profiles end in 0xFFFF where a checksum would be. Two backups taken a
second apart matched in all 22 sectors.

A sanitised copy of this memory is `fakedev/testdata/c08b-as-found.json`.

### PRO Gaming Keyboard

| | |
|---|---|
| Protocol | HID++ 4.2 |
| Features | 0x0001, 0x0003, **0x4522** disable keys by usage, 0x0005, 0x1E00h, 0x4540, 0x1EB0h, 0x8060, 0x00C2, 0x1801h, 0x1802h, **0x8080** per-key lighting (index 12), **0x8070** color led effects (index 13), 0x1821, 0x1BC0, 0x1806h, 0x40A2 |
| Report rate | 1, 2, 4 or 8 ms; live 1 ms |
| Lighting (0x8070) | zone 0 at location 1 (the keys): off, fixed, breathing, cycle, wave, starlight. Zone 1 at location 2 (the logo): off, fixed, breathing, cycle |
| Onboard profiles | none |
| Brightness (0x8040) | none |

0x4522 is present, so the keys Game Mode blocks are configurable in
principle; its parameters are not documented anywhere. Per-key lighting and
zone effects sit at indexes 12 and 13, the ones g810-led hardcodes for this
model.

## 2026-12-12: live state, and the first writes

Helper at the P3 and P4 milestones, on the same two devices.

### Live state (P3)

With the mouse switched to profile 1 (1250, 2000, 3200, 6400), every press
of the DPI buttons arrived as a DPI slot notification and reached the bar:
32 changes, in order, with the DPI the sensor reported after each. The
button behind the scroll wheel cycles the stored profiles and changes their
DPI and lighting together; the other button there is the wheel's mechanical
free-spin switch and reports nothing.

### Check and self-test (P4)

`logimarchy check` passed every item: the layout decodes, the directory and
all five profiles read the same twice with valid checksums, each survives an
empty edit byte for byte, and the sensor ran at the DPI profile 1 holds in
the active slot.

`logimarchy selftest` passed, with a backup taken first:

| Step | Result |
|---|---|
| Write spare profile 5 and read it back | ok |
| Switch to it; the sensor runs at the written 1150 DPI | ok |
| Rewrite it while active, then select it again | loaded, 1350 DPI |
| Rewrite it, then host mode and onboard again | loaded, 1150 DPI |
| Rewrite it, then switch away and back | loaded, 1350 DPI |
| Every sector back as it was | ok |

So the firmware loads a profile only when it switches to one, and selecting
the active profile again counts as a switch. That works with a single
enabled profile, so it is how an edit takes effect. Layout (1,2) on 046d:c08b
is marked verified.

### First edit

`logimarchy edit --profile 1 --dpi 800,1600,3200,400 --default 2 --shift 3
--only --activate` wrote profile 1 and then the directory, each verified,
after a backup. Profiles 2 to 5 are switched off and profile 1 is active.

Selecting the already active profile reloads its values but keeps the DPI
slot it was on, so the mouse came up on slot 0 (800) instead of the default
slot 2 (3200). An edit to the active profile now moves it to its default
slot afterwards. Switching to another profile does start on that profile's
default slot.

### The quick button's slot is part of the cycle

With profile 1 holding 800, 1600, 3200 and 400, and the shift slot on 400,
pressing only DPI up went 1600, 3200, 400. The DPI buttons step through
every slot the profile stores, the shift slot included, so a quick-button
value that is not also a step becomes a step the DPI buttons stop on.
Holding the shift button moves to its slot and releasing it returns to the
slot it came from (3200, 400, 3200), notifying both ways.

The setup was rewritten as 400, 800, 1600 and 3200, starting on 3200 with
the shift slot on 400: the quick-button value is the lowest step, so the DPI
buttons walk the steps in order and never land on it by surprise. The panel
presents the quick button as holding one of the steps for this reason.

## 2026-12-12: buttons (P5)

The DPI editor was used from the panel: profile 1 now holds 300, 800, 1600
and 3200, starting on 3200 with the quick button on 300, written after a
backup like every other edit.

Identify ran the button spy (0x8110). Each press arrived as two bytes,
big-endian, one bit per button with bit 0 as button 1, then an all-zero
report on release:

| Pressed | Report | Button |
|---|---|---|
| behind the wheel | `01 00` | 9 |
| the thumb's quick button | `00 20` | 6 |
| wheel tilt right | `02 00` | 10 |
| wheel tilt left | `04 00` | 11 |

The panel lit the right marker each time, and every button kept doing its
job while the spy ran.

## 2026-12-12: lighting (P6)

With lighting set to follow the theme (tokyo-night, whose keyboard.rgb is
ff00ff), the keyboard's keys and logo and the mouse's G logo turned magenta
at once, set live on every zone with nothing written to either device. The
mouse's DPI indicator, zone 0, takes the same colour but only lights for a
moment after a DPI press, as logirgb's notes describe. The keyboard's six
key effects (off, static, breathe, cycle, wave and starlight) and the logo's
four match the probe.

## 2026-12-12: per-key colours (P7)

The G Pro answers the per-key info (0x8080 function 0) with
`00 51 00 00 04 00 02`: key types 0x51 (keys, logo, indicators), and a field
OpenRGB reads as the largest key count that holds 2 here, so it cannot bound
the key list. The per-type count (function 1) does: 105 keys, 1 logo, 4
indicators. Reading the keys back fourteen to a page gives 94 ids, then empty
pages, then repeats of the modifiers; the read stops at the first empty page.

The 94 ids are every key the controller can light, not the keys the case
has: the ANSI key above Enter (0x31), the ISO keys (0x32, 0x64), the five
international keys (0x87 to 0x8B) and Fn as 0xE7 are all listed. Whether a
board is ANSI or ISO therefore has to be said; this one is ISO.

The first try read one page only, so W and S were skipped as missing while
A and D, on the first page, turned red. With the paging fixed, a layout of
every key in the theme's magenta and W, A, S and D in red showed correctly.
Seven frames and a flush took 37 ms.

## 2026-12-12: host macros (P8)

The G502's keys arrive on `event21`, "Logitech G502 HERO Gaming Mouse
Keyboard", on USB interface 1. Interface 0 is the pointer, and the only
interface of the device that reports relative X motion; that is how the helper
tells a mouse's keyboard interface from a keyboard's. The G Pro keyboard's
interfaces declare F13 as well, but none moves a pointer, so the helper never
opens them. Both `event21` and `/dev/uinput` are `root:input 0660`.

Button 9, behind the wheel, was moved from cycling profiles to F13 in profile
1 (one sector written, after a backup). Hyprland reported the layout as `de`,
no variant. A macro on F13 typing a test line of mixed characters typed it all
into a text field at the first press: z went out as KEY_Y, @ | ~ with AltGr,
the umlauts and ß on their own keys, and ^ as the dead key followed by space.

## 2026-12-12: the desktop's layout, tabs and lighting per device

With Hyprland on `de`, the daemon read the layout from the system's
xkeyboard-config 2.49 (`/usr/share/X11/xkb`, a link to
`/usr/share/xkeyboard-config-2`) and the per-key editor drew the G Pro as a
German ISO board: `^ 1 ... ß ´`, `Q W E R T Z ... Ü +`, `Ö Ä #`, `< Y X`, and
AltGr on the right Alt, with the logo at the top left where the board has it.
All 112 layout files in that release load.

The device cards became tabs, and lighting picked on the keyboard's tab
changed the keyboard alone, leaving the mouse's logo in the shared theme
colour.

## 2026-12-12: per-app profiles (P9)

The G502 refuses to select a profile the directory has switched off:
`setCurrentProfile` (0x8100 function 3) on profile 2, which was off, answered
HID++ error 0x02, invalid argument, and the mouse stayed on profile 1. A
profile therefore has to be on before a rule can use it. Turning profile 2 on
wrote the directory alone (after a backup), and profile 1 stayed active.

With per-app profiles on and a rule sending Firefox to profile 2 with the
lights in a colour of their own, focusing Firefox switched the mouse to
profile 2 and both devices to that colour; focusing the terminal put the
mouse back on profile 1, on its default step, and the lights back on the
theme colour. With per-app profiles off, the daemon opens no connection to
Hyprland's event socket.

## 2026-12-12: LIGHTSPEED receivers (P11)

No receiver was at hand, so receivers were tested against an emulated one only:
its registers, the 0x41 connection reports, and two emulated mice in two
slots answering on one node, each at its own index. The register layout and
the reports follow OpenLogi and Solaar, which drive real receivers with them.
The first owner of a LIGHTSPEED mouse can check it with `logimarchy status`,
which lists the receiver, its slots and the devices online in them, and with
`logimarchy check` on the wireless mouse before anything is written to it.

The wired devices here were checked again after the HID++ layer was split
into a bus and its devices: both came back as before, with the macros and the
per-app rule working.

## 2026-12-12: the colour wave on the G Pro

The keys' colour wave, effect 0x0004 and the effect the G Pro ships with,
showed as a still rainbow gradient. Its period was sent in tenths of a second,
asking for 25 passes a second. Sent in milliseconds, with the high byte at
offset 9 and the low byte at 6 as Logitech's spec and logirgb have it, the
parameters `00 00 00 00 00 00 a0 01 64 0f` (4000 ms, direction 1, intensity
100) made the rainbow travel across the keys. The sixth key effect, 0x0005, is
starlight, not ripple as this log first said; ripple is 0x000B.

## 2026-12-12: undo and restore

On the G502 SE HERO, profile 2 was switched off through the panel, which
wrote the directory, sector 0. Undo restored the backup taken before that
write: it wrote sector 0 alone, the one sector that differed, and profile 2
was on again. Undo straight after took back the undo, from the backup the
restore had taken first, and profile 2 was off again. The status showed the
new state about three seconds after each, once the helper had read the mouse
again.

## 2026-12-12: game mode keys (0x4522)

The G Pro reports room for 255 keys in its list of keys to disable. Asking it
to disable Super changed nothing while its game lock was off, and sent no
notification: the list is the set of keys the game lock button switches off,
not a switch of its own. Super is on the list from the factory. With Q put on
the list from the panel and the game lock pressed, Q stopped typing; with the
game lock off again it typed. The helper sets the list again whenever the
keyboard appears.

## 2026-12-13: wave directions, the spotlight, and flows

The G Pro drew the colour wave in directions 1 (right), 2 (down), 3 (from the
centre), 6 (left), 7 (up) and 8 (to the centre), and cycled colours with 0. It
refused 4 and 5 with invalid argument.

Effect 0x0005, which Logitech names starlight, takes a base colour at offset 0
and a second colour at offset 3. On the G Pro it does not twinkle: a soft patch
of the second colour glides over the keys in the first, like a spotlight, which
is what the panel calls it. Swapping the colours swaps which is the patch.

A flow, a gradient in chosen colours moving across the keys, was drawn from the
host through the per-key feature at 27 frames a second, seven reports and a
flush per frame, and looked smooth. A frame still on its way when the next is
due makes that one drop rather than queue.

With a per-app rule holding, opening the panel put the mouse back on profile 1
and the lights on the chosen colour; closing it brought the rule's profile and
colour back.


## 2026-12-13: per-key colours over an effect

On the G Pro, with the colour wave running from the keys zone's effect, W, A,
S and D were set red through 0x8080 and flushed, and no other key was sent.
The four keys turned red and every other key stopped where the wave had it,
frozen. Sending the wave effect again started the wave on every key, W, A, S
and D included. The keyboard shows its effect or its per-key colours,
whichever came last, never one over the other; the panel's lighting tab is
therefore one or the other.

## 2026-12-13: macros stored in the mouse (P13)

Written to the G502 SE HERO by hand first, each after a backup of the whole
memory: sector 6, never written and all zeros, given the program
`43 00 04 44 00 04 ff` and its checksum, and button 9 of profile 1 changed
from `80 02 00 68` (F13) to `00 06 00 00`, the macro at the start of sector 6.
After profile 1 was selected again, each press of the button typed a. A
31-byte program, the five letters of hello each pressed and let go, typed
hello once per press: a program running past the first sixteen bytes of its
sector plays whole.

Then through `logimarchy macro store`, on the German layout: the macro
`"Hello zyZY @|~ 1!"` compiled to 145 bytes, Shift and AltGr pressed and let
go as modifier bits with no key (`43 02 00`, `44 40 00`), which the firmware
holds for the keys between, as libratbag reads them. Stored in sector 6 and
bound to button 9 of profile 2, it typed `Hello zyZY @|~ 1!` into Firefox with
nothing on the host involved, and the status read the binding back from the
mouse as `macro: "Hello zyZY @|~ 1!"`. Undo put both sectors back.

Recorded from the mouse's own keyboard interface while it typed: Shift
(Linux key 42) went down before H and up after it, AltGr (100) the same
around q, the 102nd key and +, and no F13 came at all. The text came from
the mouse, not from the helper.

## 2026-12-13: per-device access rules

The access rule went from one rule for every Logitech hidraw node to one rule
per device, for its HID++ interface alone. The rules Logimarchy builds for the
two devices were dry-run with `udevadm test --action=add
--extra-rules-dir=DIR` against every hidraw node, with a test tag in place of
`uaccess` so the run could be told apart from the old rule still installed:

| Node | Device | Interface | Tagged |
|---|---|---|---|
| hidraw3 | G Pro keyboard | 0, boot keyboard | no |
| hidraw4 | G Pro keyboard | 1, HID++ | yes |
| hidraw5 | G502 SE HERO | 0, boot mouse | no |
| hidraw6 | G502 SE HERO | 1, HID++ | yes |
| hidraw0 | not Logitech | | no |

`udevadm verify` accepted both files. The condition a receiver's rule adds,
to leave out the nodes of the devices paired with it, was run the same way on
hidraw6, whose path has the shape of a receiver's own node, and left it
tagged; that it leaves out a paired device's node is checked against udev's
matching rules in the unit tests, as no receiver was at hand.

Interface 1 carries more than HID++ on both devices: the mouse's key events
(its event node is the keyboard on interface 01) and, on the keyboard, a
keyboard report. The access docs say so.

## 2026-12-13: the old rule, taken out without touching other access

Two marketplace reviews of the per-device access asked for the rule of the
first guide, `70-logimarchy.rules`, to be found after an upgrade, and then
for its cleanup to leave access other tools set alone. The final cleanup
only removes the file and reloads udev; replugging ends the access it gave.

Run on the two devices: the old rule was put back exactly as the first guide
wrote it, and the keyboard's own rule removed, so all four Logitech nodes
were open and the keyboard counted as never added.

1. The panel showed the old-rule card and marked the bar; the card's command
   removed the file and reloaded udev.
2. The panel then said 3 Logitech interfaces still had the old access:
   both boot interfaces and the keyboard's HID++ interface.
3. The mouse and the keyboard were unplugged and plugged in again at the
   devices, not at the hub. The note went, the mouse came back working and
   the keyboard showed as not added.
4. The keyboard's add command, which applies its rule with
   `--property-match=DEVPATH=*/0003:046D:C339.*` rather than a node number,
   opened it without replugging.

| Node | Interface | After |
|---|---|---|
| hidraw3 | keyboard, boot | closed |
| hidraw4 | keyboard, HID++ | open |
| hidraw5 | mouse, boot | closed |
| hidraw6 | mouse, HID++ | open |

The device-path triggers were dry-run first (`udevadm trigger --dry-run`):
each picks exactly its model's two nodes. The rules with the paired-device
condition, which every USB rule now carries, were run through `udevadm test`
on all four nodes, and only the two HID++ interfaces were tagged.
