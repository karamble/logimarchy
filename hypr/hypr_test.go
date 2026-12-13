package hypr

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseLayout(t *testing.T) {
	for _, tc := range []struct {
		name, json, layout, variant string
	}{
		{"main keyboard wins", `{"keyboards":[{"name":"a","layout":"us","main":false},{"name":"b","layout":"de","variant":"","options":"lv3:ralt_switch","main":true}]}`, "de", ""},
		{"first without a main", `{"keyboards":[{"name":"a","layout":"fr","variant":"azerty"}]}`, "fr", "azerty"},
		{"the active one of several", `{"keyboards":[{"layout":"de,us","variant":"nodeadkeys,","active_layout_index":1,"main":true}]}`, "us", ""},
		{"an index past the list", `{"keyboards":[{"layout":"de","variant":"","active_layout_index":3,"main":true}]}`, "de", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseLayout([]byte(tc.json))
			if err != nil {
				t.Fatal(err)
			}
			if got.Layout != tc.layout || got.Variant != tc.variant {
				t.Errorf("got %q %q, want %q %q", got.Layout, got.Variant, tc.layout, tc.variant)
			}
		})
	}
	if got, _ := parseLayout([]byte(`{"keyboards":[{"layout":"de","options":"lv3:ralt_switch,compose:caps","main":true}]}`)); got.Options != "lv3:ralt_switch,compose:caps" {
		t.Errorf("options %q", got.Options)
	}
	if _, err := parseLayout([]byte(`{"keyboards":[]}`)); err == nil {
		t.Error("no keyboards should be an error")
	}
	if _, err := parseLayout([]byte(`<`)); err == nil {
		t.Error("broken JSON should be an error")
	}
}

func TestDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "abc_123")
	if d, err := Dir(); err != nil || d != "/run/user/1000/hypr/abc_123" {
		t.Errorf("Dir = %q, %v", d, err)
	}
	for _, bad := range []string{"", "..", "a/b"} {
		t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", bad)
		if _, err := Dir(); err == nil {
			t.Errorf("Dir accepted the signature %q", bad)
		}
	}
}

// A fake Hyprland answering one request on a socket in a temporary runtime
// directory.
func TestActiveLayout(t *testing.T) {
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "sig")
	dir := filepath.Join(run, "hypr", "sig")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, ".socket.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	asked := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 64)
		n, _ := c.Read(buf)
		asked <- string(buf[:n])
		c.Write([]byte(`{"keyboards":[{"layout":"de","variant":"","main":true}]}`))
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	got, err := ActiveLayout(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Layout != "de" || got.Variant != "" {
		t.Errorf("ActiveLayout = %+v", got)
	}
	if req := <-asked; req != "j/devices" {
		t.Errorf("the request was %q", req)
	}
}

func TestParseFocus(t *testing.T) {
	for line, want := range map[string]Window{
		"activewindow>>firefox,Mozilla Firefox":  {Class: "firefox", Title: "Mozilla Firefox"},
		"activewindow>>foot,a, b, and c":         {Class: "foot", Title: "a, b, and c"},
		"activewindow>>,":                        {},
		"activewindow>>steam_app_730,Counter-St": {Class: "steam_app_730", Title: "Counter-St"},
	} {
		got, ok := parseFocus(line)
		if !ok || got != want {
			t.Errorf("parseFocus(%q) = %+v %v, want %+v", line, got, ok, want)
		}
	}
	for _, line := range []string{"activewindowv2>>56452ccbefb0", "workspace>>2", ""} {
		if _, ok := parseFocus(line); ok {
			t.Errorf("parseFocus(%q) took a line that is not a focus change", line)
		}
	}
}

// fakeHyprland serves both sockets in a temporary runtime directory: the
// request socket answers every request with reply, and the event socket
// takes lines from events.
func fakeHyprland(t *testing.T, reply string, events <-chan string) {
	t.Helper()
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "sig")
	dir := filepath.Join(run, "hypr", "sig")
	os.MkdirAll(dir, 0o700)
	req, err := net.Listen("unix", filepath.Join(dir, ".socket.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := net.Listen("unix", filepath.Join(dir, ".socket2.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { req.Close(); ev.Close() })
	go func() {
		for {
			c, err := req.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 64)
			c.Read(buf)
			c.Write([]byte(reply))
			c.Close()
		}
	}()
	go func() {
		c, err := ev.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		for line := range events {
			c.Write([]byte(line + "\n"))
		}
	}()
}

func TestWatchFocus(t *testing.T) {
	events := make(chan string, 4)
	fakeHyprland(t, `{"class":"foot","title":"shell"}`, events)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := WatchFocus(ctx, slog.New(slog.DiscardHandler))
	next := func() Window {
		t.Helper()
		select {
		case w := <-ch:
			return w
		case <-time.After(2 * time.Second):
			t.Fatal("no focus change")
			return Window{}
		}
	}
	if w := next(); w.Class != "foot" {
		t.Errorf("the first window is %+v, want the one focused at the start", w)
	}
	events <- "workspace>>2"
	events <- "activewindow>>firefox,Mozilla Firefox"
	if w := next(); w != (Window{Class: "firefox", Title: "Mozilla Firefox"}) {
		t.Errorf("got %+v", w)
	}
	close(events)
}

func TestWindows(t *testing.T) {
	fakeHyprland(t, `[{"class":"firefox","title":"a"},{"class":"","title":"popup"},{"class":"foot","title":"b"}]`, make(chan string))
	ws, err := Windows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 2 || ws[0].Class != "firefox" || ws[1].Class != "foot" {
		t.Errorf("Windows = %+v", ws)
	}
}
