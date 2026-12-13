// Package hypr asks the running Hyprland what it knows, over its request
// socket. It only reads: nothing here changes the compositor's state.
package hypr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// maxReply bounds what a request may return. A devices list is a few
// kilobytes.
const maxReply = 1 << 20

// Dir is this session's Hyprland runtime directory, where its sockets are.
func Dir() (string, error) {
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if sig == "" {
		return "", errors.New("hypr: HYPRLAND_INSTANCE_SIGNATURE is not set; is Hyprland running?")
	}
	if strings.ContainsAny(sig, "/\x00") || sig == "." || sig == ".." {
		return "", fmt.Errorf("hypr: %q is not an instance signature", sig)
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" || !filepath.IsAbs(run) {
		run = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(run, "hypr", sig), nil
}

// dial connects to one of Hyprland's sockets in this session's runtime
// directory. It is the only place the package opens a connection.
func dial(ctx context.Context, name string) (net.Conn, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", filepath.Join(dir, name))
	if err != nil {
		return nil, fmt.Errorf("hypr: %w", err)
	}
	return c, nil
}

// Request sends one request, such as "j/devices", and returns the reply.
func Request(ctx context.Context, req string) ([]byte, error) {
	c, err := dial(ctx, ".socket.sock")
	if err != nil {
		return nil, err
	}
	defer c.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(2 * time.Second)
	}
	c.SetDeadline(deadline)
	if _, err := io.WriteString(c, req); err != nil {
		return nil, fmt.Errorf("hypr: %w", err)
	}
	b, err := io.ReadAll(io.LimitReader(c, maxReply+1))
	if err != nil {
		return nil, fmt.Errorf("hypr: %w", err)
	}
	if len(b) > maxReply {
		return nil, errors.New("hypr: the reply is too long")
	}
	return b, nil
}

// Keyboard is one keyboard as Hyprland lists it.
type Keyboard struct {
	Name        string `json:"name"`
	Layout      string `json:"layout"`
	Variant     string `json:"variant"`
	Options     string `json:"options"`
	ActiveIndex int    `json:"active_layout_index"`
	Main        bool   `json:"main"`
}

// Layout is the keyboard layout a keyboard types with now.
type Layout struct {
	Layout  string
	Variant string
	// Options are the XKB options, which apply to every layout.
	Options string
}

// ActiveLayout returns the layout the main keyboard types with now. A
// keyboard set up with several layouts, such as "de,us", reports the one
// currently switched to.
func ActiveLayout(ctx context.Context) (Layout, error) {
	b, err := Request(ctx, "j/devices")
	if err != nil {
		return Layout{}, err
	}
	return parseLayout(b)
}

func parseLayout(b []byte) (Layout, error) {
	var devs struct {
		Keyboards []Keyboard `json:"keyboards"`
	}
	if err := json.Unmarshal(b, &devs); err != nil {
		return Layout{}, fmt.Errorf("hypr: the devices list does not parse: %w", err)
	}
	if len(devs.Keyboards) == 0 {
		return Layout{}, errors.New("hypr: no keyboards")
	}
	k := devs.Keyboards[0]
	for _, kb := range devs.Keyboards {
		if kb.Main {
			k = kb
			break
		}
	}
	return Layout{Layout: pick(k.Layout, k.ActiveIndex), Variant: pick(k.Variant, k.ActiveIndex), Options: k.Options}, nil
}

// pick takes entry i of a comma list, or the first when there is no such
// entry, as with a variant given once for several layouts.
func pick(list string, i int) string {
	parts := strings.Split(list, ",")
	if i < 0 || i >= len(parts) {
		i = 0
	}
	return strings.TrimSpace(parts[i])
}

// Window is an application window, named as Hyprland names it.
type Window struct {
	// Class is the application's class, such as firefox or steam_app_730.
	Class string `json:"class"`
	Title string `json:"title"`
}

// maxField bounds a class or title taken from Hyprland.
const maxField = 512

func clip(s string) string {
	if len(s) > maxField {
		return s[:maxField]
	}
	return s
}

// ActiveWindow returns the window that has the focus, or an empty Window
// when none has.
func ActiveWindow(ctx context.Context) (Window, error) {
	b, err := Request(ctx, "j/activewindow")
	if err != nil {
		return Window{}, err
	}
	var w Window
	if err := json.Unmarshal(b, &w); err != nil {
		return Window{}, fmt.Errorf("hypr: the active window does not parse: %w", err)
	}
	return Window{Class: clip(w.Class), Title: clip(w.Title)}, nil
}

// Windows lists the open windows.
func Windows(ctx context.Context) ([]Window, error) {
	b, err := Request(ctx, "j/clients")
	if err != nil {
		return nil, err
	}
	var ws []Window
	if err := json.Unmarshal(b, &ws); err != nil {
		return nil, fmt.Errorf("hypr: the window list does not parse: %w", err)
	}
	out := make([]Window, 0, len(ws))
	for _, w := range ws {
		if w.Class != "" {
			out = append(out, Window{Class: clip(w.Class), Title: clip(w.Title)})
		}
	}
	return out, nil
}

// parseFocus reads one line of Hyprland's event socket. It reports the
// window an activewindow event names, split at the first comma since a
// title may hold commas and a class does not.
func parseFocus(line string) (Window, bool) {
	data, ok := strings.CutPrefix(line, "activewindow>>")
	if !ok {
		return Window{}, false
	}
	class, title, _ := strings.Cut(data, ",")
	return Window{Class: clip(class), Title: clip(title)}, true
}

// WatchFocus sends the focused window whenever it changes, starting with
// the one focused now, until ctx ends. A reader that falls behind gets the
// latest window, not every one in between. When Hyprland's event socket
// goes away it is dialled again, with a growing pause.
func WatchFocus(ctx context.Context, log *slog.Logger) <-chan Window {
	out := make(chan Window, 1)
	send := func(w Window) {
		for {
			select {
			case out <- w:
				return
			case <-ctx.Done():
				return
			default:
				select {
				case <-out:
				default:
				}
			}
		}
	}
	go func() {
		pause := time.Second
		for ctx.Err() == nil {
			c, err := dial(ctx, ".socket2.sock")
			if err == nil {
				pause = time.Second
				if w, err := ActiveWindow(ctx); err == nil {
					send(w)
				}
				stop := context.AfterFunc(ctx, func() { c.Close() })
				sc := bufio.NewScanner(c)
				sc.Buffer(make([]byte, 4096), 64*1024)
				for sc.Scan() {
					if w, ok := parseFocus(sc.Text()); ok {
						send(w)
					}
				}
				stop()
				c.Close()
				if ctx.Err() == nil {
					log.Info("Hyprland's event socket closed; dialling again", "err", sc.Err())
				}
			} else if ctx.Err() == nil {
				log.Debug("Hyprland's event socket is not there", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
			pause = min(2*pause, 30*time.Second)
		}
	}()
	return out
}
