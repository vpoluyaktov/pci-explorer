package collect

import (
	"regexp"
	"strings"
)

// Disk, SCSI host and ATA port messages name neither a PCI address nor a USB
// port, so sysfs is used to find the device they hang off. sdX and hostN are
// handed out again after a disk goes away, so a line is only attributed when
// nothing in the log shows that the name meant something else back then.
var (
	scsiLine = regexp.MustCompile(`^(?:sd|scsi|sr|ses) (\d+):(\d+:\d+:\d+): (?:\[(sd[a-z]+)\])?`)
	hostLine = regexp.MustCompile(`^scsi host(\d+): `)
	portLine = regexp.MustCompile(`^(ata\d+)(?:\.\d+)?: `)
	diskName = regexp.MustCompile(`(?:\bdev |\bdevice |\[|^XFS \()(sd[a-z]+|nvme\d+n\d+)(?:p?\d+)?\b`)
)

type disk struct {
	owner      string // device ID
	host, hctl string // SCSI only
}

type storage struct {
	hosts map[string]string // SCSI host number -> device ID
	ports map[string]string // "ata1" -> device ID
	disks map[string]disk   // "sda", "nvme0n1"

	hostCreated map[string]int // host number -> record that created the present host
	nameMoved   map[string]int // disk name -> last record showing it at another address
}

// pathOwner returns the device nearest to the end of a sysfs device path, or ""
// for virtual devices.
func pathOwner(parts []string) string {
	for i := len(parts) - 1; i >= 0; i-- {
		switch {
		case usbAddress.MatchString(parts[i]):
			return "usb:" + parts[i]
		case pciAddress.MatchString(parts[i]):
			return "pci:" + parts[i]
		}
	}
	return ""
}

// classLinks returns the link target of each entry of a sysfs class, split into
// path components. Targets are only read as text, never followed.
func (s *scanner) classLinks(class string, warn func(string, error)) map[string][]string {
	dir := "sys/class/" + class
	names, err := s.r.ReadDir(dir)
	if err != nil {
		warn(dir, err)
		return nil
	}
	out := map[string][]string{}
	for _, name := range names {
		target, err := s.r.Readlink(dir + "/" + name)
		if err != nil {
			warn(dir+"/"+name, err)
			continue
		}
		out[name] = strings.Split(target, "/")
	}
	return out
}

func (s *scanner) storage(warn func(string, error)) *storage {
	st := &storage{hosts: map[string]string{}, ports: map[string]string{}, disks: map[string]disk{}}
	for name, parts := range s.classLinks("scsi_host", warn) {
		st.hosts[strings.TrimPrefix(name, "host")] = pathOwner(parts)
	}
	for name, parts := range s.classLinks("ata_port", warn) {
		st.ports[name] = pathOwner(parts)
	}
	for name, parts := range s.classLinks("block", warn) {
		d := disk{owner: pathOwner(parts)}
		// SCSI disks end in .../hostN/targetN:C:T/N:C:T:L/block/sdX.
		if n := len(parts); n >= 3 && parts[n-2] == "block" && strings.HasPrefix(name, "sd") {
			d.hctl = parts[n-3]
			d.host, _, _ = strings.Cut(d.hctl, ":")
		}
		st.disks[name] = d
	}
	return st
}

// index finds, for every reusable name, the last record that predates its
// present meaning.
func (st *storage) index(records []record) {
	st.hostCreated, st.nameMoved = map[string]int{}, map[string]int{}
	for i, rec := range records {
		msg := rec.entry.Message
		if m := hostLine.FindStringSubmatch(msg); m != nil {
			st.hostCreated[m[1]] = i
		}
		if m := scsiLine.FindStringSubmatch(msg); m != nil && m[3] != "" && st.disks[m[3]].hctl != m[1]+":"+m[2] {
			st.nameMoved[m[3]] = i
		}
	}
}

// owner reports whether record i is about a disk, host or port and, if it can
// be told safely, which device it belongs to.
func (st *storage) owner(i int, msg string) (id string, isStorage bool) {
	host := ""
	if m := hostLine.FindStringSubmatch(msg); m != nil {
		host = m[1]
	} else if m := scsiLine.FindStringSubmatch(msg); m != nil {
		host = m[1]
	}
	if host != "" {
		if i < st.hostCreated[host] {
			return "", true
		}
		return st.hosts[host], true
	}
	if m := portLine.FindStringSubmatch(msg); m != nil {
		return st.ports[m[1]], true
	}
	m := diskName.FindStringSubmatch(msg)
	if m == nil {
		return "", false
	}
	d, present := st.disks[m[1]]
	if !present || i < st.nameMoved[m[1]] || d.host != "" && i < st.hostCreated[d.host] {
		return "", true
	}
	return d.owner, true
}
