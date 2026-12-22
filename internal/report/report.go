// Package report writes the text export of one device.
package report

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// Write renders dev as plain text. All device and log text is sanitised.
func Write(w io.Writer, snap *model.Snapshot, dev model.Device) error {
	if snap == nil {
		return fmt.Errorf("write report: no snapshot")
	}
	b := bufio.NewWriter(w)
	line := func(format string, args ...any) {
		for i, a := range args {
			if s, ok := a.(string); ok {
				args[i] = model.Clean(s)
			}
		}
		// bufio keeps the first write error and returns it from Flush.
		_, _ = fmt.Fprintf(b, format+"\n", args...)
	}
	field := func(label, value string) {
		if value != "" {
			line("  %-14s %s", label, value)
		}
	}
	section := func(title string) { line(""); line("%s", title) }

	line("pci-explorer report for %s", dev.ID)
	if !snap.Taken.IsZero() {
		line("Taken %s, kernel %s", snap.Taken.Format("2006-01-02 15:04:05 MST"), snap.KernelRelease)
	}

	section("Identity")
	field("Bus", string(dev.Bus))
	field("Address", dev.Address)
	field("Location", dev.Location)
	field("Parent", dev.ParentID)
	field("Vendor", named(dev.Vendor, dev.VendorID))
	field("Product", named(dev.Product, dev.ProductID))
	if dev.SubVendorID != "" {
		field("Subsystem", dev.SubVendorID+":"+dev.SubProductID)
	}
	field("Class", named(dev.ClassName, dev.ClassCode))
	field("Revision", dev.Revision)
	field("Serial", dev.Serial)
	field("Speed", dev.Speed)
	field("Modalias", dev.Modalias)

	section("Status: " + dev.Diagnosis.Status.String())
	if dev.Diagnosis.Summary != "" {
		line("  %s", dev.Diagnosis.Summary)
	}
	for _, r := range dev.Diagnosis.Reasons {
		line("  - %s", r)
	}

	section("Driver")
	field("Driver", orNone(dev.Driver))
	field("Modules", strings.Join(dev.Modules, ", "))
	matches(line, "  ", dev.Candidates)

	if len(dev.Interfaces) > 0 {
		section("Interfaces")
		for _, i := range dev.Interfaces {
			line("  %s  %s, driver: %s", i.Name, named(i.ClassName, i.ClassCode), orNone(i.Driver))
			matches(line, "    ", i.Candidates)
		}
	}

	section("Kernel log")
	if snap.Log.Readable {
		line("  Source: %s", snap.Log.Source)
		if len(dev.Log) == 0 {
			line("  No lines for this device.")
		}
		for _, e := range dev.Log {
			line("  %s %s", e.Time, e.Message)
		}
	} else {
		line("  Not readable: %s", snap.Log.Problem)
	}

	if len(snap.Warnings) > 0 {
		section("Collection warnings")
		for _, warning := range snap.Warnings {
			line("  - %s", warning)
		}
	}
	if err := b.Flush(); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}

func matches(line func(string, ...any), indent string, list []model.ModuleMatch) {
	for _, m := range list {
		state := "not loaded"
		switch {
		case m.Builtin:
			state = "built in"
		case m.Loaded:
			state = "loaded"
		}
		if m.Blacklisted {
			state += ", blacklisted in " + m.BlacklistSource
		}
		line("%sMatching module: %s (%s)", indent, m.Name, state)
	}
}

func named(name, id string) string {
	switch {
	case name == "":
		return id
	case id == "":
		return name
	}
	return name + " [" + id + "]"
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
