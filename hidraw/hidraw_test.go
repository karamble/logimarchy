package hidraw

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func descriptor(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".hex"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The four descriptors are the real ones of a G502 SE HERO and a G Pro
// keyboard. Interface 0 of each is the boot keyboard or mouse; interface 1
// carries HID++, and the keyboard's has no short report.
func TestParseDescriptorOnRealDevices(t *testing.T) {
	for _, tc := range []struct {
		name string
		want Reports
	}{
		{"c08b-if0", Reports{}},
		{"c08b-if1", Reports{Short: true, Long: true}},
		{"c339-if0", Reports{}},
		{"c339-if1", Reports{Long: true, VeryLong: true}},
	} {
		if got := ParseDescriptor(descriptor(t, tc.name)); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// Report ids on a standard page are not HID++, even when they are 0x10 or
// 0x11, which a byte scan for "85 11" would accept.
func TestReportIDsOutsideVendorPagesAreIgnored(t *testing.T) {
	d := []byte{
		0x05, 0x01, // usage page generic desktop
		0x85, 0x11, // report id 0x11
		0x06, 0x00, 0xFF, // usage page 0xFF00
		0x85, 0x10, // report id 0x10
	}
	if got := ParseDescriptor(d); got != (Reports{Short: true}) {
		t.Errorf("got %+v", got)
	}
}

func TestParseDescriptorSurvivesTruncation(t *testing.T) {
	full := descriptor(t, "c08b-if1")
	for i := range full {
		_ = ParseDescriptor(full[:i])
	}
	_ = ParseDescriptor([]byte{0xFE})
	_ = ParseDescriptor([]byte{0xFE, 0x05})
	_ = ParseDescriptor([]byte{0x07})
}

func FuzzParseDescriptor(f *testing.F) {
	f.Add([]byte{0x06, 0x00, 0xFF, 0x85, 0x11})
	f.Add([]byte{0xFE, 0x02, 0x00, 0x01, 0x02})
	f.Fuzz(func(t *testing.T, d []byte) { _ = ParseDescriptor(d) })
}

// writeNode lays out one fake /sys/class/hidraw entry.
func writeNode(t *testing.T, class, name, uevent string, desc []byte) {
	t.Helper()
	dev := filepath.Join(class, name, "device")
	if err := os.MkdirAll(dev, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "uevent"), []byte(uevent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dev, "report_descriptor"), desc, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanKeepsLogitechHIDPPNodesInNumericOrder(t *testing.T) {
	class := t.TempDir()
	mouse := "DRIVER=hid-generic\nHID_ID=0003:0000046D:0000C08B\nHID_NAME=Logitech G502 HERO Gaming Mouse\n"
	kbd := "HID_ID=0003:0000046D:0000C339\nHID_NAME=Logitech PRO Gaming Keyboard\n"
	other := "HID_ID=0003:00001038:00001642\nHID_NAME=SteelSeries Apex\n"
	writeNode(t, class, "hidraw5", mouse, descriptor(t, "c08b-if0"))
	writeNode(t, class, "hidraw6", mouse, descriptor(t, "c08b-if1"))
	writeNode(t, class, "hidraw10", kbd, descriptor(t, "c339-if1"))
	writeNode(t, class, "hidraw4", kbd, descriptor(t, "c339-if1"))
	writeNode(t, class, "hidraw7", other, descriptor(t, "c08b-if1"))
	writeNode(t, class, "hidraw8", "garbage\n", descriptor(t, "c08b-if1"))

	nodes, err := Scan(class)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	// hidraw10 sorts after hidraw6, which a string sort would get wrong.
	if got, want := strings.Join(names, ","), "hidraw4,hidraw6,hidraw10"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if n := nodes[1]; n.ID() != "046d:c08b" || n.Bus != BusUSB || n.Path != "/dev/hidraw6" || !n.Reports.Short {
		t.Errorf("mouse node: %+v", n)
	}
	// Every Logitech node, HID++ or not; the SteelSeries one and the
	// garbled one are not.
	var every []string
	for _, n := range Every(class, VendorLogitech) {
		every = append(every, n.Name)
	}
	if got := strings.Join(every, ","); got != "hidraw4,hidraw5,hidraw6,hidraw10" {
		t.Errorf("Every = %s", got)
	}
	// Not under a USB interface, so no interface number.
	if nodes[1].Interface != -1 {
		t.Errorf("interface = %d, want -1", nodes[1].Interface)
	}
}

func TestParseUeventRejectsMalformedIDs(t *testing.T) {
	for _, bad := range []string{
		"HID_ID=0003:0000046D\n",
		"HID_ID=zz:0000046D:0000C08B\n",
		"HID_ID=0003:0001046D:0000C08B\n",
		"HID_NAME=no id\n",
	} {
		var n Node
		if parseUevent(bad, &n) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// A LIGHTSPEED receiver is kept and marked; the HID device the kernel's
// receiver driver makes for a paired mouse, under the receiver's own, is
// left out, since the mouse is reached through the receiver.
func TestScanMarksReceiversAndSkipsTheirChildren(t *testing.T) {
	root := t.TempDir()
	class := filepath.Join(root, "class")
	recv := filepath.Join(root, "devices", "usb3", "3-4:1.2", "0003:046D:C539.0005")
	child := filepath.Join(recv, "0003:046D:407F.0006")
	for _, dir := range []string{class, recv, child} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir, uevent string) {
		os.WriteFile(filepath.Join(dir, "uevent"), []byte(uevent), 0o644)
		os.WriteFile(filepath.Join(dir, "report_descriptor"), descriptor(t, "c08b-if1"), 0o644)
	}
	// The USB interface the receiver's HID device sits on.
	os.WriteFile(filepath.Join(filepath.Dir(recv), "bInterfaceNumber"), []byte("02\n"), 0o644)
	write(recv, "DRIVER=logitech-djreceiver\nHID_ID=0003:0000046D:0000C539\nHID_NAME=Logitech USB Receiver\n")
	write(child, "DRIVER=logitech-hidpp-device\nHID_ID=0003:0000046D:0000407F\nHID_NAME=Logitech G502 LIGHTSPEED\n")
	for name, target := range map[string]string{"hidraw3": recv, "hidraw7": child} {
		os.MkdirAll(filepath.Join(class, name), 0o755)
		if err := os.Symlink(target, filepath.Join(class, name, "device")); err != nil {
			t.Fatal(err)
		}
	}
	nodes, err := Scan(class)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Name != "hidraw3" || !nodes[0].Receiver {
		t.Fatalf("got %+v, want the receiver alone, marked", nodes)
	}
	if nodes[0].Interface != 2 {
		t.Errorf("receiver interface = %d, want 2", nodes[0].Interface)
	}
	// Every keeps both, the paired device's marked.
	all := Every(class, VendorLogitech)
	if len(all) != 2 || all[0].Name != "hidraw3" || all[0].Paired || !all[0].Receiver || all[1].Name != "hidraw7" || !all[1].Paired || all[1].Receiver {
		t.Errorf("Every = %+v", all)
	}
	if IsReceiver(0xc08b) || !IsReceiver(0xc547) || !IsReceiver(0xc548) || !IsReceiver(0xc52b) {
		t.Error("IsReceiver is wrong about a mouse or a receiver")
	}
	if ReceiverName(0xc548) != "Bolt receiver" || ReceiverName(0xc52b) != "Unifying receiver" || ReceiverName(0xc08b) != "" {
		t.Error("ReceiverName is wrong")
	}
}
