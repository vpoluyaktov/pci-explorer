package collect

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

const (
	pciDir = "sys/bus/pci/devices"
	usbDir = "sys/bus/usb/devices"
)

var (
	pciAddress   = regexp.MustCompile(`^[0-9a-f]{4,}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	usbAddress   = regexp.MustCompile(`^(usb\d+|\d+-\d+(\.\d+)*)$`)
	usbInterface = regexp.MustCompile(`^(\d+)-(\d+(?:\.\d+)*):\d+\.\d+$`)
)

// scanned is a device plus what is needed only to attribute log lines and
// diagnose it.
type scanned struct {
	dev          model.Device
	handles      []string // network, Bluetooth, wireless PHY and NVMe names
	drivers      []string // bound drivers, for driver-prefixed log lines
	sysfsErrors  []string
	unauthorized bool
}

type scanner struct {
	r    rootFS
	mods *moduleIndex
}

func (s *scanner) attr(dir, name string) string {
	// Most attributes are optional: absence means the value is unknown.
	data, err := s.r.ReadFile(dir + "/" + name)
	if err != nil {
		return ""
	}
	return model.Clean(string(data))
}

func (s *scanner) hexAttr(dir, name string) string {
	return strings.ToLower(strings.TrimPrefix(s.attr(dir, name), "0x"))
}

// link returns the base name of a symlink target, or "" if there is none.
func (s *scanner) link(name string) string {
	target, err := s.r.Readlink(name)
	if err != nil {
		return ""
	}
	return model.Clean(path.Base(target))
}

// boundDriver returns the driver of dir and the module providing it.
func (s *scanner) boundDriver(dir string) (driver, module string) {
	driver = s.link(dir + "/driver")
	if driver == "" {
		return "", ""
	}
	module = modName(s.link(dir + "/driver/module"))
	// Built-in drivers with parameters also have a module link; only a loaded
	// module counts.
	if !s.mods.loaded[module] {
		module = ""
	}
	return driver, module
}

func (s *scanner) handles(dir string) []string {
	var out []string
	for _, class := range []string{"net", "bluetooth", "nvme", "ieee80211"} {
		names, err := s.r.ReadDir(dir + "/" + class)
		if err != nil {
			continue // the device has no such interface
		}
		for _, n := range names {
			out = append(out, model.Clean(n))
		}
	}
	return out
}

func (s *scanner) pci(names []string) []*scanned {
	var out []*scanned
	for _, addr := range names {
		if !pciAddress.MatchString(addr) {
			continue
		}
		dir := pciDir + "/" + addr
		d := &scanned{dev: model.Device{
			ID:          "pci:" + addr,
			Bus:         model.BusPCI,
			Address:     addr,
			VendorID:    s.hexAttr(dir, "vendor"),
			ProductID:   s.hexAttr(dir, "device"),
			SubVendorID: s.hexAttr(dir, "subsystem_vendor"), SubProductID: s.hexAttr(dir, "subsystem_device"),
			ClassCode: s.hexAttr(dir, "class"),
			Revision:  s.hexAttr(dir, "revision"),
			Modalias:  s.attr(dir, "modalias"),
		}}
		// The bus entry links into the device tree, whose path names the parent.
		if target, err := s.r.Readlink(dir); err == nil {
			parts := strings.Split(target, "/")
			for i := len(parts) - 2; i >= 0; i-- {
				if pciAddress.MatchString(parts[i]) {
					d.dev.ParentID = "pci:" + parts[i]
					break
				}
			}
		}
		if speed := s.attr(dir, "current_link_speed"); speed != "" && !strings.HasPrefix(speed, "Unknown") {
			if width := s.attr(dir, "current_link_width"); width != "" && width != "0" {
				d.dev.Speed = speed + " x" + width
			}
		}
		driver, module := s.boundDriver(dir)
		d.dev.Driver = driver
		if driver != "" {
			d.drivers = []string{driver}
		} else {
			d.dev.Candidates = s.mods.match(d.dev.Modalias)
		}
		if module != "" {
			d.dev.Modules = []string{module}
		}
		if d.dev.VendorID == "ffff" {
			d.sysfsErrors = append(d.sysfsErrors, "The device no longer answers on the bus (its ID reads as ffff). Power off and reseat it.")
		}
		if s.attr(dir, "power_state") == "error" {
			d.sysfsErrors = append(d.sysfsErrors, "The device is in a PCI power error state and cannot be accessed.")
		}
		d.handles = s.handles(dir)
		out = append(out, d)
	}
	return out
}

// usbParent derives the upstream device from the port path: 1-1.2 hangs off
// 1-1, which hangs off root hub usb1.
func usbParent(addr string) string {
	if strings.HasPrefix(addr, "usb") {
		return ""
	}
	if i := strings.LastIndexByte(addr, '.'); i >= 0 {
		return "usb:" + addr[:i]
	}
	bus, _, _ := strings.Cut(addr, "-")
	return "usb:usb" + bus
}

var usbSpeeds = map[string]string{
	"1.5":   "1.5 Mb/s (USB low speed)",
	"12":    "12 Mb/s (USB full speed)",
	"480":   "480 Mb/s (USB 2.0 high speed)",
	"5000":  "5 Gb/s (USB 3 SuperSpeed)",
	"10000": "10 Gb/s (USB 3 SuperSpeed+)",
	"20000": "20 Gb/s (USB 3 SuperSpeed+)",
}

func (s *scanner) usb(names []string) []*scanned {
	interfaces := map[string][]string{}
	for _, name := range names {
		if m := usbInterface.FindStringSubmatch(name); m != nil {
			owner := m[1] + "-" + m[2]
			if m[2] == "0" {
				owner = "usb" + m[1]
			}
			interfaces[owner] = append(interfaces[owner], name)
		}
	}
	var out []*scanned
	for _, addr := range names {
		if !usbAddress.MatchString(addr) {
			continue
		}
		dir := usbDir + "/" + addr
		speed := s.attr(dir, "speed")
		if usbSpeeds[speed] != "" {
			speed = usbSpeeds[speed]
		} else if speed != "" {
			speed += " Mb/s"
		}
		d := &scanned{dev: model.Device{
			ID:        "usb:" + addr,
			ParentID:  usbParent(addr),
			Bus:       model.BusUSB,
			Address:   addr,
			VendorID:  s.hexAttr(dir, "idVendor"),
			ProductID: s.hexAttr(dir, "idProduct"),
			Vendor:    s.attr(dir, "manufacturer"),
			Product:   s.attr(dir, "product"),
			ClassCode: s.hexAttr(dir, "bDeviceClass"),
			Revision:  s.hexAttr(dir, "bcdDevice"),
			Serial:    s.attr(dir, "serial"),
			Speed:     speed,
			Modalias:  s.attr(dir, "modalias"),
		}}
		bus, err1 := strconv.Atoi(s.attr(dir, "busnum"))
		num, err2 := strconv.Atoi(s.attr(dir, "devnum"))
		if err1 == nil && err2 == nil {
			d.dev.Location = "bus " + pad3(bus) + " device " + pad3(num)
		}
		driver, module := s.boundDriver(dir)
		d.dev.Driver = driver
		var modules []string
		if module != "" {
			modules = append(modules, module)
		}
		for _, name := range interfaces[addr] {
			idir := usbDir + "/" + name
			iface := model.Interface{
				Name:      name,
				ClassCode: s.hexAttr(idir, "bInterfaceClass") + s.hexAttr(idir, "bInterfaceSubClass") + s.hexAttr(idir, "bInterfaceProtocol"),
				Modalias:  s.attr(idir, "modalias"),
			}
			drv, mod := s.boundDriver(idir)
			iface.Driver = drv
			if drv == "" {
				iface.Candidates = s.mods.match(iface.Modalias)
			} else {
				d.drivers = append(d.drivers, drv)
			}
			if mod != "" {
				modules = append(modules, mod)
			}
			d.handles = append(d.handles, s.handles(idir)...)
			d.dev.Interfaces = append(d.dev.Interfaces, iface)
		}
		slices.Sort(modules)
		d.dev.Modules = slices.Compact(modules)
		d.unauthorized = s.attr(dir, "authorized") == "0"
		out = append(out, d)
	}
	return out
}

func pad3(n int) string {
	s := "00" + strconv.Itoa(n)
	return s[len(s)-3:]
}

// naturalCompare orders addresses so that 1-2 sorts before 1-10.
func naturalCompare(a, b string) int {
	for a != "" && b != "" {
		na, nb := digits(a), digits(b)
		if na > 0 && nb > 0 {
			x, y := strings.TrimLeft(a[:na], "0"), strings.TrimLeft(b[:nb], "0")
			if len(x) != len(y) {
				return len(x) - len(y)
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			a, b = a[na:], b[nb:]
			continue
		}
		if a[0] != b[0] {
			return int(a[0]) - int(b[0])
		}
		a, b = a[1:], b[1:]
	}
	return len(a) - len(b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
