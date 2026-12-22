package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const debounce = 700 * time.Millisecond

// Watch sends one value per debounced burst of pci or usb uevents. The channel
// is closed when ctx is cancelled or the socket fails.
func (c *Collector) Watch(ctx context.Context) (<-chan struct{}, error) {
	if !c.live {
		return nil, errors.New("hotplug is only available on the live system")
	}
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_KOBJECT_UEVENT)
	if err != nil {
		return nil, fmt.Errorf("uevent socket: %w", err)
	}
	// Group 1 carries the kernel's own events.
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: 1}); err != nil {
		return nil, errors.Join(fmt.Errorf("bind uevent socket: %w", err), syscall.Close(fd))
	}
	sock := os.NewFile(uintptr(fd), "uevent")

	events := make(chan struct{}, 1)
	go func() {
		defer close(events)
		buf := make([]byte, 16<<10)
		for {
			n, err := sock.Read(buf)
			switch {
			case errors.Is(err, syscall.ENOBUFS): // events were lost: rescan
			case err != nil:
				return // closed by cancellation, or unusable
			case !relevantEvent(buf[:n]):
				continue
			}
			select {
			case events <- struct{}{}:
			default:
			}
		}
	}()

	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		// A failed close of a read-only socket leaves nothing to recover.
		defer func() { _ = sock.Close() }()
		debounceEvents(ctx, events, out, debounce)
	}()
	return out, nil
}

func relevantEvent(msg []byte) bool {
	for field := range bytes.SplitSeq(msg, []byte{0}) {
		if s := string(field); s == "SUBSYSTEM=pci" || s == "SUBSYSTEM=usb" {
			return true
		}
	}
	return false
}

// debounceEvents forwards one value after the input has been quiet for d.
func debounceEvents(ctx context.Context, in <-chan struct{}, out chan<- struct{}, d time.Duration) {
	var quiet <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-in:
			if !ok {
				return
			}
			quiet = time.After(d)
		case <-quiet:
			quiet = nil
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}
}
