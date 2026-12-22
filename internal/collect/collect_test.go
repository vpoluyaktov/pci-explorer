package collect

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

const fixtures = "../../testdata/"

func collect(t *testing.T, root string) *model.Snapshot {
	t.Helper()
	snap, err := New(root).Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func device(t *testing.T, snap *model.Snapshot, id string) model.Device {
	t.Helper()
	i := slices.IndexFunc(snap.Devices, func(d model.Device) bool { return d.ID == id })
	if i < 0 {
		t.Fatalf("no device %s", id)
	}
	return snap.Devices[i]
}

func messages(entries []model.LogEntry) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Message + "\n")
	}
	return b.String()
}

func TestCollectStatuses(t *testing.T) {
	snap := collect(t, fixtures+"sysroot")
	if !snap.Log.Readable || snap.KernelRelease != "6.1.0-test" {
		t.Fatalf("log %+v release %q", snap.Log, snap.KernelRelease)
	}
	tests := []struct {
		id     string
		status model.Status
		reason string
	}{
		{"pci:0000:00:00.0", model.StatusNoDriverNormal, "bridges"},
		{"pci:0000:00:02.0", model.StatusNoDriverNormal, "SRAM"},
		{"pci:0000:00:04.0", model.StatusNoDriver, "nouveau matches but is blacklisted in /etc/modprobe.d/blacklist.conf"},
		{"pci:0000:00:05.0", model.StatusNoDriver, "sudo modprobe tg3"},
		{"pci:0000:00:06.0", model.StatusNoDriver, "No module in the installed kernel"},
		{"pci:0000:00:07.0", model.StatusError, "firmware"},
		{"pci:0000:00:14.0", model.StatusOK, ""},
		{"pci:0000:00:17.0", model.StatusError, "disk or port behind"},
		{"pci:0000:00:1c.0", model.StatusOK, ""},
		{"pci:0000:01:00.0", model.StatusOK, ""},
		{"usb:1-1", model.StatusOK, ""},
		{"usb:1-1.2", model.StatusOK, ""},
		{"usb:1-3", model.StatusError, "disk or port behind"},
		{"usb:1-10", model.StatusOK, "Vendor-specific interface 1-10:1.1"},
		{"usb:usb1", model.StatusOK, ""},
	}
	if len(snap.Devices) != len(tests) {
		t.Errorf("got %d devices, want %d", len(snap.Devices), len(tests))
	}
	for i, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			d := device(t, snap, tt.id)
			if d.Diagnosis.Status != tt.status {
				t.Errorf("status = %v, want %v (%v)", d.Diagnosis.Status, tt.status, d.Diagnosis.Reasons)
			}
			if got := strings.Join(d.Diagnosis.Reasons, "\n"); !strings.Contains(got, tt.reason) {
				t.Errorf("reasons %q lack %q", got, tt.reason)
			}
			if i < len(snap.Devices) && snap.Devices[i].ID != tt.id {
				t.Errorf("order: position %d is %s", i, snap.Devices[i].ID)
			}
		})
	}
}

func TestCollectDetails(t *testing.T) {
	snap := collect(t, fixtures+"sysroot")
	eth := device(t, snap, "pci:0000:01:00.0")
	if eth.ParentID != "pci:0000:00:1c.0" || eth.Driver != "e1000e" || !slices.Equal(eth.Modules, []string{"e1000e"}) ||
		eth.Speed != "2.5 GT/s PCIe x1" || eth.Vendor != "Intel Corporation" || eth.ClassName != "Ethernet controller" {
		t.Errorf("ethernet = %+v", eth)
	}
	if !strings.Contains(messages(eth.Log), "Link is Up") {
		t.Error("ethernet log line missing")
	}
	if bridge := device(t, snap, "pci:0000:00:1c.0"); len(bridge.Modules) != 0 {
		t.Errorf("built-in driver modules = %v", bridge.Modules)
	}
	for id, parent := range map[string]string{"usb:usb1": "", "usb:1-1": "usb:usb1", "usb:1-1.2": "usb:1-1", "usb:1-10": "usb:usb1"} {
		if got := device(t, snap, id).ParentID; got != parent {
			t.Errorf("%s parent = %q, want %q", id, got, parent)
		}
	}
	combo := device(t, snap, "usb:1-10")
	if combo.Vendor != "Acme[31m" || combo.Product != "Combo Gadget" || combo.Location != "bus 001 device 004" || len(combo.Interfaces) != 2 {
		t.Errorf("composite = %+v", combo)
	}
	for _, other := range []string{"usb:1-1", "usb:1-1.2"} {
		if log := messages(device(t, snap, other).Log); strings.Contains(log, "error") {
			t.Errorf("%s got another device's errors: %s", other, log)
		}
	}
	ports := messages(snap.PortErrors)
	for _, want := range []string{"usb 1-2: device not accepting address", "usb1-port2: unable to enumerate", "on port 4"} {
		if !strings.Contains(ports, want) {
			t.Errorf("port errors lack %q: %s", want, ports)
		}
	}
	if strings.Contains(ports, "1-10") || strings.Contains(ports, "new full-speed") {
		t.Errorf("unexpected port errors: %s", ports)
	}
}

