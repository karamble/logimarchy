package udev

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karamble/logimarchy/hidraw"
)

func node(name string, bus, product uint16, iface int) hidraw.Node {
	return hidraw.Node{Name: name, Path: "/dev/" + name, Bus: bus, Vendor: hidraw.VendorLogitech, Product: product, Interface: iface}
}

// The two devices Logimarchy was made on: each rule names the interface
// that carries HID++, interface 1 on both, and nothing else.
func TestRulesForWiredDevices(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		n    hidraw.Node
		file string
		rule string
	}{
		{node("hidraw6", hidraw.BusUSB, 0xc08b, 1), "70-logimarchy-046d-c08b.rules",
			"# Logimarchy: 046d:c08b, its HID++ interface 01 only.\n" +
				`SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c08b", ENV{ID_USB_INTERFACE_NUM}=="01", TAG+="uaccess"` + "\n"},
		{node("hidraw4", hidraw.BusUSB, 0xc339, 1), "70-logimarchy-046d-c339.rules",
			"# Logimarchy: 046d:c339, its HID++ interface 01 only.\n" +
				`SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c339", ENV{ID_USB_INTERFACE_NUM}=="01", TAG+="uaccess"` + "\n"},
	} {
		g, err := For(tc.n, dir)
		if err != nil {
			t.Fatal(err)
		}
		if g.File != filepath.Join(dir, tc.file) {
			t.Errorf("file = %s, want %s", g.File, tc.file)
		}
		if g.Rule != tc.rule {
			t.Errorf("rule =\n%s\nwant\n%s", g.Rule, tc.rule)
		}
		if g.Added {
			t.Error("added before the file exists")
		}
		if !strings.HasSuffix(g.Command, "udevadm trigger --action=add /sys/class/hidraw/"+tc.n.Name) {
			t.Errorf("the command does not apply the rule to %s alone: %s", tc.n.Name, g.Command)
		}
	}
}

func TestRuleForBluetooth(t *testing.T) {
	g, err := For(node("hidraw9", hidraw.BusBluetooth, 0xb023, -1), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := "# Logimarchy: 046d:b023 over Bluetooth.\n" + `SUBSYSTEM=="hidraw", KERNELS=="0005:046D:B023.*", TAG+="uaccess"` + "\n"
	if g.Rule != want || filepath.Base(g.File) != "70-logimarchy-bt-046d-b023.rules" {
		t.Errorf("got %s %q", g.File, g.Rule)
	}
}

// fnmatch matches the way udev does, with fnmatch(3) and no flags: a star
// matches any run of characters, slashes included, and a question mark any
// one character.
func fnmatch(pattern, s string) bool {
	if pattern == "" {
		return s == ""
	}
	switch pattern[0] {
	case '*':
		for i := 0; i <= len(s); i++ {
			if fnmatch(pattern[1:], s[i:]) {
				return true
			}
		}
		return false
	case '?':
		return s != "" && fnmatch(pattern[1:], s[1:])
	}
	return s != "" && s[0] == pattern[0] && fnmatch(pattern[1:], s[1:])
}

// A receiver's rule keeps its own node and leaves out the ones the kernel
// makes for the devices paired with it, whose input would otherwise be
// readable too.
func TestReceiverRuleLeavesOutPairedDevices(t *testing.T) {
	n := node("hidraw8", hidraw.BusUSB, 0xc539, 2)
	n.Receiver = true
	g, err := For(n, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.Rule, `ENV{ID_MODEL_ID}=="c539", ENV{ID_USB_INTERFACE_NUM}=="02"`) {
		t.Fatalf("rule: %s", g.Rule)
	}
	_, rest, ok := strings.Cut(g.Rule, `DEVPATH!="`)
	if !ok {
		t.Fatalf("no exclusion in %s", g.Rule)
	}
	pattern, _, _ := strings.Cut(rest, `"`)
	const usbIf = "/devices/pci0000:00/0000:00:14.0/usb3/3-4/3-4.1/3-4.1.2/3-4.1.2:1.2"
	own := usbIf + "/0003:046D:C539.0005/hidraw/hidraw8"
	paired := usbIf + "/0003:046D:C539.0005/0003:046D:407F.0006/hidraw/hidraw9"
	if fnmatch(pattern, own) {
		t.Errorf("the exclusion %q leaves out the receiver's own node", pattern)
	}
	if !fnmatch(pattern, paired) {
		t.Errorf("the exclusion %q keeps a paired device's node", pattern)
	}
	if !fnmatch("*/hidraw/*", own) || fnmatch("a?c", "abbc") {
		t.Error("fnmatch itself is wrong")
	}
}

func TestRefusesWhatItCannotNameExactly(t *testing.T) {
	dir := t.TempDir()
	other := node("hidraw6", hidraw.BusUSB, 0x1642, 0)
	other.Vendor = 0x1038
	for _, n := range []hidraw.Node{
		other,
		node("hidraw6", hidraw.BusUSB, 0xc08b, -1),
		node("hidraw6", hidraw.BusUSB, 0xc08b, 256),
		node("hidraw6", 0x0018, 0xc08b, 1),
		node("hidraw6;reboot", hidraw.BusUSB, 0xc08b, 1),
		node("../hidraw6", hidraw.BusUSB, 0xc08b, 1),
		node("hidraw", hidraw.BusUSB, 0xc08b, 1),
		node("hidraw99999999999999999999", hidraw.BusUSB, 0xc08b, 1),
	} {
		if g, err := For(n, dir); err == nil {
			t.Errorf("accepted %+v: %s", n, g.Command)
		}
	}
}

func TestAddedAndFiles(t *testing.T) {
	dir := t.TempDir()
	n := node("hidraw6", hidraw.BusUSB, 0xc08b, 1)
	g, _ := For(n, dir)
	if err := os.WriteFile(g.File, []byte(g.Rule), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "70-uaccess.rules"), nil, 0o644)
	if g, _ := For(n, dir); !g.Added {
		t.Error("not added with the file in place")
	}
	if got := Files(dir); len(got) != 1 || got[0] != g.File {
		t.Errorf("files = %v", got)
	}
}

