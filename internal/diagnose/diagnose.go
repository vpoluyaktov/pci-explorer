// Package diagnose decides the status of a device and explains it in plain
// words.
package diagnose

import (
	"fmt"
	"strings"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// Facts is what the collector knows beyond the device record itself.
type Facts struct {
	LogReadable   bool
	LogProblem    string
	ModulesKnown  bool     // modules.alias was read
	FailuresSince int      // Log entries before this index are from an earlier enumeration
	SysfsErrors   []string // failures visible in sysfs, as sentences
	Unauthorized  bool     // USB device blocked by authorization
}

// Apply fills dev.Diagnosis.
func Apply(dev *model.Device, f Facts) {
	var d model.Diagnosis
	switch dev.Bus {
	case model.BusUSB:
		d = usbStatus(dev, f)
	default:
		d = pciStatus(dev, f)
	}

	failures := activeFailures(dev, f)
	if len(failures) > 0 || len(f.SysfsErrors) > 0 {
		var reasons []string
		reasons = append(reasons, f.SysfsErrors...)
		if n := len(failures); n > 0 {
			last := failures[n-1].Message
			reasons = append(reasons, fmt.Sprintf("The kernel log has %d failure line(s) for this device. Latest: %s", n, last))
			if hasFirmware(failures) {
				reasons = append(reasons, "A firmware file could not be loaded. Check that the linux-firmware package is installed and up to date, then replug the device or reboot.")
			}
			if hasDiskFailure(failures) {
				reasons = append(reasons, "Some errors concern a disk or port behind this device, so the driver itself may be fine. Back up the data, then check the disk, cable and enclosure.")
			}
		}
		summary := "The kernel reported errors for this device"
		if dev.Driver == "" {
			summary += " and no driver is bound"
		}
		d = model.Diagnosis{Status: model.StatusError, Summary: summary, Reasons: append(reasons, d.Reasons...)}
	}
	if !f.LogReadable {
		reason := "Kernel errors could not be checked because the kernel log is not readable."
		if f.LogProblem != "" {
			reason += " " + f.LogProblem
		}
		d.Reasons = append(d.Reasons, reason)
	}
	dev.Diagnosis = d
}

func hasFirmware(entries []model.LogEntry) bool {
	for _, e := range entries {
		if firmwareFailure.MatchString(e.Message) {
			return true
		}
	}
	return false
}

func hasDiskFailure(entries []model.LogEntry) bool {
	for _, e := range entries {
		if diskFailure.MatchString(e.Message) {
			return true
		}
	}
	return false
}

// activeFailures returns the failure lines that still apply. A firmware failure
// followed by a successful load of the same file was a retry, not a fault.
func activeFailures(dev *model.Device, f Facts) []model.LogEntry {
	var out []model.LogEntry
	bound := dev.Driver
	if dev.Bus == model.BusUSB {
		bound = ""
	}
	for i := max(f.FailuresSince, 0); i < len(dev.Log); i++ {
		e := dev.Log[i]
		if firmwareSuccess.MatchString(e.Message) && !IsFailure(e.Message) {
			loaded := firmwareKeys(e.Message)
			kept := out[:0]
			for _, prev := range out {
				if !firmwareFailure.MatchString(prev.Message) || !sharesKey(loaded, firmwareKeys(prev.Message)) {
					kept = append(kept, prev)
				}
			}
			out = kept
			continue
		}
		if IsFailure(e.Message) && !otherDriverProbe(e.Message, bound) {
			out = append(out, e)
		}
	}
	return out
}

// normalUnbound returns why a PCI function of this class works without a Linux
// driver, or "".
func normalUnbound(dev *model.Device) string {
	code := dev.ClassCode
	if len(code) < 4 {
		return ""
	}
	switch {
	case code[:4] == "0607":
		return "" // CardBus bridges need yenta_socket.
	case code[:4] == "0680" && len(dev.Candidates) > 0:
		return "" // "Other bridge" is also used by network and management devices that have real drivers.
	case code[:2] == "06":
		return "Host, ISA and PCI bridges are set up by the firmware and the PCI core; they need no driver of their own."
	case code[:4] == "0500" || code[:4] == "0580":
		return "Memory controllers and shared SRAM are used by the firmware and hardware; Linux needs no driver for them."
	case code[:4] == "0800":
		return "Interrupt controllers (PIC, IOAPIC) are driven by core kernel code, not by a PCI driver."
	case code[:4] == "0802" || code[:4] == "0803":
		return "System timers and clocks are driven by core kernel code, not by a PCI driver."
	case code[:4] == "0806":
		return "The IOMMU is driven by core kernel code, not by a PCI driver."
	case code[:2] == "13":
		return "Instrumentation and dummy functions of the processor have nothing for a driver to do."
	case code[:4] == "0880" && len(dev.Candidates) == 0 && (dev.VendorID == "8086" || dev.VendorID == "1022"):
		return "This is an internal function of the Intel or AMD chipset or processor that no driver in this kernel targets; the system runs without it."
	}
	return ""
}

func pciStatus(dev *model.Device, f Facts) model.Diagnosis {
	if dev.Driver != "" {
		return model.Diagnosis{
			Status:  model.StatusOK,
			Summary: "Driver " + dev.Driver + " is bound",
			Reasons: []string{"The kernel driver " + dev.Driver + " has claimed this device."},
		}
	}
	if why := normalUnbound(dev); why != "" {
		return model.Diagnosis{Status: model.StatusNoDriverNormal, Summary: "No driver, and none is needed", Reasons: []string{why}}
	}
	return model.Diagnosis{
		Status:  model.StatusNoDriver,
		Summary: "No driver is bound to this device",
		Reasons: append([]string{"No kernel driver has claimed this device, so it will not work."},
			moduleAdvice(dev.Candidates, f.ModulesKnown)...),
	}
}

func moduleAdvice(candidates []model.ModuleMatch, known bool) []string {
	if len(candidates) == 0 {
		if !known {
			return []string{"The kernel's module list (modules.alias) could not be read, so it is unknown whether a driver exists."}
		}
		return []string{"No module in the installed kernel matches this device. It may need a newer kernel, an out-of-tree driver from the vendor, or it is used by a program directly."}
	}
	var out []string
	for _, m := range candidates {
		switch {
		case m.Blacklisted:
			out = append(out, fmt.Sprintf("Module %s matches but is blacklisted in %s, so it is not loaded automatically. Remove that entry if you want this driver.", m.Name, m.BlacklistSource))
		case m.Builtin:
			out = append(out, fmt.Sprintf("Driver %s is built into the kernel and matches, but did not bind. Check the kernel log for why.", m.Name))
		case m.Loaded:
			out = append(out, fmt.Sprintf("Module %s is loaded but did not claim the device. Check the kernel log for why.", m.Name))
		default:
			out = append(out, fmt.Sprintf("Module %s matches but is not loaded. Try: sudo modprobe %s", m.Name, m.Name))
		}
	}
	return out
}

// userspaceInterface returns why a USB interface normally has no kernel driver,
// or "".
func userspaceInterface(classCode string) string {
	switch {
	case strings.HasPrefix(classCode, "06"):
		return "cameras and media devices (PTP/MTP) are accessed by programs directly"
	case strings.HasPrefix(classCode, "07"):
		return "printing software can talk to the printer directly"
	case strings.HasPrefix(classCode, "0b"):
		return "smart card readers are handled by the pcscd service"
	case strings.HasPrefix(classCode, "fe01"):
		return "the firmware update (DFU) interface is only used by update tools"
	}
	return ""
}

// usbStatus judges by interface drivers: the device-level "usb" driver is bound
// to every enumerated device and says nothing about whether it works.
func usbStatus(dev *model.Device, f Facts) model.Diagnosis {
	if f.Unauthorized {
		return model.Diagnosis{
			Status:  model.StatusNoDriver,
			Summary: "The device is not authorized",
			Reasons: []string{"USB authorization is off for this device, so no driver may use it. Check USBGuard or the 'authorized' file in sysfs."},
		}
	}
	if len(dev.Interfaces) == 0 {
		return model.Diagnosis{
			Status:  model.StatusNoDriver,
			Summary: "The device has no active interfaces",
			Reasons: []string{"The device was detected but not configured, so no driver can use it. Try another port or cable and check the kernel log."},
		}
	}
	var bound, problems, notes []string
	normal := 0
	for _, i := range dev.Interfaces {
		if i.Driver != "" {
			bound = append(bound, i.Driver)
			if i.Driver == "usbfs" {
				notes = append(notes, fmt.Sprintf("A program has claimed interface %s for itself (usbfs). That is expected for UPS or scanner software and virtual machines. If a serial port or disk is missing, stop that program (brltty often grabs serial adapters).", i.Name))
			}
			continue
		}
		usable := len(i.Candidates) > 0
		why := userspaceInterface(i.ClassCode)
		switch {
		case why != "":
			normal++
			notes = append(notes, fmt.Sprintf("Interface %s has no driver, which is normal: %s.", i.Name, why))
		case !usable && strings.HasPrefix(i.ClassCode, "ff") && hasBound(dev):
			normal++
			notes = append(notes, fmt.Sprintf("Vendor-specific interface %s has no driver. The other interfaces work; this one is usually for the vendor's own software.", i.Name))
		default:
			problems = append(problems, fmt.Sprintf("Interface %s (%s) has no driver.", i.Name, orUnknown(i.ClassName)))
			problems = append(problems, moduleAdvice(i.Candidates, f.ModulesKnown)...)
		}
	}
	switch {
	case len(problems) > 0:
		summary := "No driver is bound to this device"
		if len(bound) > 0 {
			summary = "Part of this device has no driver"
		}
		return model.Diagnosis{Status: model.StatusNoDriver, Summary: summary, Reasons: append(problems, notes...)}
	case len(bound) == 0 && normal > 0:
		return model.Diagnosis{Status: model.StatusNoDriverNormal, Summary: "No kernel driver, and none is needed", Reasons: notes}
	}
	drivers := strings.Join(unique(bound), ", ")
	return model.Diagnosis{
		Status:  model.StatusOK,
		Summary: "Driver " + drivers + " is bound",
		Reasons: append([]string{"The interfaces are handled by: " + drivers + "."}, notes...),
	}
}

func hasBound(dev *model.Device) bool {
	for _, i := range dev.Interfaces {
		if i.Driver != "" {
			return true
		}
	}
	return false
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown class"
	}
	return s
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