func TestCollectUnreadableLog(t *testing.T) {
	snap := collect(t, fixtures+"nolog")
	if snap.Log.Readable || !strings.Contains(snap.Log.Problem, "sudo") {
		t.Fatalf("log = %+v", snap.Log)
	}
	d := device(t, snap, "pci:0000:00:03.0")
	if d.Diagnosis.Status != model.StatusNoDriver || !strings.Contains(strings.Join(d.Diagnosis.Reasons, " "), "could not be checked") {
		t.Errorf("diagnosis = %+v", d.Diagnosis)
	}
}

func TestSysrootCannotEscape(t *testing.T) {
	host := t.TempDir()
	root := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	write(host+"/secret", "2030-01-01T00:00:00+00:00 h kernel: usb 1-2: device descriptor read/64, error -71\n")
	write(host+"/dev/vendor", "0xbeef\n")
	rel, err := filepath.Rel(root+"/var/log", host+"/secret")
	if err != nil {
		t.Fatal(err)
	}
	link(rel, root+"/var/log/kern.log")
	link(host+"/secret", root+"/proc/sys/kernel/osrelease")
	link(host+"/dev", root+"/sys/bus/pci/devices/0000:00:01.0")
	// A FIFO must not stall collection.
	if err := syscall.Mkfifo(root+"/proc/modules", 0o600); err != nil {
		t.Fatal(err)
	}

	snap := collect(t, root)
	if snap.Log.Readable || len(snap.PortErrors) != 0 || snap.KernelRelease != "" {
		t.Errorf("read outside the root: %+v", snap)
	}
	if d := device(t, snap, "pci:0000:00:01.0"); d.VendorID != "" {
		t.Errorf("vendor read outside the root: %q", d.VendorID)
	}
	if len(snap.Warnings) == 0 {
		t.Error("want warnings")
	}
}

