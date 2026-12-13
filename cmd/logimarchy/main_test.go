package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/proto"
)

// isolate points the config directory at a temporary one and hides every
// device, so a test daemon neither competes with the real one for its lock
// nor talks to real hardware.
func isolate(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	saved := scanNodes
	scanNodes = func() ([]hidraw.Node, error) { return nil, nil }
	t.Cleanup(func() { scanNodes = saved })
	return filepath.Join(cfg, "logimarchy")
}

// The daemon's whole contract with the service in one exchange: hello first,
// a reply per request, and exit 0 when stdin closes so the service does not
// respawn it. It leaves no socket behind.
func TestDaemonGreetsAnswersAndStopsAtEOF(t *testing.T) {
	dir := isolate(t)
	var out, errb bytes.Buffer
	in := strings.NewReader(`{"id":1,"op":"ping"}` + "\n" + `{"id":2,"op":"nope"}` + "\n")
	if code := run([]string{"daemon", "--stdio"}, in, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}

	var lines []map[string]any
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("not JSON: %q", sc.Text())
		}
		lines = append(lines, m)
	}
	if len(lines) == 0 || lines[0]["ev"] != "hello" {
		t.Fatalf("first line is %v, want the hello event", lines)
	}
	if p := lines[0]["data"].(map[string]any)["protocol"]; p != float64(proto.Version) {
		t.Errorf("hello protocol = %v", p)
	}
	replies := map[float64]map[string]any{}
	for _, l := range lines[1:] {
		if id, ok := l["id"].(float64); ok {
			replies[id] = l
		}
	}
	if replies[1]["ok"] != true {
		t.Errorf("ping: %v", replies[1])
	}
	if e, _ := replies[2]["error"].(map[string]any); e["kind"] != "unsupported" {
		t.Errorf("unknown op: %v", replies[2])
	}
	if _, err := os.Stat(filepath.Join(dir, socketName)); !os.IsNotExist(err) {
		t.Errorf("the socket was left behind: %v", err)
	}
}

// A second daemon must not start while one holds the lock, and must say
// which process holds it.
func TestSecondDaemonIsRefused(t *testing.T) {
	dir := isolate(t)
	os.MkdirAll(dir, 0o700)
	held, err := lockDaemon(filepath.Join(dir, lockName), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	_, err = lockDaemon(filepath.Join(dir, lockName), 0)
	if err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Fatalf("got %v", err)
	}
}

func TestDaemonRefusesWithoutStdio(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"daemon"}, strings.NewReader(""), &out, &errb); code == 0 {
		t.Fatal("the daemon started without --stdio")
	}
}

func TestUnknownCommand(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"frobnicate"}, nil, &out, &errb); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "frobnicate") {
		t.Errorf("stderr %q does not name the command", errb.String())
	}
}

// Every verb the usage names is one run knows, and asking a verb that needs
// the daemon while none runs says so rather than failing some other way.
func TestUsageVerbsAreDispatched(t *testing.T) {
	isolate(t)
	verb := regexp.MustCompile(`^  ([a-z]+)`)
	seen := 0
	for _, line := range strings.Split(usage, "\n") {
		m := verb.FindStringSubmatch(line)
		if m == nil || m[1] == "daemon" {
			continue
		}
		seen++
		var out, errb bytes.Buffer
		run([]string{m[1]}, strings.NewReader(""), &out, &errb)
		if strings.Contains(errb.String(), "unknown command") {
			t.Errorf("the usage names %q, which run does not know", m[1])
		}
	}
	if seen < 15 {
		t.Errorf("found %d verbs in the usage; the pattern has drifted", seen)
	}
	for _, args := range [][]string{{"profile", "2"}, {"dpi", "3"}, {"light", "theme"}, {"apps", "list"}, {"bar", "icon"}, {"macro", "list"}} {
		var out, errb bytes.Buffer
		if code := run(args, strings.NewReader(""), &out, &errb); code != 1 || !strings.Contains(errb.String(), "needs the daemon") {
			t.Errorf("%v with no daemon: exit %d, %q", args, code, errb.String())
		}
	}
	for _, args := range [][]string{{"profile", "x"}, {"dpi", "0"}, {"apps", "maybe"}, {"bar", "big"}, {"light"}} {
		var out, errb bytes.Buffer
		if code := run(args, strings.NewReader(""), &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2 for a usage error", args, code)
		}
	}
}
