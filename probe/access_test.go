package probe

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/udev"
)

// fakeNode lays out one hidraw node the way sysfs does: the class entry's
// device link points at a HID device under a USB interface, which says its
// interface number.
func fakeNode(t *testing.T, root, name, usbIf, hidDev, uevent, descriptor string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "hidraw", "testdata", descriptor+".hex"))
	if err != nil {
		t.Fatal(err)
	}
	desc, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	ifDir := filepath.Join(root, "devices", usbIf)
	dev := filepath.Join(ifDir, hidDev)
	if err := os.MkdirAll(dev, 0o755); err != nil {
		t.Fatal(err)
	}
	num := usbIf[strings.LastIndex(usbIf, ".")+1:]
	os.WriteFile(filepath.Join(ifDir, "bInterfaceNumber"), []byte("0"+num+"\n"), 0o644)
	os.WriteFile(filepath.Join(dev, "uevent"), []byte(uevent), 0o644)
	os.WriteFile(filepath.Join(dev, "report_descriptor"), desc, 0o644)
	entry := filepath.Join(root, "class", name)
	os.MkdirAll(entry, 0o755)
	if err := os.Symlink(dev, filepath.Join(entry, "device")); err != nil {
		t.Fatal(err)
	}
}

// Once the old rule is gone, what stays open without a rule of Logimarchy's
// behind it is what it left: the boot interfaces, and a device never added.
// The HID++ interface of the device added is accounted for by its rule.
func TestLingeringIsWhatNoRuleExplains(t *testing.T) {
	root := t.TempDir()
	mouse := "HID_ID=0003:0000046D:0000C08B\nHID_NAME=Logitech G502\n"
	kbd := "HID_ID=0003:0000046D:0000C339\nHID_NAME=Logitech PRO\n"
	fakeNode(t, root, "hidraw5", "3-1:1.0", "0003:046D:C08B.0001", mouse, "c08b-if0")
	fakeNode(t, root, "hidraw6", "3-1:1.1", "0003:046D:C08B.0002", mouse, "c08b-if1")
	fakeNode(t, root, "hidraw3", "3-2:1.0", "0003:046D:C339.0003", kbd, "c339-if0")
	fakeNode(t, root, "hidraw4", "3-2:1.1", "0003:046D:C339.0004", kbd, "c339-if1")

	rules := t.TempDir()
	class := filepath.Join(root, "class")
	nodes, err := hidraw.Scan(class)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("scan: %v %+v", err, nodes)
	}
	g, err := udev.For(nodes[1], rules) // the mouse, hidraw6
	if err != nil || nodes[1].Name != "hidraw6" {
		t.Fatalf("grant: %v %+v", err, nodes[1])
	}
	os.WriteFile(g.File, []byte(g.Rule), 0o644)

	all := func(hidraw.Node) bool { return true }
	if got := strings.Join(Lingering(class, rules, all), ","); got != "hidraw3,hidraw4,hidraw5" {
		t.Errorf("lingering = %s, want the boot interfaces and the keyboard never added", got)
	}
	// Replugged: only what the rules open is open, and nothing lingers.
	onlyAdded := func(n hidraw.Node) bool { return n.Name == "hidraw6" }
	if got := Lingering(class, rules, onlyAdded); len(got) != 0 {
		t.Errorf("lingering after a replug = %v", got)
	}
}