// The command, run by a shell, writes exactly the rule: the quoting holds.
// sudo and udevadm are stand-ins that record what they were asked.
func TestCommandWritesTheRule(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "udevadm.log")
	os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "udevadm"), []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755)
	dir := t.TempDir()
	recv := node("hidraw8", hidraw.BusUSB, 0xc539, 2)
	recv.Receiver = true
	for _, n := range []hidraw.Node{node("hidraw6", hidraw.BusUSB, 0xc08b, 1), recv, node("hidraw9", hidraw.BusBluetooth, 0xb023, -1)} {
		g, err := For(n, dir)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(g.Rule, '\'') {
			t.Fatalf("a quote in the rule would end the quoting: %s", g.Rule)
		}
		os.Remove(log)
		cmd := exec.Command(bash, "-c", g.Command)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", g.Command, err, out)
		}
		got, err := os.ReadFile(g.File)
		if err != nil || string(got) != g.Rule {
			t.Errorf("wrote %q, want %q (%v)", got, g.Rule, err)
		}
		calls, _ := os.ReadFile(log)
		if want := "control --reload-rules\ntrigger --action=add /sys/class/hidraw/" + n.Name + "\n"; string(calls) != want {
			t.Errorf("udevadm was asked %q, want %q", calls, want)
		}
	}
}

// The old rule is found, listed with the rest, and its command takes it out
// and refreshes every Logitech node it opened, by number alone.
func TestLegacyRule(t *testing.T) {
	dir := t.TempDir()
	if FindLegacy(dir, []string{"hidraw3"}) != nil {
		t.Fatal("found an old rule that is not there")
	}
	old := filepath.Join(dir, LegacyFile)
	os.WriteFile(old, []byte("KERNEL==\"hidraw*\", ATTRS{idVendor}==\"046d\", TAG+=\"uaccess\"\n"), 0o644)
	g, _ := For(node("hidraw6", hidraw.BusUSB, 0xc08b, 1), dir)
	os.WriteFile(g.File, []byte(g.Rule), 0o644)
	if got := Files(dir); len(got) != 2 || got[0] != g.File || got[1] != old {
		t.Errorf("files = %v, want the device's rule and the old one", got)
	}
	l := FindLegacy(dir, []string{"hidraw3", "hidraw6", "hidraw6;reboot", "../x"})
	if l == nil || l.File != old {
		t.Fatalf("legacy = %+v", l)
	}
	want := "sudo rm " + old + " && sudo udevadm control --reload-rules" +
		" && sudo setfacl -b /dev/hidraw3 /dev/hidraw6" +
		" && sudo udevadm trigger --action=add /sys/class/hidraw/hidraw3 /sys/class/hidraw/hidraw6"
	if l.Command != want {
		t.Errorf("command =\n%s\nwant\n%s", l.Command, want)
	}
	if l := FindLegacy(dir, nil); l == nil || strings.Contains(l.Command, "setfacl") {
		t.Errorf("with no nodes: %+v", l)
	}
}

// Run by a shell, the old rule's command removes the file and asks udev and
// setfacl for exactly what it says; sudo, setfacl and udevadm are stand-ins.
func TestLegacyCommandRuns(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "calls.log")
	os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755)
	for _, tool := range []string{"udevadm", "setfacl"} {
		os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\necho "+tool+" \"$@\" >> "+log+"\n"), 0o755)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, LegacyFile), nil, 0o644)
	l := FindLegacy(dir, []string{"hidraw4"})
	cmd := exec.Command(bash, "-c", l.Command)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", l.Command, err, out)
	}
	if _, err := os.Stat(l.File); err == nil {
		t.Error("the old rule is still there")
	}
	calls, _ := os.ReadFile(log)
	want := "udevadm control --reload-rules\nsetfacl -b /dev/hidraw4\nudevadm trigger --action=add /sys/class/hidraw/hidraw4\n"
	if string(calls) != want {
		t.Errorf("calls %q, want %q", calls, want)
	}
}
