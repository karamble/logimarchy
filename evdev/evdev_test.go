package evdev

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unsafe"
)

// The G502 HERO's keyboard interface, as sysfs printed it on this machine.
const g502Keys = "733eff 0 0 483ffff17aff32d bfd4444600000000 1 130ff38b17c007 ffe77bfad941dfff febeffdfffefffff fffffffffffffffe"

func TestHasBit(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want bool
	}{
		{0, false}, // KEY_RESERVED
		{1, true},  // KEY_ESC
		{KeyF13, true},
		{KeyF24, true},
		{1000, false}, // past the bitmap
	} {
		if got := HasBit(g502Keys, tc.n); got != tc.want {
			t.Errorf("HasBit(g502, %d) = %v, want %v", tc.n, got, tc.want)
		}
	}
	if HasBit("1943", 0) != true || HasBit("1040", 0) != false {
		t.Error("REL_X is bit 0 of the rel bitmap")
	}
	if HasBit("", 0) || HasBit("zz", 0) {
		t.Error("an empty or broken bitmap has no bits")
	}
}

func TestEncodeDecode(t *testing.T) {
	in := []Event{{Type: EvKey, Code: KeyF13, Value: 1}, {Type: EvSyn, Code: SynReport}, {Type: EvKey, Code: 30, Value: -1}}
	b := Encode(in...)
	if len(b) != 3*eventSize {
		t.Fatalf("encoded %d bytes, want %d", len(b), 3*eventSize)
	}
	// A trailing partial event is dropped.
	got := Decode(append(b, 1, 2, 3))
	if !reflect.DeepEqual(got, in) {
		t.Errorf("Decode(Encode(x)) = %+v, want %+v", got, in)
	}
}

func TestSetupLayout(t *testing.T) {
	if s := unsafe.Sizeof(uinputSetup{}); s != 92 {
		t.Errorf("sizeof(uinput_setup) = %d, want 92, which UI_DEV_SETUP's number encodes", s)
	}
}

// sysfs builds a fake /sys with one USB device and returns the class dir.
// Each input is {interface, name, vendor, product, key bitmap, rel bitmap}.
func sysfs(t *testing.T, inputs ...[6]string) string {
	t.Helper()
	root := t.TempDir()
	class := filepath.Join(root, "class", "input")
	usb := filepath.Join(root, "devices", "usb3", "3-4")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(class, 0o755))
	must(os.MkdirAll(usb, 0o755))
	must(os.WriteFile(filepath.Join(usb, "idVendor"), []byte("046d\n"), 0o644))
	for i, in := range inputs {
		input := filepath.Join(usb, "3-4:1."+in[0], "0003:046D:C08B.0001", "input", "input"+string(rune('0'+i)))
		event := filepath.Join(input, "event"+string(rune('0'+i)))
		must(os.MkdirAll(filepath.Join(input, "id"), 0o755))
		must(os.MkdirAll(filepath.Join(input, "capabilities"), 0o755))
		must(os.MkdirAll(event, 0o755))
		must(os.WriteFile(filepath.Join(input, "name"), []byte(in[1]+"\n"), 0o644))
		must(os.WriteFile(filepath.Join(input, "id", "vendor"), []byte(in[2]+"\n"), 0o644))
		must(os.WriteFile(filepath.Join(input, "id", "product"), []byte(in[3]+"\n"), 0o644))
		must(os.WriteFile(filepath.Join(input, "capabilities", "key"), []byte(in[4]+"\n"), 0o644))
		must(os.WriteFile(filepath.Join(input, "capabilities", "rel"), []byte(in[5]+"\n"), 0o644))
		must(os.Symlink(input, filepath.Join(event, "device")))
		must(os.Symlink(event, filepath.Join(class, "event"+string(rune('0'+i)))))
	}
	return class
}

func TestMouseKeys(t *testing.T) {
	class := sysfs(t,
		[6]string{"0", "Logitech G502 HERO Gaming Mouse", "046d", "c08b", "1f0000 0 0 0 0", "1943"},
		[6]string{"1", "Logitech G502 HERO Gaming Mouse Keyboard", "046d", "c08b", g502Keys, "1040"},
	)
	got, err := MouseKeys(class)
	if err != nil {
		t.Fatal(err)
	}
	want := []Node{{Path: "/dev/input/event1", Name: "Logitech G502 HERO Gaming Mouse Keyboard", USBID: "046d:c08b"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MouseKeys = %+v, want %+v", got, want)
	}
}

// A keyboard can send F13 too, but nothing on it moves a pointer, so its
// keys are never read.
func TestMouseKeysSkipsKeyboards(t *testing.T) {
	class := sysfs(t,
		[6]string{"0", "Logitech PRO Gaming Keyboard", "046d", "c339", g502Keys, "0"},
		[6]string{"1", "Logitech PRO Gaming Keyboard", "046d", "c339", g502Keys, "1040"},
	)
	got, err := MouseKeys(class)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("MouseKeys listed a keyboard: %+v", got)
	}
}

