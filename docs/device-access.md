# Device access

Logimarchy talks to Logitech devices through their hidraw nodes,
`/dev/hidraw*`. Linux creates those owned by root and readable by nobody else,
so out of the box the helper cannot open them. You add each device you want
Logimarchy to use, once, with a udev rule for that device alone. Adding a
rule changes system configuration and needs your password, so it is the one
step Logimarchy never takes for you: it shows you the rule and the command,
and you run it.

## Adding a device

Open the panel. Every Logitech device Logimarchy can see has a card at the
top; one not added yet is dimmed and says so. Click it, and its page shows
the command that adds it, with a Copy button. Read it, paste it into a
terminal and run it; it asks for your password. The card turns into the
device's settings as soon as udev applies the rule.

From a terminal, the same commands:

```
logimarchy access --commands
```

prints one line per device not added yet, and `logimarchy access` says, for
every Logitech HID++ interface, whether it can be opened and what adding it
takes.

## Coming from an earlier version

Logimarchy's first guide had you install one rule,
`/etc/udev/rules.d/70-logimarchy.rules`, that opened every Logitech hidraw
interface: every device, added or not, and every interface of each, a
keyboard's boot interface included. While it is there, the panel shows a card
about it at the top and the bar is marked; `logimarchy access` reports it
under `legacy`, and `ls /etc/udev/rules.d/70-logimarchy.rules` finds it too.
Logimarchy also looks for it in `/usr/lib/udev/rules.d`.

The card shows the command that takes it out; `logimarchy access --commands`
prints it first:

```
sudo rm /etc/udev/rules.d/70-logimarchy.rules && sudo udevadm control --reload-rules
```

It removes the old rule and has udev read its rules again. The access the old
rule gave stays on each device until the device connects again, and logging
out does not end it, so then:

1. Unplug each Logitech device and plug it back in, turn Bluetooth ones off
   and on, or restart the machine. If a device hangs off a hub that also
   carries your network, replug the device at the hub, not the hub.
2. udev then applies only the rules that remain: the devices you added open
   again, and the others show as not added. Add the ones you use as described
   above.

Until then, the panel says how many Logitech interfaces still have the old
rule's access, and `logimarchy access` lists them under `lingering`. It
counts every Logitech interface you can open that no rule of Logimarchy's
explains, and only during the boot in which it saw a rule from an earlier
version, so a rule of another program, such as Solaar's, does not set it off
on its own. If such a rule is why they are open, the count stays after
replugging, and you can dismiss it.

Logimarchy does not clear the access itself, with `setfacl` or otherwise:
that would also remove access that other tools, or you, set up on the same
devices, which no rule would put back.

### Device rules from an earlier version

