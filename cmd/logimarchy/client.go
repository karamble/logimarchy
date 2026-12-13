package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
	"github.com/karamble/logimarchy/store"
)

// errNoDaemon means nothing answers on the socket.
var errNoDaemon = errors.New("the daemon is not running")

// dialDaemon connects to the running daemon's socket. This is the only place
// the binary opens a connection, and it is a unix socket in the user's own
// config directory.
func dialDaemon() (*net.UnixConn, error) {
	dir, err := store.DefaultDir()
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", filepath.Join(dir, socketName), 2*time.Second)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil, errNoDaemon
		}
		return nil, err
	}
	return conn.(*net.UnixConn), nil
}

// ask sends one request to the daemon and returns its result, skipping the
// events the daemon sends every session.
func ask(op string, args any, timeout time.Duration) (json.RawMessage, error) {
	conn, err := dialDaemon()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))
	req, err := json.Marshal(map[string]any{"id": 1, "op": op, "args": args})
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), proto.MaxLine)
	for sc.Scan() {
		var r struct {
			ID     int64           `json:"id"`
			Ev     string          `json:"ev"`
			OK     bool            `json:"ok"`
			Result json.RawMessage `json:"result"`
			Error  *proto.Error    `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.Ev != "" || r.ID != 1 {
			continue
		}
		if !r.OK {
			if r.Error != nil {
				return nil, r.Error
			}
			return nil, errors.New("the daemon refused without saying why")
		}
		return r.Result, nil
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("the daemon closed the connection without answering")
}

// runStatus prints the daemon's state. With no daemon running it probes the
// devices itself, which takes longer and says so.
func runStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	res, err := ask("status", nil, 10*time.Second)
	if err == nil {
		var v any
		if json.Unmarshal(res, &v) != nil {
			fmt.Fprintln(stderr, "logimarchy: the daemon's answer is not JSON")
			return 1
		}
		return printJSON(stdout, stderr, map[string]any{"daemon": true, "status": v})
	}
	if !errors.Is(err, errNoDaemon) {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	// Direct: the same probe the daemon runs, once.
	mem := openMemory()
	if mem != nil {
		defer mem.Close()
	}
	access, err := probe.ScanAccess(mem)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	nodes, err := hidraw.Scan(hidraw.SysfsClass)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	devices := []probe.Device{}
	openAll(nodes, func(n hidraw.Node, dev *hidpp.Device) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		devices = append(devices, probe.Run(ctx, dev, n, false))
	}, func(n hidraw.Node, err error) {
		p := probe.Device{Node: n}
		p.Fail("open", err)
		devices = append(devices, p)
	})
	return printJSON(stdout, stderr, map[string]any{"daemon": false, "access": access, "devices": devices})
}

// runWatch prints every event the daemon sends, one JSON object per line,
// until interrupted.
func runWatch(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	conn, err := dialDaemon()
	if err != nil {
		if errors.Is(err, errNoDaemon) {
			fmt.Fprintln(stderr, "logimarchy: watch needs the daemon, which runs while the plugin is enabled")
		} else {
			fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		}
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), proto.MaxLine)
	for sc.Scan() {
		fmt.Fprintln(stdout, sc.Text())
	}
	if ctx.Err() != nil {
		return 0
	}
	fmt.Fprintln(stderr, "logimarchy: the daemon went away")
	return 1
}

// pickMouse returns device, or the key of the first mouse with onboard
// profiles the daemon reports.
func pickMouse(device string) (string, error) {
	if device != "" {
		return device, nil
	}
	res, err := ask("status", nil, 10*time.Second)
	if err != nil {
		return "", err
	}
	var st struct {
		Devices []struct {
			Key     string          `json:"key"`
			Onboard json.RawMessage `json:"onboard"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(res, &st); err != nil {
		return "", err
	}
	for _, d := range st.Devices {
		if len(d.Onboard) > 0 && string(d.Onboard) != "null" {
			return d.Key, nil
		}
	}
	return "", errors.New("no mouse with onboard profiles is connected")
}

// askAndPrint sends op to the daemon for the mouse and prints the result.
func askAndPrint(op string, args map[string]any, device string, timeout time.Duration, stdout, stderr io.Writer) int {
	key, err := pickMouse(device)
	if err != nil {
		if errors.Is(err, errNoDaemon) {
			fmt.Fprintln(stderr, "logimarchy: this needs the daemon, which runs while the plugin is enabled")
		} else {
			fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		}
		return 1
	}
	args["device"] = key
	res, err := ask(op, args, timeout)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	var v any
	if json.Unmarshal(res, &v) != nil {
		fmt.Fprintln(stderr, "logimarchy: the daemon's answer is not JSON")
		return 1
	}
	return printJSON(stdout, stderr, v)
}

// runCheck reads the mouse's memory and says whether it can be edited
// safely. It writes nothing.
func runCheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	return askAndPrint("check", map[string]any{}, *device, 40*time.Second, stdout, stderr)
}

// runSelfTest backs up, writes a spare profile, reads it back, finds what
// makes the firmware load a rewritten profile, and puts every byte back.
func runSelfTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("selftest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	return askAndPrint("mouse.selftest", map[string]any{}, *device, 4*time.Minute, stdout, stderr)
}

// runEdit edits one profile in the mouse's memory, after a check and a
// backup, verifying every write.
func runEdit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	profile := fs.Int("profile", 1, "the profile to edit, counted from 1")
	dpi := fs.String("dpi", "", "the DPI steps in order, such as 800,1600,3200")
	def := fs.Int("default", 0, "the step the profile starts on, counted from 1")
	shift := fs.Int("shift", 0, "the step the DPI shift button holds, counted from 1")
	rate := fs.Int("rate", 0, "the report interval in ms: 1 is 1000 Hz")
	only := fs.Bool("only", false, "switch every other profile off")
	activate := fs.Bool("activate", false, "make this profile the active one")
	accept := fs.Bool("accept", false, "write even though this layout is not verified on hardware yet")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	a := map[string]any{"profile": *profile, "only": *only, "activate": *activate, "accept": *accept}
	if *dpi != "" {
		var steps []int
		for _, f := range strings.Split(*dpi, ",") {
			v, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil {
				fmt.Fprintf(stderr, "logimarchy: %q is not a DPI\n", f)
				return 2
			}
			steps = append(steps, v)
		}
		a["dpi"] = steps
	}
	// Steps are counted from 1 here, as dpi STEP counts them; the daemon
	// counts from 0.
	if *def < 0 || *shift < 0 {
		fmt.Fprintln(stderr, "logimarchy: steps are counted from 1")
		return 2
	}
	if *def > 0 {
		a["defaultIndex"] = *def - 1
	}
	if *shift > 0 {
		a["shiftIndex"] = *shift - 1
	}
	if *rate > 0 {
		a["rateMs"] = *rate
	}
	return askAndPrint("mouse.profile.edit", a, *device, 3*time.Minute, stdout, stderr)
}
