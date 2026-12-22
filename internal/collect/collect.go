// Package collect gathers PCI and USB devices, their drivers and their kernel
// log lines from sysfs, either of the live system or of a sysroot directory.
package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/vpoluyaktov/pci-explorer/internal/diagnose"
	"github.com/vpoluyaktov/pci-explorer/internal/ids"
	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// lateLogStart is how long after boot the oldest message may be before the
// boot messages are considered gone.
const lateLogStart = 5 * time.Minute

// Collector reads device information below one root.
type Collector struct {
	root string
	live bool
}

// New returns a collector. root "" or "/" means the live system.
func New(root string) *Collector {
	if root == "" || filepath.Clean(root) == "/" {
		return &Collector{root: "/", live: true}
	}
	return &Collector{root: filepath.Clean(root)}
}

func (c *Collector) open() (rootFS, error) {
	if c.live {
		return hostFS{}, nil
	}
	root, err := os.OpenRoot(c.root)
	if err != nil {
		return nil, fmt.Errorf("open sysroot: %w", err)
	}
	return sandboxFS{root}, nil
}

// Collect returns a diagnosed snapshot with names resolved.
func (c *Collector) Collect(ctx context.Context) (snap *model.Snapshot, retErr error) {
	r, err := c.open()
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := r.Close(); retErr == nil && cerr != nil {
			snap, retErr = nil, fmt.Errorf("close sysroot: %w", cerr)
		}
	}()

	snap = &model.Snapshot{Taken: time.Now()}
	warn := func(what string, err error) {
		// Missing optional files are expected; anything else is worth showing.
		if !errors.Is(err, fs.ErrNotExist) {
			snap.Warnings = append(snap.Warnings, model.Clean(fmt.Sprintf("Could not read %s: %v", what, err)))
		}
	}

	pciNames, pciErr := r.ReadDir(pciDir)
	usbNames, usbErr := r.ReadDir(usbDir)
	if pciErr != nil && usbErr != nil {
		return nil, fmt.Errorf("read device lists: %w", errors.Join(pciErr, usbErr))
	}
	if pciErr != nil {
		warn(pciDir, pciErr)
	}
	if usbErr != nil {
		warn(usbDir, usbErr)
	}

	release, err := r.ReadFile("proc/sys/kernel/osrelease")
	if err != nil {
		warn("proc/sys/kernel/osrelease", err)
	}
	snap.KernelRelease = model.Clean(string(release))
	if strings.ContainsAny(snap.KernelRelease, "/\\") || strings.HasPrefix(snap.KernelRelease, ".") {
		snap.KernelRelease = ""
	}
	mods := loadModules(r, snap.KernelRelease, warn)
	if !mods.known {
		snap.Warnings = append(snap.Warnings, "The kernel module list (modules.alias) is not available, so matching drivers cannot be suggested.")
	}

	s := &scanner{r: r, mods: mods}
	devices := append(s.pci(pciNames), s.usb(usbNames)...)
	slices.SortStableFunc(devices, func(a, b *scanned) int {
		if a.dev.Bus != b.dev.Bus {
			return strings.Compare(string(a.dev.Bus), string(b.dev.Bus))
		}
		if a.dev.Bus == model.BusPCI { // fixed-width hex sorts as text
			return strings.Compare(a.dev.Address, b.dev.Address)
		}
		return naturalCompare(a.dev.Address, b.dev.Address)
	})
	if err := resolveNames(r, devices, warn); err != nil {
		return nil, err
	}

	var log kernelLog
	if c.live {
		log = readLiveLog(ctx, r)
	} else if log, err = readLogFile(r, time.Time{}); err != nil {
		log = kernelLog{state: model.LogState{Problem: model.Clean("The sysroot has no readable kernel log (var/log/kern.log: " +
			err.Error() + "). Capture it on the source machine with sudo if needed.")}}
	} else {
		log.state = model.LogState{Source: sourceFile, Readable: true}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snap.Log = log.state
	if log.startsAt > lateLogStart {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf(
			"The kernel log starts %s after boot; errors from startup are no longer in it.", log.startsAt.Round(time.Minute)))
	}

	found := attribute(devices, s.storage(warn), log.records)
	snap.PortErrors = found.portErrors
	if n := len(found.lostDisk); n > 0 {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf(
			"%d disk error line(s) could not be tied to a present device (the disk is gone or its name was reused). Latest: %s",
			n, found.lostDisk[n-1].Message))
	}
	for _, d := range devices {
		facts := diagnose.Facts{
			LogReadable:  log.state.Readable,
			LogProblem:   log.state.Problem,
			ModulesKnown: mods.known,
			SysfsErrors:  d.sysfsErrors,
			Unauthorized: d.unauthorized,
		}
		if h := found.logs[d.dev.ID]; h != nil {
			d.dev.Log = h.entries
			facts.FailuresSince = h.since
		}
		diagnose.Apply(&d.dev, facts)
		snap.Devices = append(snap.Devices, d.dev)
	}
	return snap, nil
}

// idsDB loads a name database from the root, falling back to the embedded copy.
func idsDB(r rootFS, name string, embedded func() (*ids.DB, error), warn func(string, error)) (*ids.DB, error) {
	for _, dir := range []string{"usr/share/misc/", "usr/share/hwdata/"} {
		data, err := r.ReadFile(dir + name)
		if err != nil {
			warn(dir+name, err)
			continue
		}
		db, err := ids.Parse(strings.NewReader(string(data)))
		if err != nil {
			warn(dir+name, err)
			continue
		}
		return db, nil
	}
	return embedded()
}

func resolveNames(r rootFS, devices []*scanned, warn func(string, error)) error {
	pci, err := idsDB(r, "pci.ids", ids.EmbeddedPCI, warn)
	if err != nil {
		return err
	}
	usb, err := idsDB(r, "usb.ids", ids.EmbeddedUSB, warn)
	if err != nil {
		return err
	}
	for _, d := range devices {
		db := pci
		if d.dev.Bus == model.BusUSB {
			db = usb
		}
		// The device's own USB strings remain when the database has no entry.
		if v := model.Clean(db.Vendor(d.dev.VendorID)); v != "" {
			d.dev.Vendor = v
		}
		if p := model.Clean(db.Product(d.dev.VendorID, d.dev.ProductID)); p != "" {
			d.dev.Product = p
		}
		d.dev.ClassName = model.Clean(db.Class(d.dev.ClassCode))
		if d.dev.Bus == model.BusUSB {
			d.dev.ClassName = model.Clean(db.Class(prefix(d.dev.ClassCode, 2)))
		}
		if d.dev.Bus == model.BusUSB && d.dev.ClassCode == "00" {
			d.dev.ClassName = "Defined per interface"
		}
		for i := range d.dev.Interfaces {
			d.dev.Interfaces[i].ClassName = model.Clean(usb.Class(prefix(d.dev.Interfaces[i].ClassCode, 2)))
		}
	}
	return nil
}

func prefix(s string, n int) string { return s[:min(len(s), n)] }
