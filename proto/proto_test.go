package proto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer lets the test read what the session wrote while handlers may
// still be writing from their own goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(b.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("the session wrote a line that is not JSON: %q", sc.Text())
		}
		out = append(out, m)
	}
	return out
}

func echo(ctx context.Context, op string, args json.RawMessage) (any, error) {
	switch op {
	case "ping":
		return map[string]bool{"pong": true}, nil
	case "fail":
		return nil, &Error{Kind: "busy", Message: "try later"}
	case "boom":
		return nil, errors.New("plain error")
	}
	return nil, &Error{Kind: KindUnsupported, Message: op}
}

func byID(t *testing.T, lines []map[string]any, id float64) map[string]any {
	t.Helper()
	for _, l := range lines {
		if l["id"] == id {
			return l
		}
	}
	t.Fatalf("no reply with id %v in %v", id, lines)
	return nil
}

func TestServeAnswersEachRequestByID(t *testing.T) {
	out := &lockedBuffer{}
	s := NewSession(out)
	in := strings.NewReader(`{"id":1,"op":"ping"}` + "\n" +
		`{"id":2,"op":"fail"}` + "\n" +
		`{"id":3,"op":"boom"}` + "\n" +
		`{"id":4,"op":"nope"}` + "\n")
	if err := s.Serve(context.Background(), in, echo); err != nil {
		t.Fatalf("Serve at end of input = %v, want nil", err)
	}
	lines := out.lines(t)
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4: %v", len(lines), lines)
	}
	if r := byID(t, lines, 1); r["ok"] != true {
		t.Errorf("ping: %v", r)
	}
	// A handler's own kind survives, so the panel can branch on "busy".
	if r := byID(t, lines, 2); r["error"].(map[string]any)["kind"] != "busy" {
		t.Errorf("fail: %v", r)
	}
	// Any other error is internal, never dropped.
	if r := byID(t, lines, 3); r["error"].(map[string]any)["kind"] != KindInternal {
		t.Errorf("boom: %v", r)
	}
	if r := byID(t, lines, 4); r["error"].(map[string]any)["kind"] != KindUnsupported {
		t.Errorf("nope: %v", r)
	}
}

// A request the session cannot read costs that request, not the session:
// the line after it must still be answered.
func TestServeSurvivesBadLines(t *testing.T) {
	out := &lockedBuffer{}
	s := NewSession(out)
	huge := `{"id":9,"op":"ping","args":"` + strings.Repeat("x", MaxLine) + `"}`
	in := strings.NewReader("not json\n" +
		`{"id":5}` + "\n" +
		huge + "\n" +
		"\n" +
		`{"id":6,"op":"ping"}` + "\n")
	if err := s.Serve(context.Background(), in, echo); err != nil {
		t.Fatal(err)
	}
	lines := out.lines(t)
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4 (three errors and one reply): %v", len(lines), lines)
	}
	if r := byID(t, lines, 6); r["ok"] != true {
		t.Errorf("the request after the bad lines was not answered: %v", r)
	}
	if r := byID(t, lines, 5); r["error"].(map[string]any)["kind"] != KindInvalid {
		t.Errorf("a request without an op: %v", r)
	}
}

// The last request may arrive without a newline when the client closes right
// after writing it.
func TestServeAnswersAnUnterminatedLastLine(t *testing.T) {
	out := &lockedBuffer{}
	if err := NewSession(out).Serve(context.Background(), strings.NewReader(`{"id":7,"op":"ping"}`), echo); err != nil {
		t.Fatal(err)
	}
	if r := byID(t, out.lines(t), 7); r["ok"] != true {
		t.Errorf("got %v", r)
	}
}

// Cancelling stops the session even while the client is silent, which is how
// SIGTERM reaches a daemon whose stdin is still open.
func TestServeReturnsWhenCancelled(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- NewSession(io.Discard).Serve(ctx, pr, echo) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Serve = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

// Events from many goroutines never tear a line, and their sequence numbers
// are each used once.
func TestEmitIsSerialised(t *testing.T) {
	out := &lockedBuffer{}
	s := NewSession(out)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			_ = s.Emit("tick", map[string]string{"pad": strings.Repeat("y", 4096)})
		})
	}
	wg.Wait()
	seen := map[float64]bool{}
	for _, l := range out.lines(t) {
		seq := l["seq"].(float64)
		if seen[seq] {
			t.Fatalf("sequence %v used twice", seq)
		}
		seen[seq] = true
	}
	if len(seen) != 50 {
		t.Errorf("got %d events, want 50", len(seen))
	}
}
