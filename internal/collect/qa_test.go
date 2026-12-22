package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vpoluyaktov/pci-explorer/internal/diagnose"
	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// Realistic kernel messages for plug-in failures and for harmless chatter.
func TestKernelMessageClassification(t *testing.T) {
	tests := []struct {
		msg  string
		want bool
	}{
		{"usb 1-4: rejected 1 configuration due to insufficient available bus power", true},
		{"usb 1-4: Not enough bandwidth for new device state.", true},
		{"r8169 0000:01:00.0: Unable to change power state from D3cold to D0, device inaccessible", true},
		{"pci 0000:01:00.0: can't change power state from D3cold to D0 (config space inaccessible)", true},
		{"e1000e 0000:00:19.0 eno1: Detected Hardware Unit Hang:", true},
		{"nvme nvme0: I/O 12 QID 3 timeout, aborting", true},
		{"nvme nvme0: controller is down; will reset: CSTS=0xffffffff, PCI_STATUS=0xffff", true},
		{"nvme nvme0: Device not ready; aborting reset, CSTS=0x1", true},
		{"nvme nvme0: Removing after probe failure status: -19", true},
		{"wlp2s0: authentication with aa:bb:cc:dd:ee:ff timed out", false},
		{"wlp2s0: association with aa:bb:cc:dd:ee:ff timed out", false},
		{"usb 1-4: reset high-speed USB device number 5 using xhci_hcd", false},
		{"pcieport 0000:00:1c.0: PCIe Bus Error: severity=Correctable, type=Physical Layer", false},
		{"r8169 0000:01:00.0: can't disable ASPM; OS doesn't have ASPM control", false},
		{"usb 1-4: string descriptor 0 read error: -22", false},
		{"snd_hda_intel 0000:00:1f.3: azx_get_response timeout, switching to polling mode: last cmd=0x000f0000", false},
	}
	for _, tt := range tests {
		if got := diagnose.IsFailure(tt.msg); got != tt.want {
			t.Errorf("IsFailure(%q) = %v, want %v", tt.msg, got, tt.want)
		}
	}
}

func TestAttributeNVMeControllerName(t *testing.T) {
	disk := &scanned{dev: model.Device{ID: "pci:0000:02:00.0", Bus: model.BusPCI}, drivers: []string{"nvme"}, handles: []string{"nvme0"}}
	other := &scanned{dev: model.Device{ID: "pci:0000:03:00.0", Bus: model.BusPCI}, drivers: []string{"nvme"}, handles: []string{"nvme1"}}
	id, _, _ := newAttribution([]*scanned{disk, other}, &storage{}).owner(0, record{entry: model.LogEntry{Message: "nvme nvme1: I/O 12 QID 3 timeout, aborting"}})
	if id != other.dev.ID {
		t.Errorf("owner = %q, want %q", id, other.dev.ID)
	}
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// A serial adapter grabbed by brltty shows the "usbfs" driver and gets no
// /dev/ttyUSB0, so the OK status needs an explanation.
func TestUsbfsClaimIsExplained(t *testing.T) {
	const dir = "sys/bus/usb/devices/"
	root := writeTree(t, map[string]string{
		dir + "1-2/idVendor":               "1a86",
		dir + "1-2:1.0/bInterfaceClass":    "ff",
		"sys/bus/usb/drivers/usbfs/marker": "",
	})
	if err := os.Symlink("../../../drivers/usbfs", filepath.Join(root, dir+"1-2:1.0/driver")); err != nil {
		t.Fatal(err)
	}
	d := device(t, collect(t, root), "usb:1-2")
	if got := strings.Join(d.Diagnosis.Reasons, "\n"); !strings.Contains(got, "program has claimed") {
		t.Errorf("reasons do not explain usbfs: %q", got)
	}
}

func TestSysrootSymlinksCannotEscape(t *testing.T) {
	root := writeTree(t, map[string]string{"sys/bus/usb/devices/1-1/idVendor": "1a86"})
	outside := writeTree(t, map[string]string{"secret": "TOPSECRET", "kern.log": "Jan  1 00:00:00 h kernel: TOPSECRET\n"})
	if err := os.MkdirAll(filepath.Join(root, "var"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"sys/bus/usb/devices/1-1/serial": filepath.Join(outside, "secret"),
		"var/log":                        outside,
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	snap := collect(t, root)
	if s := fmt.Sprintf("%+v", snap); strings.Contains(s, "TOPSECRET") {
		t.Errorf("content from outside the sysroot: %s", s)
	}
}

// An oversized log must lose its oldest lines, not the newest ones.
func TestHugeKernelLogKeepsNewestLines(t *testing.T) {
	filler := strings.Repeat("Jan  1 00:00:00 h kernel: "+strings.Repeat("x", 1000)+"\n", maxFile/1000)
	root := writeTree(t, map[string]string{
		"sys/bus/usb/devices/1-1/idVendor": "1a86",
		"var/log/kern.log":                 filler + "Jan  1 00:00:01 h kernel: usb 1-1: can't set config #1, error -71\n",
	})
	if d := device(t, collect(t, root), "usb:1-1"); len(d.Log) != 1 {
		t.Errorf("log lines = %d, want the last line of the file", len(d.Log))
	}
}