Versions 1.0.0 and 1.0.1 wrote a device's rule without the condition that
leaves out the nodes of devices paired with a receiver (see
[Receivers and Bluetooth](#receivers-and-bluetooth)); only receivers they
knew by product id got it. For any other receiver such a rule also opens its
paired devices, and so their input. Logimarchy finds a rule file in exactly
that earlier form, the panel shows a card for it with the bar marked, and
`logimarchy access` lists it under `outdated`; `--commands` prints its
command too. The command is the one adding the device runs, built from the
numbers in the old rule, and writes the rule as this version does. Then
unplug that device and plug it back in, so the access the earlier rule gave
its paired devices ends; until then the panel counts the interfaces that
still have it, as above. A rule file in any other form, such as one edited
by hand, is left alone.

## What the command does

For the G502 SE HERO on this machine it reads, on one line:

```
printf '%s\n' '# Logimarchy: 046d:c08b, its HID++ interface 01 only.' 'SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c08b", ENV{ID_USB_INTERFACE_NUM}=="01", DEVPATH!="*/????:046D:????.????/????:046D:????.????/hidraw/*", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-logimarchy-046d-c08b.rules >/dev/null && sudo udevadm control --reload-rules && sudo udevadm trigger --action=add --subsystem-match=hidraw '--property-match=DEVPATH=*/0003:046D:C08B.*'
```

1. `printf ... | sudo tee` writes the rule file for this model,
   `/etc/udev/rules.d/70-logimarchy-<vendor>-<product>.rules`: a comment and
   one rule. Running it again writes the same file again.
2. `udevadm control --reload-rules` has udev read its rules again.
3. `udevadm trigger --action=add` has udev apply them to this model's hidraw
   nodes, picked by the bus, vendor and product in their device path, not by
   node number, which can change between copying the command and running it.
   The add event is the one plugging the device in sends, so udev does what
   it does then: it applies the rules as they stand, which opens only the
   HID++ interface, and applies again the access that other rules give these
   nodes. It does not reset, unbind or re-enumerate anything, so a USB hub,
   and an Ethernet adapter on it, stay as they are.

The rule matches one model by its vendor and product id, and one USB
interface of it: the one whose report descriptor declares HID++. A device has
several interfaces, and the others, such as a keyboard's boot interface that
carries every key you type, stay closed. Logimarchy builds the rule from
numbers it read in sysfs, never from the name a device reports, so a device
cannot put text of its own into the command.

`TAG+="uaccess"` grants access to whoever is logged in at the seat, and only
while they are: another user logging in on the same machine does not keep it,
and nothing gets world-writable. The file name sorts before
`73-seat-late.rules`, which applies the access lists; a tag added after it
would be ignored.

What the interface carries besides HID++ depends on the device. On the G502
it also carries the keys its buttons send when they are bound to keys; on the
G Pro keyboard it also carries a keyboard report. Neither can be left out,
because HID++ shares that interface, so adding a device lets programs
running as you read what it sends there.

### The devices Logimarchy was made on

Added this way, the two devices it was developed and verified on get these
rules:

| Device | File | Rule |
|---|---|---|
| G502 SE HERO | `70-logimarchy-046d-c08b.rules` | `SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c08b", ENV{ID_USB_INTERFACE_NUM}=="01", DEVPATH!="*/????:046D:????.????/????:046D:????.????/hidraw/*", TAG+="uaccess"` |
| G Pro keyboard | `70-logimarchy-046d-c339.rules` | `SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c339", ENV{ID_USB_INTERFACE_NUM}=="01", DEVPATH!="*/????:046D:????.????/????:046D:????.????/hidraw/*", TAG+="uaccess"` |

Both were checked with `udevadm test` against the real devices: each rule
reaches the HID++ interface, and the boot interface of the same device stays
closed. Every other device is added the same way, with a rule built for its
own HID++ interface; [the guide](guide.md#devices) says what is verified and
what is not.

### Receivers and Bluetooth

A device behind a LIGHTSPEED, Unifying or Bolt receiver is reached through
the receiver, so the receiver is what you add. The kernel also makes a node
for each device paired with it, which carries that device's input, and which
would match its receiver's rule. Every USB rule leaves those out with the
`DEVPATH!=` condition above: a paired device's node sits under its
receiver's HID device, two HID devices before its hidraw directory, where
any other node has its USB interface. So it holds for any receiver, also one
Logimarchy does not know by its product id, and it never matches a wired
device. A LIGHTSPEED receiver's rule:

```
SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c539", ENV{ID_USB_INTERFACE_NUM}=="02", DEVPATH!="*/????:046D:????.????/????:046D:????.????/hidraw/*", TAG+="uaccess"
```

No receiver was at hand: the condition was checked against udev's matching
in the unit tests, and on the wired devices above, which it leaves open.

A device on Bluetooth has a single interface, which its rule names by vendor
and product, in `70-logimarchy-bt-<vendor>-<product>.rules`:

```
SUBSYSTEM=="hidraw", KERNELS=="0005:046D:B023.*", TAG+="uaccess"
```

Its command applies the rule the same way, picking the node by its device
path, `*/0005:046D:B023.*`.

## When a device stays dimmed

If the file is in place but the device is still not open, its page says so.
Running the command again applies the rule; so does reconnecting the device.
If it hangs off a hub that also carries your network, replug the device at
the hub, not the hub.

## Removing access

One device:

```
sudo rm /etc/udev/rules.d/70-logimarchy-046d-c08b.rules
sudo udevadm control --reload-rules
```

Every device Logimarchy was given, and the old rule of an earlier version if
it is still there:

```
sudo rm /etc/udev/rules.d/70-logimarchy*.rules
sudo udevadm control --reload-rules
```

`logimarchy access` lists the files under `rules`, the old one included. If
the old rule is in `/usr/lib/udev/rules.d` instead, remove it there:
`sudo rm /usr/lib/udev/rules.d/70-logimarchy.rules`, then reload as above.
Removing a file stops new access at once. A device plugged in now keeps the
access it has until it connects again, so unplug it and plug it back in,
turn a Bluetooth one off and on, or restart the machine; then udev applies
only the rules that remain. Nothing is cleared by hand, so access that other
rules give comes back with the device.

Removing the plugin does not remove the rules, because the plugin never
installed them. A rule on its own does nothing without a program that uses
the access it grants.

## Other programs that use the same access

Solaar ships one rule that opens every Logitech device. If it is installed,
your devices may already be open, and Logimarchy then needs nothing added. If
Solaar, ratbagd, OpenRGB or another tool for these devices is running, it
talks to the same interfaces. Logimarchy matches every reply to its own
requests, so their traffic does not confuse it, but two programs changing the
same setting will undo each other.
