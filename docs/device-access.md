# Device access

Logimarchy talks to Logitech devices through their hidraw nodes,
`/dev/hidraw*`. Linux creates those owned by root and readable by nobody else,
so out of the box the helper cannot open them. One udev rule fixes that, and
because it changes system configuration it is the one step Logimarchy cannot
take for you.

## What the rule does

```
# logimarchy-rule-version: 1
# Logitech HID interfaces, reachable by the user logged in at the seat.
# USB devices and receivers:
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", ATTRS{idVendor}=="046d", TAG+="uaccess"
# Bluetooth devices:
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", KERNELS=="0005:046D:*", TAG+="uaccess"
```

`TAG+="uaccess"` grants access to whoever is logged in at the seat, and only
while they are: another user logging in on the same machine does not keep it,
and nothing gets world-writable. It matches Logitech's vendor id only. The
helper itself opens only interfaces whose report descriptor declares HID++,
and sends them only the calls on its allowlist.

The file must be named with a number below 73. Access lists are applied by
`73-seat-late.rules`, and a tag added after that is ignored.

## Installing it

```
sudo tee /etc/udev/rules.d/70-logimarchy.rules >/dev/null <<'EOF'
# logimarchy-rule-version: 1
# Logitech HID interfaces, reachable by the user logged in at the seat.
# USB devices and receivers:
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", ATTRS{idVendor}=="046d", TAG+="uaccess"
# Bluetooth devices:
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", KERNELS=="0005:046D:*", TAG+="uaccess"
EOF
sudo udevadm control --reload-rules
sudo udevadm trigger --subsystem-match=hidraw --action=add
```

The trigger must use `--action=add`: access lists are only applied on an add
event, so a `change` trigger leaves the nodes as they were. It re-applies
rules and permissions to hidraw nodes only; it does not reset, unbind or
re-enumerate anything, so a USB hub, and an Ethernet adapter on it, stay as
they are. To touch nothing but the Logitech nodes, name them instead of the
subsystem:

```
sudo udevadm trigger --action=add $(grep -l '^HID_ID=.*:0000046D:' /sys/class/hidraw/hidraw*/device/uevent | sed 's#/device/uevent##')
```

Unplugging and replugging the device works too. If it hangs off a hub that
also carries your network, replug the device at the hub, not the hub.

Then check:

```
logimarchy access
```

Every node should say `"access": "ok"`, and the panel stops asking.

## Removing it

```
sudo rm /etc/udev/rules.d/70-logimarchy.rules
sudo udevadm control --reload-rules
```

Removing the plugin does not remove the rule, because the plugin never
installed it. The rule on its own does nothing without a program that uses
the access it grants.

## Other programs that use the same access

Solaar ships a rule of the same breadth. If Solaar, ratbagd, OpenRGB or
another tool for these devices is running, it talks to the same interfaces.
Logimarchy matches every reply to its own requests, so their traffic does not
confuse it, but two programs changing the same setting will undo each other.
