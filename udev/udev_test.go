package udev

import (
	"fmt"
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

// pairedOut ends every USB rule: it leaves out the nodes made for devices
// paired with a receiver.
const pairedOut = `, DEVPATH!="*/????:046D:????.????/????:046D:????.????/hidraw/*", TAG+="uaccess"`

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
				`SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c08b", ENV{ID_USB_INTERFACE_NUM}=="01"` + pairedOut + "\n"},
		{node("hidraw4", hidraw.BusUSB, 0xc339, 1), "70-logimarchy-046d-c339.rules",
			"# Logimarchy: 046d:c339, its HID++ interface 01 only.\n" +
				`SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="c339", ENV{ID_USB_INTERFACE_NUM}=="01"` + pairedOut + "\n"},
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
		// Applied to the model's nodes by the vendor and product in their
		// device path, never by a node number, which can change between
		// showing the command and running it.
		if !strings.HasSuffix(g.Command, fmt.Sprintf("udevadm trigger --action=add --subsystem-match=hidraw '--property-match=DEVPATH=*/0003:046D:%04X.*'", tc.n.Product)) ||
			strings.Contains(g.Command, tc.n.Name) || strings.Contains(g.Command, "setfacl") {
			t.Errorf("the command does not apply the rule to the model alone: %s", g.Command)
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
	if !strings.HasSuffix(g.Command, "'--property-match=DEVPATH=*/0005:046D:B023.*'") {
		t.Errorf("command %s", g.Command)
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

	// A receiver missing from the list of known ones, which the scan
	// takes for a plain device, gets the same exclusion.
	unknown, err := For(node("hidraw8", hidraw.BusUSB, 0xc545, 2), t.TempDir())
	if err != nil || !strings.Contains(unknown.Rule, `DEVPATH!="`+pattern+`"`) {
		t.Errorf("an unlisted receiver's rule keeps its paired devices: %s %v", unknown.Rule, err)
	}

	// The trigger picks the model's nodes, the paired devices' under the
	// receiver too (their rule leaves them closed), and nothing else.
	_, glob, _ := strings.Cut(g.Command, "'--property-match=DEVPATH=")
	glob = strings.TrimSuffix(glob, "'")
	for path, want := range map[string]bool{
		own:    true,
		paired: true,
		"/devices/pci0000:00/0000:00:14.0/usb3/3-4/3-4.1/3-4.1.1/3-4.1.1:1.1/0003:046D:C339.000F/hidraw/hidraw4": false,
		"/devices/pci0000:00/0000:00:14.0/usb3/3-5/3-5:1.0/0003:1038:C539.0001/hidraw/hidraw2":                   false,
	} {
		if fnmatch(glob, path) != want {
			t.Errorf("trigger glob %q on %s: want %v", glob, path, want)
		}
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
		want := fmt.Sprintf("control --reload-rules\ntrigger --action=add --subsystem-match=hidraw --property-match=DEVPATH=*/%04X:046D:%04X.*\n", n.Bus, n.Product)
		if string(calls) != want {
			t.Errorf("udevadm was asked %q, want %q", calls, want)
		}
	}
}

// The old rule is found and listed with the rest, and its command takes it
// out and has udev read its rules again, nothing more: it names no node and
// clears no access list, which would remove access other tools set up.
func TestLegacyRule(t *testing.T) {
	dir := t.TempDir()
	if FindLegacy(dir) != nil {
		t.Fatal("found an old rule that is not there")
	}
	old := filepath.Join(dir, LegacyFile)
	os.WriteFile(old, []byte("KERNEL==\"hidraw*\", ATTRS{idVendor}==\"046d\", TAG+=\"uaccess\"\n"), 0o644)
	g, _ := For(node("hidraw6", hidraw.BusUSB, 0xc08b, 1), dir)
	os.WriteFile(g.File, []byte(g.Rule), 0o644)
	if got := Files(dir); len(got) != 2 || got[0] != g.File || got[1] != old {
		t.Errorf("files = %v, want the device's rule and the old one", got)
	}
	l := FindLegacy(t.TempDir(), dir)
	if l == nil || l.File != old {
		t.Fatalf("legacy = %+v, want it found in the second place", l)
	}
	if want := "sudo rm " + old + " && sudo udevadm control --reload-rules"; l.Command != want {
		t.Errorf("command =\n%s\nwant\n%s", l.Command, want)
	}
}

// Run by a shell, the old rule's command removes the file and has udev read
// its rules again; sudo and udevadm are stand-ins.
func TestLegacyCommandRuns(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "calls.log")
	os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "udevadm"), []byte("#!/bin/sh\necho udevadm \"$@\" >> "+log+"\n"), 0o755)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, LegacyFile), nil, 0o644)
	l := FindLegacy(dir)
	cmd := exec.Command(bash, "-c", l.Command)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", l.Command, err, out)
	}
	if _, err := os.Stat(l.File); err == nil {
		t.Error("the old rule is still there")
	}
	if calls, _ := os.ReadFile(log); string(calls) != "udevadm control --reload-rules\n" {
		t.Errorf("calls %q", calls)
	}
}

