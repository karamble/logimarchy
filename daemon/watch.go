package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// udevGroup is the netlink multicast group udev rebroadcasts events on, after
// its rules have run. Listening there rather than to the kernel's own group
// means a node reported as added already carries the permissions the rules
// gave it.
const udevGroup = 2

// WatchHotplug signals on the returned channel whenever udev reports a
// hidraw device added or removed, until ctx ends. If the netlink socket
// cannot be opened it returns nil and the daemon relies on polling.
func WatchHotplug(ctx context.Context, log *slog.Logger) <-chan struct{} {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_KOBJECT_UEVENT)
	if err != nil {
		log.Warn("hotplug events unavailable, polling instead", "err", err)
		return nil
	}
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: udevGroup}); err != nil {
		syscall.Close(fd)
		log.Warn("hotplug events unavailable, polling instead", "err", err)
		return nil
	}
	out := make(chan struct{}, 1)
	go func() {
		<-ctx.Done()
		syscall.Close(fd)
	}()
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, _, err := syscall.Recvfrom(fd, buf, 0)
			if err == syscall.EINTR {
				continue
			}
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("hotplug events stopped, polling instead", "err", err)
				}
				return
			}
			if isHidrawEvent(buf[:n]) {
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

// isHidrawEvent reports whether a uevent message concerns a hidraw device
// being added or removed. Both the kernel's and udev's formats carry the
// properties as NUL-separated KEY=VALUE strings.
func isHidrawEvent(msg []byte) bool {
	if !bytes.Contains(msg, []byte("SUBSYSTEM=hidraw\x00")) && !bytes.HasSuffix(msg, []byte("SUBSYSTEM=hidraw")) {
		return false
	}
	return bytes.Contains(msg, []byte("ACTION=add")) || bytes.Contains(msg, []byte("ACTION=remove"))
}

// WatchResume signals on the returned channel when the machine comes back
// from suspend, until ctx ends.
//
// Go's monotonic clock stops while the machine sleeps and the boot clock in
// /proc/uptime does not, so the gap between them grows by however long the
// machine was asleep. A jump of more than a few seconds is a resume.
func WatchResume(ctx context.Context, every time.Duration) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		start := time.Now()
		base, ok := uptime()
		if !ok {
			return
		}
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				up, ok := uptime()
				if !ok {
					continue
				}
				gap := (up - base) - time.Since(start)
				if gap > 3*time.Second {
					select {
					case out <- struct{}{}:
					default:
					}
					start, base = time.Now(), up
				}
			}
		}
	}()
	return out
}

func uptime() (time.Duration, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	field, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	secs, err := strconv.ParseFloat(field, 64)
	if err != nil {
		return 0, false
	}
	return time.Duration(secs * float64(time.Second)), true
}