func TestMouseKeysSkipsOtherVendors(t *testing.T) {
	class := sysfs(t,
		[6]string{"0", "Some Mouse", "1532", "0084", "1f0000 0 0 0 0", "1943"},
		[6]string{"1", "Some Mouse Keyboard", "1532", "0084", g502Keys, "0"},
	)
	got, _ := MouseKeys(class)
	if len(got) != 0 {
		t.Errorf("MouseKeys listed a device that is not Logitech's: %+v", got)
	}
}

// TestHardware lists this machine's mouse keyboard interfaces and creates a
// virtual keyboard. It types nothing. Run it with LOGIMARCHY_HW=1.
func TestHardware(t *testing.T) {
	if os.Getenv("LOGIMARCHY_HW") == "" {
		t.Skip("set LOGIMARCHY_HW=1 to run against this machine's devices")
	}
	nodes, err := MouseKeys(SysfsClass)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("mouse keyboard interfaces: %+v", nodes)
	for _, n := range nodes {
		r, err := Open(n.Path)
		if err != nil {
			t.Errorf("opening %s: %v", n.Path, err)
			continue
		}
		r.Close()
	}
	kb, err := NewKeyboard(UinputPath, "logimarchy test keyboard")
	if err != nil {
		t.Fatal(err)
	}
	if err := kb.Close(); err != nil {
		t.Error(err)
	}
	if err := kb.Key(30, true); err != ErrClosed {
		t.Errorf("Key after Close = %v, want ErrClosed", err)
	}
}

// Behind a receiver a wireless keyboard and a wireless mouse share one USB
// device. Only the mouse's keys are read: the keyboard is a product with no
// pointer of its own, and the receiver's own keyboard interface, which
// passes on any paired keyboard's keys, is never read at all.
func TestMouseKeysBehindAReceiver(t *testing.T) {
	root := t.TempDir()
	class := filepath.Join(root, "class", "input")
	usb := filepath.Join(root, "devices", "usb3", "3-4")
	os.MkdirAll(class, 0o755)
	os.MkdirAll(usb, 0o755)
	os.WriteFile(filepath.Join(usb, "idVendor"), []byte("046d\n"), 0o644)
	n := 0
	input := func(hidPath, product, keys, rel, name string) {
		t.Helper()
		in := filepath.Join(usb, hidPath, "input", "input"+string(rune('a'+n)))
		ev := filepath.Join(in, "event"+string(rune('a'+n)))
		for _, d := range []string{filepath.Join(in, "id"), filepath.Join(in, "capabilities"), ev} {
			os.MkdirAll(d, 0o755)
		}
		os.WriteFile(filepath.Join(in, "name"), []byte(name+"\n"), 0o644)
		os.WriteFile(filepath.Join(in, "id", "vendor"), []byte("046d\n"), 0o644)
		os.WriteFile(filepath.Join(in, "id", "product"), []byte(product+"\n"), 0o644)
		os.WriteFile(filepath.Join(in, "capabilities", "key"), []byte(keys+"\n"), 0o644)
		os.WriteFile(filepath.Join(in, "capabilities", "rel"), []byte(rel+"\n"), 0o644)
		os.Symlink(in, filepath.Join(ev, "device"))
		os.Symlink(ev, filepath.Join(class, "event"+string(rune('a'+n))))
		n++
	}
	recv := filepath.Join("3-4:1.2", "0003:046D:C539.0005")
	input(filepath.Join("3-4:1.0", "0003:046D:C539.0003"), "c539", g502Keys, "0", "Logitech USB Receiver")
	input(filepath.Join("3-4:1.1", "0003:046D:C539.0004"), "c539", "0", "1943", "Logitech USB Receiver Mouse")
	input(filepath.Join(recv, "0003:046D:407F.0006"), "407f", "0", "1943", "Logitech G502 LIGHTSPEED")
	input(filepath.Join(recv, "0003:046D:407F.0006"), "407f", g502Keys, "0", "Logitech G502 LIGHTSPEED Keyboard")
	input(filepath.Join(recv, "0003:046D:4075.0007"), "4075", g502Keys, "0", "Logitech G915 Keyboard")

	got, err := MouseKeys(class)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].USBID != "046d:407f" || got[0].Name != "Logitech G502 LIGHTSPEED Keyboard" {
		t.Errorf("MouseKeys = %+v, want the wireless mouse's keys alone", got)
	}
}
