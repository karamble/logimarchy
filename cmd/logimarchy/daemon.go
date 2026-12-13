package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/karamble/logimarchy/apps"
	"github.com/karamble/logimarchy/daemon"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/hypr"
	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
	"github.com/karamble/logimarchy/store"
	"github.com/karamble/logimarchy/udev"
	"github.com/karamble/logimarchy/xkb"
)

// socketName and lockName live in the config directory, the only place
// besides its own folder the plugin writes.
const (
	socketName = "logimarchy.sock"
	lockName   = "daemon.lock"
)

// scanNodes and openNode reach the hardware. Tests replace them, so running
// the daemon in a test never touches a real device.
var (
	scanNodes = func() ([]hidraw.Node, error) { return hidraw.Scan(hidraw.SysfsClass) }
	openNode  = func(n hidraw.Node) (*hidpp.Device, error) {
		return hidpp.Open(n, hidpp.Options{SoftwareID: hidpp.SoftwareIDDaemon, Allow: daemonAllow})
	}
	openBus = hidpp.OpenBus
)

// daemonAllow is every call the daemon may make to a device.
var daemonAllow = daemon.Allow

// attachSlot is the device in a receiver's slot, under daemonAllow.
func attachSlot(b *hidpp.Bus, slot byte) *hidpp.Device {
	return b.Device(hidpp.Options{Index: slot, SoftwareID: hidpp.SoftwareIDDaemon, Allow: daemonAllow})
}

// desktopLayout is the keyboard layout Hyprland types with now.
func desktopLayout(ctx context.Context) (xkb.Names, error) {
	l, err := hypr.ActiveLayout(ctx)
	return xkb.Names{Layout: l.Layout, Variant: l.Variant, Options: l.Options}, err
}

// runDaemon owns the devices and serves the panel over stdin and stdout,
// and the command line over a unix socket.
//
// The daemon lives exactly as long as its stdin. The shell owns the process
// that runs it, so when the plugin is disabled, the shell restarts, or the
// shell is killed outright, stdin closes and the daemon exits 0. A clean exit
// is also what tells the service not to respawn it.
func runDaemon(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stdio := fs.Bool("stdio", false, "serve the panel over stdin and stdout")
	logLevel := fs.String("log-level", "info", "debug, info, warn or error")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !*stdio {
		fmt.Fprintln(stderr, "logimarchy: the daemon serves over stdin and stdout; pass --stdio")
		return 2
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		fmt.Fprintf(stderr, "logimarchy: unknown log level %q\n", *logLevel)
		return 2
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))

	dirPath, err := store.DefaultDir()
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	lock, err := lockDaemon(filepath.Join(dirPath, lockName), 5*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	defer lock.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	cfg, err := store.Open(dirPath)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	defer cfg.Close()
	d := daemon.New(daemon.Options{
		Version:     version,
		Scan:        scanNodes,
		Open:        openNode,
		OpenBus:     openBus,
		Attach:      attachSlot,
		Grant:       probe.GrantFor,
		LegacyState: func() (*udev.Legacy, []string) { return probe.LegacyState(cfg) },
		Outdated:    func() []udev.Outdated { return udev.FindOutdated(udev.Dir) },
		CanOpen:     func(n hidraw.Node) error { return hidraw.CanOpen(n.Path) },
		Log:         log,
		Store:       cfg,
		Macros:      macro.Real(desktopLayout),
		Focus:       func(ctx context.Context) <-chan apps.Window { return hypr.WatchFocus(ctx, log) },
		Windows:     hypr.Windows,
	})
	runDone := make(chan struct{})
	go func() {
		d.Run(ctx, daemon.WatchHotplug(ctx, log), daemon.WatchResume(ctx, 5*time.Second))
		close(runDone)
	}()

	sockPath := filepath.Join(dirPath, socketName)
	if err := serveSocket(ctx, d, sockPath, log); err != nil {
		// The panel still works without the socket; only the command line
		// loses its way in.
		log.Warn("the command line socket is unavailable", "err", err)
	}

	sess := proto.NewSession(stdout)
	if err := sess.Emit("hello", proto.Hello{Protocol: proto.Version, Version: version, PID: os.Getpid()}); err != nil {
		fmt.Fprintf(stderr, "logimarchy: cannot write to the panel: %v\n", err)
		return 1
	}
	detach := d.Attach(sess)
	log.Info("daemon started", "version", version, "protocol", proto.Version)

	err = sess.Serve(ctx, stdin, d.Dispatch)
	detach()
	cancel()
	<-runDone
	os.Remove(sockPath)
	switch {
	case err == nil:
		log.Info("stdin closed, stopping")
		return 0
	case errors.Is(err, context.Canceled):
		log.Info("signalled, stopping")
		return 0
	default:
		fmt.Fprintf(stderr, "logimarchy: reading from the panel failed: %v\n", err)
		return 1
	}
}

// lockDaemon takes the single-daemon lock, waiting up to wait for one that
// is shutting down, and records this process's id in it. The lock is what
// keeps two daemons from talking to the same devices at once.
func lockDaemon(path string, wait time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(path)
			f.Close()
			pid := strings.TrimSpace(string(b))
			if _, err := strconv.Atoi(pid); err != nil {
				pid = "unknown"
			}
			return nil, fmt.Errorf("another logimarchy daemon (pid %s) already holds the devices", pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := f.Truncate(0); err == nil {
		f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	return f, nil
}

// serveSocket answers the command line on a unix socket in the config
// directory, mode 0600, and only to clients of the same user. The daemon
// holds the lock, so any socket file already there is a leftover.
func serveSocket(ctx context.Context, d *daemon.Daemon, path string, log *slog.Logger) error {
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConn(ctx, d, conn.(*net.UnixConn), log)
		}
	}()
	return nil
}

func serveConn(ctx context.Context, d *daemon.Daemon, conn *net.UnixConn, log *slog.Logger) {
	defer conn.Close()
	uid, err := peerUID(conn)
	if err != nil || uid != os.Getuid() {
		log.Warn("refused a socket client of another user", "uid", uid, "err", err)
		return
	}
	sess := proto.NewSession(deadlineWriter{conn})
	if sess.Emit("hello", proto.Hello{Protocol: proto.Version, Version: version, PID: os.Getpid()}) != nil {
		return
	}
	detach := d.Attach(sess)
	defer detach()
	_ = sess.Serve(ctx, conn, d.Dispatch)
}

func peerUID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return -1, err
	}
	if credErr != nil {
		return -1, credErr
	}
	return int(cred.Uid), nil
}

// deadlineWriter gives every write to a socket client five seconds. A client
// that stops reading has its connection closed rather than holding a
// goroutine forever.
type deadlineWriter struct{ c *net.UnixConn }

func (w deadlineWriter) Write(p []byte) (int, error) {
	w.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	n, err := w.c.Write(p)
	if err != nil {
		w.c.Close()
	}
	return n, err
}
