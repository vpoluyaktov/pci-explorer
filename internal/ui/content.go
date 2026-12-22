package ui

import (
	"fmt"
	"strings"

	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

type lineStyle int

const (
	styleText lineStyle = iota
	styleHeading
	styleError
	styleWarning
	styleOK
)

// line is one logical line of the details pane, wrapped at draw time.
type line struct {
	text   string
	indent int
	style  lineStyle
}

type document []line

func (d *document) add(style lineStyle, indent int, format string, args ...any) {
	text := format
	if len(args) > 0 {
		text = fmt.Sprintf(format, args...)
	}
	*d = append(*d, line{text: sanitize(text), indent: indent, style: style})
}

func (d *document) blank() { *d = append(*d, line{}) }

func (d *document) heading(title string) {
	d.blank()
	d.add(styleHeading, 0, "%s", title)
}

func (d *document) field(name, value string) {
	if value != "" {
		d.add(styleText, 1, "%s: %s", name, value)
	}
}

// statusMarker is the colour-independent status flag shown in the tree.
func statusMarker(s model.Status) string {
	switch s {
	case model.StatusError:
		return "!! "
	case model.StatusNoDriver:
		return "?? "
	case model.StatusNoDriverNormal:
		return "-- "
	}
	return ""
}

func statusStyle(s model.Status) lineStyle {
	switch s {
	case model.StatusError:
		return styleError
	case model.StatusNoDriver:
		return styleWarning
	case model.StatusOK:
		return styleOK
	}
	return styleText
}

func deviceName(d model.Device) string {
	switch {
	case d.Product != "":
		return d.Product
	case d.ClassName != "":
		return d.ClassName
	case d.VendorID != "" || d.ProductID != "":
		return d.VendorID + ":" + d.ProductID
	}
	return "unknown device"
}

// maxHeadingName keeps a device's long name from pushing its status off screen.
const maxHeadingName = 80

// shortName is deviceName for headings and lists; the details give it in full.
func shortName(d model.Device) string {
	return vtui.TruncateString(sanitize(deviceName(d)), maxHeadingName, "...")
}

func named(name, id string) string {
	switch {
	case id == "":
		return name
	case name == "":
		return "unknown (" + id + ")"
	}
	return name + " (" + id + ")"
}

func logDocument(d *document, log model.LogState) {
	if log.Readable {
		d.add(styleText, 1, "Log source: %s", log.Source)
		return
	}
	problem := log.Problem
	if problem == "" {
		problem = "The kernel log cannot be read; try running with sudo."
	}
	d.add(styleWarning, 1, "KERNEL LOG NOT READABLE: %s", problem)
}

func moduleState(m model.ModuleMatch) string {
	var state []string
	switch {
	case m.Builtin:
		state = append(state, "built into kernel")
	case m.Loaded:
		state = append(state, "loaded")
	default:
		state = append(state, "not loaded")
	}
	if m.Blacklisted {
		s := "BLACKLISTED"
		if m.BlacklistSource != "" {
			s += " by " + m.BlacklistSource
		}
		state = append(state, s)
	}
	return strings.Join(state, ", ")
}

func candidates(d *document, indent int, matches []model.ModuleMatch) {
	for _, m := range matches {
		style := styleText
		if m.Blacklisted {
			style = styleWarning
		}
		d.add(style, indent, "%s: %s", m.Name, moduleState(m))
	}
}

func logEntries(d *document, entries []model.LogEntry) {
	for _, e := range entries {
		style := styleText
		if e.Level >= 0 && e.Level <= 3 {
			style = styleError
		} else if e.Level == 4 {
			style = styleWarning
		}
		text := e.Message
		if e.Time != "" {
			text = e.Time + " " + text
		}
		d.add(style, 1, "%s", text)
	}
}

func deviceDocument(dev model.Device, log model.LogState) document {
	var d document
	d.add(styleHeading, 0, "%s", shortName(dev))
	d.add(statusStyle(dev.Diagnosis.Status), 0, "Status: %s", dev.Diagnosis.Status)
	if dev.Diagnosis.Summary != "" {
		d.add(styleText, 1, "%s", dev.Diagnosis.Summary)
	}
	for _, r := range dev.Diagnosis.Reasons {
		d.add(styleText, 1, "%s", r)
	}

	d.heading("Identity")
	d.field("Vendor", named(dev.Vendor, dev.VendorID))
	d.field("Product", named(dev.Product, dev.ProductID))
	if dev.SubVendorID != "" || dev.SubProductID != "" {
		d.field("Subsystem", dev.SubVendorID+":"+dev.SubProductID)
	}
	d.field("Class", named(dev.ClassName, dev.ClassCode))
	d.field("Bus", strings.ToUpper(string(dev.Bus)))
	d.field("Address", dev.Address)
	d.field("Location", dev.Location)
	d.field("Revision", dev.Revision)
	d.field("Serial", dev.Serial)
	d.field("Speed", dev.Speed)

	d.heading("Driver")
	if dev.Driver == "" {
		d.add(styleText, 1, "Driver: none")
	} else {
		d.field("Driver", dev.Driver)
		if len(dev.Modules) == 0 {
			d.add(styleText, 1, "Modules: none (built into the kernel)")
		} else {
			d.field("Modules", strings.Join(dev.Modules, ", "))
		}
	}
	d.field("Modalias", dev.Modalias)

	if len(dev.Interfaces) > 0 {
		d.heading("Interfaces")
		for _, i := range dev.Interfaces {
			driver := i.Driver
			if driver == "" {
				driver = "no driver"
			}
			d.add(styleText, 1, "%s: %s, %s", i.Name, named(i.ClassName, i.ClassCode), driver)
			candidates(&d, 3, i.Candidates)
		}
	}

	if len(dev.Candidates) > 0 {
		d.heading("Matching modules")
		candidates(&d, 1, dev.Candidates)
	}

	d.heading("Kernel log")
	logEntries(&d, dev.Log)
	if len(dev.Log) == 0 && log.Readable {
		d.add(styleText, 1, "No related lines.")
	}
	logDocument(&d, log)
	return d
}

func portErrorDocument(e model.LogEntry, log model.LogState) document {
	var d document
	d.add(styleHeading, 0, "USB port error")
	d.add(styleText, 0, "The kernel reported a USB enumeration problem that matches no device present now. "+
		"The device failed to appear, or was unplugged: check the cable, the port and the power supply, then replug it.")
	d.heading("Kernel log")
	logEntries(&d, []model.LogEntry{e})
	logDocument(&d, log)
	return d
}

func overviewDocument(snap *model.Snapshot) document {
	var d document
	if snap == nil {
		d.add(styleText, 0, "No data yet.")
		return d
	}
	d.add(styleHeading, 0, "Overview")
	d.field("Kernel", snap.KernelRelease)
	d.add(styleText, 1, "Devices: %d, port errors: %d", len(snap.Devices), len(snap.PortErrors))
	d.heading("Need attention")
	found := false
	for _, dev := range snap.Devices {
		if s := dev.Diagnosis.Status; s == model.StatusError || s == model.StatusNoDriver {
			d.add(statusStyle(s), 1, "%s%s %s", statusMarker(s), dev.Address, shortName(dev))
			found = true
		}
	}
	if !found {
		d.add(styleText, 1, "Nothing.")
	}
	d.heading("Kernel log")
	logDocument(&d, snap.Log)
	if len(snap.Warnings) > 0 {
		d.heading("Warnings")
		for _, w := range snap.Warnings {
			d.add(styleWarning, 1, "%s", w)
		}
	}
	return d
}
