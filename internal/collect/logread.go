package collect

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// record is one kernel message with what is known about its origin.
type record struct {
	entry  model.LogEntry
	device string // kernel device hint such as "+pci:0000:00:1f.3" or "+usb:1-10"
}

type kernelLog struct {
	state   model.LogState
	records []record
	// startsAt is the uptime of the oldest message, when the source knows it.
	startsAt time.Duration
}

const (
	sourceKmsg    = "/dev/kmsg"
	sourceJournal = "journalctl -k"
	sourceFile    = "/var/log/kern.log"
)

var errNoMessages = errors.New("no kernel messages")

// readLiveLog tries each source in turn.
func readLiveLog(ctx context.Context, r rootFS) kernelLog {
	var failures []string
	sources := []struct {
		name string
		read func() (kernelLog, error)
	}{
		{sourceKmsg, readKmsg},
		{sourceJournal, func() (kernelLog, error) { return readJournal(ctx) }},
		{sourceFile, func() (kernelLog, error) { return readLogFile(r, bootTime(r)) }},
	}
	for _, s := range sources {
		log, err := s.read()
		if err == nil {
			log.state = model.LogState{Source: s.name, Readable: true}
			return log
		}
		failures = append(failures, s.name+": "+err.Error())
	}
	return unreadable(failures...)
}

func unreadable(failures ...string) kernelLog {
	return kernelLog{state: model.LogState{Problem: model.Clean(
		"The kernel log could not be read (" + strings.Join(failures, "; ") +
			"). Run with sudo, or add your user to the adm group.")}}
}

// readKmsg drains the kernel ring buffer. It uses raw non-blocking reads
// because each read returns one record and EAGAIN marks the end.
func readKmsg() (log kernelLog, retErr error) {
	fd, err := syscall.Open(sourceKmsg, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return log, err
	}
	defer func() {
		if cerr := syscall.Close(fd); retErr == nil {
			retErr = cerr
		}
	}()
	buf := make([]byte, 16<<10)
	first := true
	for range 1 << 20 {
		n, err := syscall.Read(fd, buf)
		switch {
		case errors.Is(err, syscall.EPIPE), errors.Is(err, syscall.EINTR):
			continue // records were overwritten while reading
		case errors.Is(err, syscall.EAGAIN):
			n = 0
		case err != nil:
			return log, err
		}
		if n <= 0 {
			break
		}
		rec, uptime, ok := parseKmsg(string(buf[:n]))
		if first {
			log.startsAt, first = uptime, false
		}
		if ok {
			log.records = append(log.records, rec)
		}
	}
	if len(log.records) == 0 {
		return log, errNoMessages
	}
	return log, nil
}

// parseKmsg parses "prio,seq,usec,flags;message\n KEY=value\n". ok is false for
// messages written by user space.
func parseKmsg(s string) (rec record, uptime time.Duration, ok bool) {
	head, body, found := strings.Cut(s, ";")
	f := strings.Split(head, ",")
	if !found || len(f) < 3 {
		return rec, 0, false
	}
	prio, err1 := strconv.Atoi(f[0])
	usec, err2 := strconv.ParseInt(f[2], 10, 64)
	if err1 != nil || err2 != nil {
		return rec, 0, false
	}
	uptime = time.Duration(usec) * time.Microsecond
	lines := strings.Split(body, "\n")
	rec.entry = model.LogEntry{
		Time:    fmt.Sprintf("[%12.6f]", uptime.Seconds()),
		Level:   prio & 7,
		Message: model.Clean(lines[0]),
	}
	for _, l := range lines[1:] {
		if v, found := strings.CutPrefix(l, " DEVICE="); found {
			rec.device = v
		}
	}
	return rec, uptime, prio>>3 == 0
}

func readJournal(ctx context.Context) (log kernelLog, retErr error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", "-k", "-b", "--no-pager", "-q", "-o", "json")
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return log, err
	}
	if err := cmd.Start(); err != nil {
		return log, err
	}
	log, parseErr := parseJournal(stdout)
	if parseErr != nil {
		cancel() // unblock Wait
	}
	waitErr := cmd.Wait()
	switch {
	case parseErr != nil:
		return log, parseErr
	case waitErr != nil:
		return log, waitErr
	case len(log.records) == 0:
		return log, fmt.Errorf("%w (insufficient permission?)", errNoMessages)
	}
	return log, nil
}

func parseJournal(r io.Reader) (kernelLog, error) {
	var log kernelLog
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	first := true
	for sc.Scan() {
		var e struct {
			Message  any    `json:"MESSAGE"`
			Priority string `json:"PRIORITY"`
			Facility string `json:"SYSLOG_FACILITY"`
			Realtime string `json:"__REALTIME_TIMESTAMP"`
			Mono     string `json:"__MONOTONIC_TIMESTAMP"`
			Device   string `json:"_KERNEL_DEVICE"`
		}
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return log, fmt.Errorf("parse journal: %w", err)
		}
		if first {
			if usec, err := strconv.ParseInt(e.Mono, 10, 64); err == nil {
				log.startsAt, first = time.Duration(usec)*time.Microsecond, false
			}
		}
		// Messages that are not valid UTF-8 arrive as byte arrays; skip them.
		msg, isText := e.Message.(string)
		if !isText || e.Facility != "" && e.Facility != "0" {
			continue
		}
		rec := record{device: e.Device, entry: model.LogEntry{Level: -1, Message: model.Clean(msg)}}
		if p, err := strconv.Atoi(e.Priority); err == nil {
			rec.entry.Level = p
		}
		if usec, err := strconv.ParseInt(e.Realtime, 10, 64); err == nil {
			rec.entry.Time = time.UnixMicro(usec).Format("Jan 02 15:04:05")
		}
		log.records = append(log.records, rec)
	}
	if err := sc.Err(); err != nil {
		return log, fmt.Errorf("read journal: %w", err)
	}
	return log, nil
}

var (
	syslogLine = regexp.MustCompile(`^(\d{4}-\d\d-\d\dT\S+|[A-Z][a-z]{2} [ \d]\d \d\d:\d\d:\d\d) \S+ kernel: (.*)$`)
	uptimeTag  = regexp.MustCompile(`^\[ *(\d+\.\d+)\] ?(.*)$`)
)

// bootTime returns the boot time from proc/stat, or zero if unknown.
func bootTime(r rootFS) time.Time {
	data, err := r.ReadFile("proc/stat")
	if err != nil {
		return time.Time{}
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}

// readLogFile reads kern.log, keeping only the current boot: lines from the
// last boot banner on, or newer than boot when there is no banner.
func readLogFile(r rootFS, boot time.Time) (kernelLog, error) {
	var log kernelLog
	data, err := r.ReadFile("var/log/kern.log")
	if err != nil {
		return log, err
	}
	var lines []string
	banner := false
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\n")
		m := syslogLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if strings.Contains(m[2], "Linux version ") {
			lines, banner = lines[:0], true
		}
		lines = append(lines, line)
	}
	for _, line := range lines {
		m := syslogLine.FindStringSubmatch(line)
		stamp, msg := m[1], m[2]
		if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil && !banner && !boot.IsZero() && t.Before(boot) {
			continue
		}
		if u := uptimeTag.FindStringSubmatch(msg); u != nil {
			msg = u[2]
		}
		log.records = append(log.records, record{entry: model.LogEntry{Time: model.Clean(stamp), Level: -1, Message: model.Clean(msg)}})
	}
	if len(log.records) == 0 {
		return log, errNoMessages
	}
	return log, nil
}
