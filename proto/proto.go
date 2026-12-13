// Package proto is the wire between the daemon and whatever drives it.
//
// The panel talks to the daemon over the service process's stdin and stdout,
// and the command line talks to it over a unix socket. Both speak the same
// thing: one JSON object per line. A request carries an id and an op, a reply
// carries the same id, and an event carries a name and a sequence number and
// is sent whenever something changes, without being asked.
//
// Keeping the session independent of the transport is what lets the panel and
// the command line share every op, and lets a test drive the daemon through a
// pipe.
package proto

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Version is the protocol this build speaks. The daemon announces it in its
// hello event, and the panel compares it with its own, so a panel newer or
// older than the binary says "rebuild" instead of misreading replies.
const Version = 2

// MaxLine bounds one line in either direction. A line past it is answered
// with an error and skipped rather than ending the session.
const MaxLine = 1 << 20

// Error kinds a reply can carry. The panel branches on the kind, never on the
// message, which is for people.
const (
	KindInvalid     = "invalid"
	KindUnsupported = "unsupported"
	KindInternal    = "internal"
)

// Request is one line from the client.
type Request struct {
	ID   int64           `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Error is the failure half of a reply. A handler returns one to choose the
// kind; any other error is reported as internal.
type Error struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Kind + ": " + e.Message }

// Reply answers exactly one request.
type Reply struct {
	ID     int64  `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  *Error `json:"error,omitempty"`
}

// Event is sent unprompted. Seq rises by one per event within a session, so a
// client can tell it missed one.
type Event struct {
	Ev   string `json:"ev"`
	Seq  uint64 `json:"seq"`
	Data any    `json:"data,omitempty"`
}

// Hello is the first event of every session.
type Hello struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	PID      int    `json:"pid"`
}

// Handler answers one request. It runs on its own goroutine, so a slow op
// does not hold up the ones behind it; replies are matched by id.
type Handler func(ctx context.Context, op string, args json.RawMessage) (any, error)

// Session writes replies and events to one client. Writes are serialised, so
// a reply and an event never interleave inside a line.
type Session struct {
	mu  sync.Mutex
	w   io.Writer
	seq uint64
}

// NewSession returns a session that writes to w.
func NewSession(w io.Writer) *Session {
	return &Session{w: w}
}

// Emit sends an event.
func (s *Session) Emit(name string, data any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	return s.writeLocked(Event{Ev: name, Seq: s.seq, Data: data})
}

func (s *Session) reply(r Reply) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeLocked(r)
}

func (s *Session) writeLocked(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) >= MaxLine {
		return fmt.Errorf("proto: line of %d bytes exceeds the limit", len(b))
	}
	b = append(b, '\n')
	_, err = s.w.Write(b)
	return err
}

type line struct {
	data    []byte
	tooLong bool
	err     error
}

// Serve reads requests from r until it is closed, answering each through h.
//
// End of input is the normal way a session ends: the panel's process going
// away closes the daemon's stdin, and that is what stops the daemon, so a
// killed shell cannot leave one behind. Serve then waits for the handlers
// already running and returns nil. A cancelled ctx returns ctx.Err() at once.
func (s *Session) Serve(ctx context.Context, r io.Reader, h Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	lines := make(chan line)
	go func() {
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			data, tooLong, err := readLine(br, MaxLine)
			select {
			case lines <- line{data: data, tooLong: tooLong, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case l := <-lines:
			if l.err != nil {
				if errors.Is(l.err, io.EOF) {
					return nil
				}
				return l.err
			}
			if l.tooLong {
				_ = s.reply(Reply{Error: &Error{Kind: KindInvalid, Message: "request line too long"}})
				continue
			}
			if len(l.data) == 0 {
				continue
			}
			var req Request
			if err := json.Unmarshal(l.data, &req); err != nil {
				_ = s.reply(Reply{Error: &Error{Kind: KindInvalid, Message: "request is not JSON"}})
				continue
			}
			if req.Op == "" {
				_ = s.reply(Reply{ID: req.ID, Error: &Error{Kind: KindInvalid, Message: "request has no op"}})
				continue
			}
			wg.Go(func() {
				result, err := h(ctx, req.Op, req.Args)
				_ = s.reply(toReply(req.ID, result, err))
			})
		}
	}
}

func toReply(id int64, result any, err error) Reply {
	if err == nil {
		return Reply{ID: id, OK: true, Result: result}
	}
	if perr, ok := errors.AsType[*Error](err); ok {
		return Reply{ID: id, Error: perr}
	}
	return Reply{ID: id, Error: &Error{Kind: KindInternal, Message: err.Error()}}
}

// readLine returns the next line without its terminator. A line longer than
// max is consumed in full and reported as too long, so one oversized request
// costs that request and nothing else.
func readLine(br *bufio.Reader, max int) ([]byte, bool, error) {
	var buf []byte
	tooLong := false
	for {
		frag, isPrefix, err := br.ReadLine()
		if err != nil {
			return nil, false, err
		}
		if !tooLong {
			if len(buf)+len(frag) > max {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if !isPrefix {
			return buf, tooLong, nil
		}
	}
}