// The guide shows the commands for the G502 and the old rule as Logimarchy
// builds them, word for word, so the two cannot drift apart.
func TestGuideShowsTheCommandsAsBuilt(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "docs", "device-access.md"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := For(node("hidraw6", hidraw.BusUSB, 0xc08b, 1), Dir)
	if err != nil {
		t.Fatal(err)
	}
	legacy := "sudo rm " + filepath.Join(Dir, LegacyFile) + " && sudo udevadm control --reload-rules"
	for _, want := range []string{g.Command, legacy} {
		if !strings.Contains(string(guide), "\n"+want+"\n") {
			t.Errorf("docs/device-access.md does not show, on a line of its own:\n%s", want)
		}
	}
	kbd, _ := For(node("hidraw4", hidraw.BusUSB, 0xc339, 1), Dir)
	for _, g := range []Grant{g, kbd} {
		rule := strings.Split(strings.TrimSpace(g.Rule), "\n")[1]
		if !strings.Contains(string(guide), "`"+rule+"`") {
			t.Errorf("the table does not show the rule %s", rule)
		}
	}
	recv := node("hidraw8", hidraw.BusUSB, 0xc539, 2)
	recv.Receiver = true
	r, _ := For(recv, Dir)
	b, _ := For(node("hidraw9", hidraw.BusBluetooth, 0xb023, -1), Dir)
	for _, g := range []Grant{r, b} {
		rule := strings.Split(strings.TrimSpace(g.Rule), "\n")[1]
		if !strings.Contains(string(guide), "\n"+rule+"\n") {
			t.Errorf("the guide does not show the example rule %s", rule)
		}
	}
}

// A device rule in the form 1.0.0 and 1.0.1 wrote, without the paired-device
// condition, is found and rewritten from its own numbers; one in the current
// form, one edited by hand, a Bluetooth one and the old vendor-wide rule are
// not taken for it.
func TestOutdatedRules(t *testing.T) {
	dir := t.TempDir()
	earlier := func(pid, iface string) string {
		return "# Logimarchy: 046d:" + pid + ", its HID++ interface " + iface + " only.\n" +
			`SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="046d", ENV{ID_MODEL_ID}=="` + pid + `", ENV{ID_USB_INTERFACE_NUM}=="` + iface + `", TAG+="uaccess"` + "\n"
	}
	os.WriteFile(filepath.Join(dir, "70-logimarchy-046d-c545.rules"), []byte(earlier("c545", "02")), 0o644)
	os.WriteFile(filepath.Join(dir, "70-logimarchy-046d-c08b.rules"), []byte(earlier("c08b", "01")), 0o644)
	current, _ := For(node("hidraw4", hidraw.BusUSB, 0xc339, 1), dir)
	os.WriteFile(current.File, []byte(current.Rule), 0o644)
	os.WriteFile(filepath.Join(dir, "70-logimarchy-046d-c077.rules"), []byte(earlier("c077", "00")+"# mine\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "70-logimarchy-046d-c099.rules"), []byte(earlier("c098", "00")), 0o644)
	bt, _ := For(node("hidraw9", hidraw.BusBluetooth, 0xb023, -1), dir)
	os.WriteFile(bt.File, []byte(bt.Rule), 0o644)
	os.WriteFile(filepath.Join(dir, LegacyFile), nil, 0o644)

	got := FindOutdated(dir)
	if len(got) != 2 || filepath.Base(got[0].File) != "70-logimarchy-046d-c08b.rules" || filepath.Base(got[1].File) != "70-logimarchy-046d-c545.rules" {
		t.Fatalf("outdated = %+v, want the mouse's and the receiver's", got)
	}
	recv, _ := For(node("hidraw8", hidraw.BusUSB, 0xc545, 2), dir)
	if got[1].Rule != recv.Rule || got[1].Command != recv.Command || !strings.Contains(got[1].Rule, `DEVPATH!="`) {
		t.Errorf("rewrite = %+v, want the rule this version builds", got[1])
	}
}
