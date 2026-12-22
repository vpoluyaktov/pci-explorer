package diagnose

import (
	"testing"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

func TestIsFailure(t *testing.T) {
	tests := []struct {
		msg  string
		want bool
	}{
		{"", false},
		{"iwlwifi 0000:00:14.3: Direct firmware load for x.ucode failed with error -2", true},
		{"r8169 0000:01:00.0: Unable to load firmware rtl_nic/x.fw (-2)", true},
		{"Bluetooth: hci0: Failed to load intel/ibt-1.sfi (-2)", true},
		{"usb 1-2: device descriptor read/64, error -71", true},
		{"usb usb1-port2: over-current condition", true},
		{"usb 1-2: device not accepting address 7, error -71", true},
		{"foo 0000:02:00.0: probe with driver foo failed with error -12", true},
		{"ata1: softreset failed (device not ready)", true},
		{"NETDEV WATCHDOG: enp1s0 (r8169): transmit queue 0 timed out", true},
		{"xhci_hcd 0000:00:14.0: xHCI host controller not responding, assume dead", true},
		{"pcieport 0000:00:1c.0: PCIe Bus Error: severity=Uncorrected (Fatal)", true},
		{"usb 1-2: reset full-speed USB device number 5 using xhci_hcd", false},
		{"usb 1-2: new high-speed USB device number 5 using xhci_hcd", false},
		{"pcieport 0000:00:1c.0: PCIe Bus Error: severity=Corrected, type=Physical Layer", false},
		{"foo 0000:02:00.0: probe of foo failed with error -517", false},
		{"pci 0000:00:1f.0: BAR 13: failed to assign [io size 0x1000]", false},
		{"usbhid: USB HID core driver", false},
		{"iwlwifi 0000:00:14.3: loaded firmware version 1.2", false},
		{"blk_update_request: I/O error, dev sdb, sector 2048", true},
		{"Buffer I/O error on dev sdb1, logical block 0", true},
		{"ata1.00: failed command: READ FPDMA QUEUED", true},
		{"ata1: COMRESET failed (errno=-16)", true},
		{"sd 6:0:0:0: [sdb] Add. Sense: Unrecovered read error", true},
		{"ata1: SATA link down (SStatus 0 SControl 300)", false},
		{"I/O error, dev sr0, sector 0 op 0x0:(READ)", false},
		{"critical target error, dev sda, sector 0 op 0x3:(DISCARD)", false},
		{`audit: apparmor="DENIED" info="label not found" error=-2`, false},
	}
	for _, tt := range tests {
		if got := IsFailure(tt.msg); got != tt.want {
			t.Errorf("IsFailure(%q) = %v, want %v", tt.msg, got, tt.want)
		}
	}
}

func TestApply(t *testing.T) {
	iface := func(class, driver string, modules ...model.ModuleMatch) model.Interface {
		return model.Interface{Name: "1-1:1.0", ClassCode: class, Driver: driver, Candidates: modules}
	}
	pci := func(class, vendor, driver string, log ...string) model.Device {
		d := model.Device{Bus: model.BusPCI, ClassCode: class, VendorID: vendor, Driver: driver}
		for _, m := range log {
			d.Log = append(d.Log, model.LogEntry{Message: m})
		}
		return d
	}
	usb := func(interfaces ...model.Interface) model.Device {
		return model.Device{Bus: model.BusUSB, Driver: "usb", Interfaces: interfaces}
	}
	module := model.ModuleMatch{Name: "m"}
	ok := Facts{LogReadable: true, ModulesKnown: true}
	tests := []struct {
		name  string
		dev   model.Device
		facts Facts
		want  model.Status
	}{
		{"empty device", model.Device{Bus: model.BusPCI}, Facts{}, model.StatusNoDriver},
		{"bound", pci("020000", "10ec", "r8169"), ok, model.StatusOK},
		{"isa bridge", pci("060100", "8086", ""), ok, model.StatusNoDriverNormal},
		{"cardbus", pci("060700", "104c", ""), ok, model.StatusNoDriver},
		{"network bridge with module", model.Device{Bus: model.BusPCI, ClassCode: "068000", Candidates: []model.ModuleMatch{module}}, ok, model.StatusNoDriver},
		{"intel system peripheral", pci("088000", "8086", ""), ok, model.StatusNoDriverNormal},
		{"other system peripheral", pci("088000", "1234", ""), ok, model.StatusNoDriver},
		{"amd dummy", pci("130000", "1022", ""), ok, model.StatusNoDriverNormal},
		{"firmware fallback succeeded", pci("028000", "8086", "iwlwifi",
			"Direct firmware load for iwlwifi-x-a0-47.ucode failed with error -2", "loaded firmware version 1.0 x-a0-46.ucode op_mode m"), ok, model.StatusOK},
		{"same firmware file retried", pci("020000", "1", "d",
			"Direct firmware load for v/a.bin failed with error -2", "Loaded firmware v/a.bin"), ok, model.StatusOK},
		{"another firmware file loaded", pci("020000", "1", "d",
			"Direct firmware load for v/a.bin failed with error -2", "Loaded firmware v/b.bin"), ok, model.StatusError},
		{"success names no file", pci("020000", "1", "d",
			"Direct firmware load for v/a.bin failed with error -2", "firmware loaded successfully"), ok, model.StatusError},
		{"failure after firmware load", pci("028000", "8086", "iwlwifi",
			"loaded firmware version 1", "Microcode SW error timed out"), ok, model.StatusError},
		{"other driver's probe failure", pci("030000", "10de", "nvidia",
			"nouveau 0000:01:00.0: probe with driver nouveau failed with error -12"), ok, model.StatusOK},
		{"old enumeration errors", pci("020000", "1", "d", "x: error -71"), Facts{LogReadable: true, FailuresSince: 1}, model.StatusOK},
		{"sysfs error", pci("020000", "1", "d"), Facts{LogReadable: true, SysfsErrors: []string{"gone"}}, model.StatusError},
		{"usb device driver only", usb(iface("080650", "", module)), ok, model.StatusNoDriver},
		{"usb no interfaces", usb(), ok, model.StatusNoDriver},
		{"usb unauthorized", usb(), Facts{Unauthorized: true}, model.StatusNoDriver},
		{"usb scanner-like vendor only", usb(iface("ff0000", "")), ok, model.StatusNoDriver},
		{"usb smart card", usb(iface("0b0000", "")), ok, model.StatusNoDriverNormal},
		{"usb dfu beside bound", usb(iface("030101", "usbhid"), iface("fe0101", "")), ok, model.StatusOK},
		{"usb partly unbound", usb(iface("030101", "usbhid"), iface("080650", "", module)), ok, model.StatusNoDriver},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Apply(&tt.dev, tt.facts)
			d := tt.dev.Diagnosis
			if d.Status != tt.want || d.Summary == "" || len(d.Reasons) == 0 {
				t.Errorf("diagnosis = %+v, want status %v", d, tt.want)
			}
		})
	}
}

func TestModuleAdvice(t *testing.T) {
	got := moduleAdvice([]model.ModuleMatch{{Name: "a", Builtin: true}, {Name: "b", Loaded: true}}, true)
	if len(got) != 2 {
		t.Errorf("advice = %v", got)
	}
	if got := moduleAdvice(nil, false); len(got) != 1 {
		t.Errorf("advice = %v", got)
	}
}
