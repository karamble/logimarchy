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

The card shows the command that takes it out; `logimarchy access --commands`
prints it first. On this machine it reads, on one line:

```
sudo rm /etc/udev/rules.d/70-logimarchy.rules && sudo udevadm control --reload-rules && sudo setfacl -b /dev/hidraw3 /dev/hidraw4 /dev/hidraw5 /dev/hidraw6 && sudo udevadm trigger --action=add /sys/class/hidraw/hidraw3 /sys/class/hidraw/hidraw4 /sys/class/hidraw/hidraw5 /sys/class/hidraw/hidraw6
```

1. `rm` takes the old rule out, and `udevadm control --reload-rules` has udev
   read its rules again.
2. The access the old rule gave stays on a node until its device goes away,
   so `setfacl -b` clears it, on every Logitech node: the ones Logimarchy uses
   and the rest.
3. `udevadm trigger --action=add` has udev apply the rules that remain to
   those nodes, which opens the devices you added again, and only them.

Unplugging each Logitech device and plugging it back in, or restarting the
machine, does what steps 2 and 3 do. Logimarchy lets go of a device whose
access was taken back, so a device you have not added shows as not added
right away; add the ones you use as described above.

## What the command does

For the G502 SE HERO on this machine it reads, on one line:

```
printf '%s\n' '# Logimarchy: 046d:c08b, its HID++ interface 01 only.' 'SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c08b", ENV{ID_USB_INTERFACE_NUM}=="01", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-logimarchy-046d-c08b.rules >/dev/null && sudo udevadm control --reload-rules && sudo udevadm trigger --action=add /sys/class/hidraw/hidraw6
```

1. `printf ... | sudo tee` writes the rule file for this model,
   `/etc/udev/rules.d/70-logimarchy-<vendor>-<product>.rules`: a comment and
   one rule. Running it again writes the same file again.
2. `udevadm control --reload-rules` has udev read its rules again.
3. `udevadm trigger --action=add` applies them to this device's node and no
   other. It does not reset, unbind or re-enumerate anything, so a USB hub,
   and an Ethernet adapter on it, stay as they are. Access lists are only
   applied on an add event, which is why the action is `add`.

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
| G502 SE HERO | `70-logimarchy-046d-c08b.rules` | `SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c08b", ENV{ID_USB_INTERFACE_NUM}=="01", TAG+="uaccess"` |
| G Pro keyboard | `70-logimarchy-046d-c339.rules` | `SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c339", ENV{ID_USB_INTERFACE_NUM}=="01", TAG+="uaccess"` |

Both were checked with `udevadm test` against the real devices: each rule
reaches the HID++ interface, and the boot interface of the same device stays
closed. Every other device is added the same way, with a rule built for its
own HID++ interface; [the guide](guide.md#devices) says what is verified and
what is not.

### Receivers and Bluetooth

A device behind a LIGHTSPEED, Unifying or Bolt receiver is reached through
the receiver, so the receiver is what you add. The kernel also makes a node
for each device paired with it, which carries that device's input; the
receiver's rule leaves those out with one more condition:

```
SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c539", ENV{ID_USB_INTERFACE_NUM}=="02", DEVPATH!="*/????:046D:????.????/????:046D:????.????/hidraw/*", TAG+="uaccess"
```

No receiver was at hand, so this rule is built the same way but untested on
hardware.

A device on Bluetooth has a single interface, which its rule names by vendor
and product, in `70-logimarchy-bt-<vendor>-<product>.rules`:

```
SUBSYSTEM=="hidraw", KERNELS=="0005:046D:B023.*", TAG+="uaccess"
```

## When a device stays dimmed

If the file is in place but the device is still not open, its page says so.
Running the command again applies the rule; so does unplugging the device and
plugging it back in. If it hangs off a hub that also carries your network,
replug the device at the hub, not the hub.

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

`logimarchy access` lists the files under `rules`, the old one included. Removing a file stops new
access at once; a device plugged in now keeps it until it is unplugged or the
machine restarts. To take it back right away, clear the access list of the
device's node, which `logimarchy access` names:

```
sudo setfacl -b /dev/hidraw6
```

or of every Logitech node at once:

```
for n in $(grep -l '^HID_ID=.*:0000046D:' /sys/class/hidraw/hidraw*/device/uevent | cut -d/ -f5); do sudo setfacl -b /dev/$n; done
```

Removing the plugin does not remove the rules, because the plugin never
installed them. A rule on its own does nothing without a program that uses
the access it grants.

## Other programs that use the same access

Solaar ships one rule that opens every Logitech device. If it is installed,
your devices may already be open, and Logimarchy then needs nothing added. If
Solaar, ratbagd, OpenRGB or another tool for these devices is running, it
talks to the same interfaces. Logimarchy matches every reply to its own requests, so
their traffic does not confuse it, but two programs changing the same setting
will undo each other.