func TestCollectErrors(t *testing.T) {
	for name, root := range map[string]string{"missing root": "/nonexistent-root", "empty root": t.TempDir()} {
		if _, err := New(root).Collect(context.Background()); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(fixtures + "sysroot").Collect(ctx); err == nil {
		t.Error("cancelled context: want error")
	}
	if _, err := New(fixtures + "sysroot").Watch(context.Background()); err == nil {
		t.Error("Watch on a sysroot: want error")
	}
}

func TestLogParsing(t *testing.T) {
	rec, uptime, ok := parseKmsg("3,10,2500000,-;usb 1-2: bad\x1b\n SUBSYSTEM=usb\n DEVICE=+usb:1-2\n")
	if !ok || uptime != 2500*time.Millisecond || rec.entry.Level != 3 || rec.entry.Message != "usb 1-2: bad" || rec.device != "+usb:1-2" {
		t.Errorf("kmsg = %+v %v %v", rec, uptime, ok)
	}
	for _, bad := range []string{"", "garbage", "30,1,1,-;from user space"} {
		if _, _, ok := parseKmsg(bad); ok {
			t.Errorf("parseKmsg(%q) accepted", bad)
		}
	}
	log, err := parseJournal(strings.NewReader(`{"MESSAGE":"a","PRIORITY":"4","SYSLOG_FACILITY":"0","__MONOTONIC_TIMESTAMP":"60000000","_KERNEL_DEVICE":"+pci:0000:00:01.0"}
{"MESSAGE":"from a daemon","SYSLOG_FACILITY":"3"}
{"MESSAGE":[1,2]}
`))
	if err != nil || len(log.records) != 1 || log.startsAt != time.Minute || log.records[0].entry.Level != 4 {
		t.Errorf("journal = %+v %v", log, err)
	}
	if _, err := parseJournal(strings.NewReader("not json\n")); err == nil {
		t.Error("want parse error")
	}
	stale := sandboxLog(t, "2001-01-01T00:00:00+00:00 h kernel: old\n2030-01-01T00:00:00+00:00 h kernel: [   1.5] new\n")
	got, err := readLogFile(stale, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(got.records) != 1 || got.records[0].entry.Message != "new" {
		t.Errorf("kern.log = %+v %v", got.records, err)
	}
}

func sandboxLog(t *testing.T, content string) rootFS {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/var/log", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/var/log/kern.log", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := (&Collector{root: dir}).open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func TestAttribution(t *testing.T) {
	dev := func(id string, handles []string, drivers ...string) *scanned {
		return &scanned{dev: model.Device{ID: id}, handles: handles, drivers: drivers}
	}
	a := newAttribution([]*scanned{
		dev("pci:0000:04:00.0", []string{"phy0"}, "ath9k"),
		dev("pci:0000:01:00.0", []string{"enp1s0"}, "r8169"),
		dev("pci:0000:02:00.0", []string{"enp2s0"}, "igb"),
		dev("pci:0000:03:00.0", nil, "igb"),
		dev("usb:1-14", []string{"hci0"}, "btusb"),
	}, &storage{})
	tests := []struct{ msg, hint, want string }{
		{"usb 1-1: error", "", "usb:1-1"},
		{"usb 1-10: error", "", "usb:1-10"},
		{"usb 1-1.2: error", "", "usb:1-1.2"},
		{"usbhid 1-1:1.0: can't add hid device: -110", "", "usb:1-1"},
		{"usb-storage 1-4:1.0: USB Mass Storage device detected", "", "usb:1-4"},
		{"hub 1-0:1.0: USB hub found", "", "usb:usb1"},
		{"usb usb2-port3: over-current condition", "", "usb:2-3"},
		{"usb 1-1-port2: cannot reset", "", "usb:1-1.2"},
		{"hub 1-1.4:1.0: unable to enumerate USB device on port 2", "", "usb:1-1.4.2"},
		{"r8169 0000:01:00.0 enp1s0: Link is Up", "", "pci:0000:01:00.0"},
		{"pci 0000:02:00.0: BAR 0: assigned", "", "pci:0000:02:00.0"},
		{"enp2s0: renamed", "", "pci:0000:02:00.0"},
		{"NETDEV WATCHDOG: enp1s0 (r8169): transmit queue 0 timed out", "", "pci:0000:01:00.0"},
		{"Bluetooth: hci0: Failed to load firmware", "", "usb:1-14"},
		{"r8169: something", "", "pci:0000:01:00.0"},
		{"igb: ambiguous between two devices", "", ""},
		{"something 0000:01:00.0 mentioned later: x y", "+pci:0000:03:00.0", "pci:0000:03:00.0"},
		{"EXT4-fs (loop0): mounted", "", ""},
		{"ieee80211 phy0: Hardware restart was requested", "", "pci:0000:04:00.0"},
		{"ieee80211 phy1: unknown radio", "", ""},
	}
	for _, tt := range tests {
		id, _, _ := a.owner(0, record{entry: model.LogEntry{Message: tt.msg}, device: tt.hint})
		if id != tt.want {
			t.Errorf("owner(%q) = %q, want %q", tt.msg, id, tt.want)
		}
	}
}

func TestReplugDropsOldErrors(t *testing.T) {
	var records []record
	for _, m := range []string{
		"usb 1-2: device descriptor read/64, error -71",
		"usb 1-2: New USB device found, idVendor=1234",
		"usb 1-2: USB disconnect, device number 3",
		"usb 1-3: device descriptor read/64, error -71",
		"usb 1-3: New USB device found, idVendor=1234",
	} {
		records = append(records, record{entry: model.LogEntry{Message: m}})
	}
	found := attribute([]*scanned{{dev: model.Device{ID: "usb:1-3"}}}, &storage{}, records)
	logs, ports := found.logs, found.portErrors
	if len(ports) != 0 {
		t.Errorf("port errors = %v", ports)
	}
	if h := logs["usb:1-3"]; h == nil || h.since != 1 || len(h.entries) != 2 {
		t.Errorf("history = %+v", h)
	}
}

func TestNaturalOrder(t *testing.T) {
	got := []string{"1-10", "usb1", "1-2", "1-1.10", "1-1.2", "1-1"}
	slices.SortFunc(got, naturalCompare)
	want := []string{"1-1", "1-1.2", "1-1.10", "1-2", "1-10", "usb1"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v", got)
	}
}

func TestDebounceAndEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in, out := make(chan struct{}), make(chan struct{}, 1)
	go debounceEvents(ctx, in, out, 20*time.Millisecond)
	for range 5 {
		in <- struct{}{}
	}
	<-out
	select {
	case <-out:
		t.Error("burst produced two values")
	case <-time.After(60 * time.Millisecond):
	}
	if !relevantEvent([]byte("add@/x\x00SUBSYSTEM=usb\x00")) || relevantEvent([]byte("add@/x\x00SUBSYSTEM=block\x00")) {
		t.Error("subsystem filter wrong")
	}
}

func TestDiskAttribution(t *testing.T) {
	st := &storage{
		hosts: map[string]string{"0": "pci:0000:00:17.0", "6": "usb:1-3"},
		ports: map[string]string{"ata1": "pci:0000:00:17.0"},
		disks: map[string]disk{
			"sda":     {owner: "pci:0000:00:17.0", host: "0", hctl: "0:0:0:0"},
			"sdb":     {owner: "usb:1-3", host: "6", hctl: "6:0:0:0"},
			"sdc":     {owner: "pci:0000:00:17.0", host: "0", hctl: "0:0:1:0"},
			"nvme0n1": {owner: "pci:0000:02:00.0"},
		},
	}
	tests := []struct {
		msg, want string
		isDisk    bool
	}{
		// Before the present host 6 and disk sdc existed.
		{"I/O error, dev sdb, sector 0", "", true},
		{"sd 6:0:0:0: [sdd] tag#0 I/O error", "", true},
		{"sd 7:0:0:0: [sdc] Attached SCSI disk", "", true},
		{"scsi host6: usb-storage 1-3:1.0", "usb:1-3", true},
		{"sd 6:0:0:0: [sdb] tag#0 FAILED Result", "usb:1-3", true},
		{"I/O error, dev sdb, sector 0", "usb:1-3", true},
		{"Buffer I/O error on dev sdb1, logical block 0", "usb:1-3", true},
		{"EXT4-fs error (device sda2): bad block", "pci:0000:00:17.0", true},
		{"I/O error, dev sdc, sector 0", "pci:0000:00:17.0", true},
		{"ata1.00: failed command: READ", "pci:0000:00:17.0", true},
		{"ata9: COMRESET failed", "", true},
		{"I/O error, dev nvme0n1, sector 0", "pci:0000:02:00.0", true},
		{"I/O error, dev sdz, sector 0", "", true},
		{"I/O error, dev loop0, sector 0", "", false},
		{"usb 1-3: USB disconnect", "", false},
	}
	var records []record
	for _, tt := range tests {
		records = append(records, record{entry: model.LogEntry{Message: tt.msg}})
	}
	st.index(records)
	for i, tt := range tests {
		id, isDisk := st.owner(i, tt.msg)
		if id != tt.want || isDisk != tt.isDisk {
			t.Errorf("owner(%q) = %q %v, want %q %v", tt.msg, id, isDisk, tt.want, tt.isDisk)
		}
	}
}

func TestLostDiskErrorsWarn(t *testing.T) {
	snap := collect(t, fixtures+"sysroot")
	got := strings.Join(snap.Warnings, "\n")
	if !strings.Contains(got, "2 disk error line(s)") || !strings.Contains(got, "dev sdz") {
		t.Errorf("warnings = %q", got)
	}
	if log := messages(device(t, snap, "usb:1-3").Log); strings.Contains(log, "sector 0 op") || !strings.Contains(log, "sector 2048") {
		t.Errorf("usb disk log = %q", log)
	}
}
