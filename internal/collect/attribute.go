package collect

import (
	"regexp"
	"strings"

	"github.com/vpoluyaktov/pci-explorer/internal/diagnose"
	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// maxDeviceLog bounds the lines kept per device and for port errors.
const maxDeviceLog = 100

// All prefixes are anchored and end in a delimiter, so 1-1 never matches 1-10
// or 1-1.2.
var (
	pciPrefix = regexp.MustCompile(`^(?:[A-Za-z][\w.\-]* )?([0-9a-f]{4,}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7])[: ]`)
	// "usb usb1-port4:" and "usb 1-1-port2:" describe a port, not the hub.
	usbPortPrefix = regexp.MustCompile(`^usb (?:usb(\d+)|(\d+-\d+(?:\.\d+)*))-port(\d+): `)
	hubPort       = regexp.MustCompile(`^hub (\d+)-(\d+(?:\.\d+)*):\d+\.\d+: .*\bport (\d+)\b`)
	usbPrefix     = regexp.MustCompile(`^[A-Za-z][\w\-]* (usb\d+|\d+-\d+(?:\.\d+)*)(:\d+\.\d+)?: `)
	handlePrefix  = regexp.MustCompile(`^(?:NETDEV WATCHDOG: |Bluetooth: |nvme |ieee80211 )?([A-Za-z][\w.\-]*?)(?:: | \()`)
	driverPrefix  = regexp.MustCompile(`^([A-Za-z][\w\-]*): `)

	enumerated = regexp.MustCompile(`^usb \S+: New USB device found\b`)
	disconnect = regexp.MustCompile(`^usb \S+: USB disconnect\b`)
)

func portAddress(bus, hub, port string) string {
	if hub == "" || hub == "0" {
		return bus + "-" + port
	}
	return bus + "-" + hub + "." + port
}

// usbSubject returns the address a USB message is about, and whether the line
// describes the port rather than a configured device.
func usbSubject(msg string) (addr string, port bool) {
	if m := usbPortPrefix.FindStringSubmatch(msg); m != nil {
		if m[1] != "" {
			return m[1] + "-" + m[3], true
		}
		return m[2] + "." + m[3], true
	}
	if m := hubPort.FindStringSubmatch(msg); m != nil {
		return portAddress(m[1], m[2], m[3]), true
	}
	if m := usbPrefix.FindStringSubmatch(msg); m != nil {
		addr = m[1]
		if bus, rest, _ := strings.Cut(addr, "-"); rest == "0" {
			addr = "usb" + bus
		}
		return addr, false
	}
	return "", false
}

type attribution struct {
	byID     map[string]*scanned
	byHandle map[string]*scanned
	byDriver map[string]*scanned // nil when several devices share the driver
	disks    *storage
}

func newAttribution(devices []*scanned, disks *storage) *attribution {
	a := &attribution{disks: disks, byID: map[string]*scanned{}, byHandle: map[string]*scanned{}, byDriver: map[string]*scanned{}}
	for _, d := range devices {
		a.byID[d.dev.ID] = d
		for _, h := range d.handles {
			a.byHandle[h] = d
		}
		names := d.drivers
		for _, c := range d.dev.Candidates {
			names = append(names, c.Name)
		}
		for _, name := range names {
			key := modName(name)
			if prev, seen := a.byDriver[key]; seen && prev != d {
				a.byDriver[key] = nil
			} else {
				a.byDriver[key] = d
			}
		}
	}
	return a
}

// owner returns the ID of the device record i is about ("" if none) and, for
// USB, the port address even when no device is present there. isDisk marks
// disk messages, which must not fall back to guessing by name.
func (a *attribution) owner(i int, rec record) (id, usbAddr string, isDisk bool) {
	msg := rec.entry.Message
	if id, ok := a.disks.owner(i, msg); ok {
		return id, "", true
	}
	if addr, _ := usbSubject(msg); addr != "" {
		return "usb:" + addr, addr, false
	}
	if v, ok := strings.CutPrefix(rec.device, "+usb:"); ok {
		addr, _, _ := strings.Cut(v, ":")
		return "usb:" + addr, addr, false
	}
	if v, ok := strings.CutPrefix(rec.device, "+pci:"); ok {
		return "pci:" + v, "", false
	}
	if m := pciPrefix.FindStringSubmatch(msg); m != nil {
		return "pci:" + m[1], "", false
	}
	if m := handlePrefix.FindStringSubmatch(msg); m != nil {
		if d := a.byHandle[m[1]]; d != nil {
			return d.dev.ID, "", false
		}
	}
	if m := driverPrefix.FindStringSubmatch(msg); m != nil {
		if d := a.byDriver[modName(m[1])]; d != nil {
			return d.dev.ID, "", false
		}
	}
	return "", "", false
}

// history is the lines of one device or port since it was last unplugged.
type history struct {
	entries []model.LogEntry
	since   int // entries before this belong to an earlier enumeration attempt
}

func (h *history) add(e model.LogEntry) {
	h.entries = append(h.entries, e)
	switch {
	case disconnect.MatchString(e.Message):
		h.entries, h.since = h.entries[:0], 0
	case enumerated.MatchString(e.Message):
		h.since = len(h.entries) - 1
	}
}

func (h *history) trim() {
	if drop := len(h.entries) - maxDeviceLog; drop > 0 {
		h.entries = h.entries[drop:]
		h.since = max(h.since-drop, 0)
	}
}

type attributed struct {
	logs       map[string]*history
	portErrors []model.LogEntry // USB errors for ports with no device
	lostDisk   []model.LogEntry // disk failures that cannot be tied to a device
}

// attribute distributes log records over the devices.
func attribute(devices []*scanned, disks *storage, records []record) attributed {
	disks.index(records)
	a := newAttribution(devices, disks)
	var lost []model.LogEntry
	logs := map[string]*history{}
	ports := map[string]*history{}
	var portOrder []string
	for i, rec := range records {
		id, addr, isDisk := a.owner(i, rec)
		target := logs
		if a.byID[id] == nil {
			if addr == "" {
				if isDisk && diagnose.IsFailure(rec.entry.Message) {
					lost = append(lost, rec.entry)
				}
				continue
			}
			target = ports
			if ports[id] == nil {
				portOrder = append(portOrder, id)
			}
		}
		h := target[id]
		if h == nil {
			h = &history{}
			target[id] = h
		}
		h.add(rec.entry)
	}
	for _, h := range logs {
		h.trim()
	}
	var portErrors []model.LogEntry
	for _, id := range portOrder {
		h := ports[id]
		for _, e := range h.entries[h.since:] {
			if diagnose.IsFailure(e.Message) {
				portErrors = append(portErrors, e)
			}
		}
	}
	if drop := len(portErrors) - maxDeviceLog; drop > 0 {
		portErrors = portErrors[drop:]
	}
	return attributed{logs: logs, portErrors: portErrors, lostDisk: lost}
}
