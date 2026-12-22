// Package model holds the types shared between collection, diagnosis and the UI.
package model

import "time"

// Bus identifies the bus a device sits on.
type Bus string

// Supported buses.
const (
	BusPCI Bus = "pci"
	BusUSB Bus = "usb"
)

// Status is the diagnosis outcome of a device.
type Status int

// Statuses, in increasing order of priority.
const (
	StatusOK             Status = iota // driver bound
	StatusNoDriverNormal               // no driver, and none is needed
	StatusNoDriver                     // no driver, needs attention
	StatusError                        // kernel errors
)

// String returns the human readable status name.
func (s Status) String() string {
	switch s {
	case StatusOK:
		return "OK"
	case StatusNoDriverNormal:
		return "No driver (normal)"
	case StatusNoDriver:
		return "No driver"
	case StatusError:
		return "Kernel errors"
	}
	return "Unknown"
}

// Device is one PCI function or one USB device.
type Device struct {
	ID, ParentID              string // "pci:0000:00:1f.3", "usb:1-10"; ParentID "" for roots
	Bus                       Bus
	Address                   string // "0000:00:1f.3" or "1-10"
	Location                  string // USB: "bus 001 device 004"
	VendorID, ProductID       string // 4 lowercase hex digits
	SubVendorID, SubProductID string
	Vendor, Product           string // names; "" if unknown
	ClassCode, ClassName      string // PCI "040300", USB "09"
	Revision, Serial          string
	Speed                     string   // human readable
	Driver                    string   // PCI driver; USB device-level driver (usually "usb")
	Modules                   []string // modules providing the bound driver(s); empty if built in
	Modalias                  string
	Interfaces                []Interface   // USB only
	Candidates                []ModuleMatch // modules matching Modalias, set when unbound
	Log                       []LogEntry    // related kernel lines, oldest first
	Diagnosis                 Diagnosis
}

// Interface is one interface of a USB device.
type Interface struct {
	Name                 string // "1-10:1.0"
	ClassCode, ClassName string
	Driver, Modalias     string
	Candidates           []ModuleMatch
}

// ModuleMatch is a kernel module whose alias matches a modalias.
type ModuleMatch struct {
	Name            string
	Loaded          bool
	Builtin         bool
	Blacklisted     bool
	BlacklistSource string // file path or "kernel command line"
}

// LogEntry is one kernel log line.
type LogEntry struct {
	Time    string // as displayed; may be ""
	Level   int    // syslog 0-7, -1 unknown
	Message string
}

// Diagnosis is the plain-words verdict on a device.
type Diagnosis struct {
	Status  Status
	Summary string   // one line
	Reasons []string // plain-words sentences: why this status, what to check
}

// LogState describes where the kernel log came from.
type LogState struct {
	Source   string // "/dev/kmsg", "journalctl -k", "/var/log/kern.log", ""
	Readable bool
	Problem  string // plain words when not readable, mentions sudo
}

// Snapshot is one complete collection of the system.
type Snapshot struct {
	Devices       []Device   // PCI then USB, sorted by address
	PortErrors    []LogEntry // USB enumeration errors matching no present device
	Log           LogState
	KernelRelease string
	Warnings      []string // non-fatal collection problems, shown in the UI
	Taken         time.Time
}
