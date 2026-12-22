package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/pci-explorer/internal/explain"
	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

type fakeSource struct {
	mu     sync.Mutex
	snap   *model.Snapshot
	err    error
	events chan struct{}
	panics bool
}

func (f *fakeSource) Collect(context.Context) (*model.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.panics {
		panic("boom in collect")
	}
	return f.snap, f.err
}

func (f *fakeSource) Watch(context.Context) (<-chan struct{}, error) {
	if f.events == nil {
		return nil, errors.New("no hotplug")
	}
	return f.events, nil
}

func (f *fakeSource) set(s *model.Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap = s
}

type fakeExplainer struct{}

func (fakeExplainer) Explain(context.Context, model.Device) (string, error) {
	return "Because reasons.\x1b[31m second line\nand more", nil
}

func pciDevice(addr, product string, status model.Status) model.Device {
	return model.Device{
		ID: "pci:" + addr, Bus: model.BusPCI, Address: addr, Product: product,
		Vendor: "AT&T Labs", VendorID: "8086", ProductID: "a0c8",
		Diagnosis: model.Diagnosis{Status: status, Summary: "summary of " + product},
	}
}

func snapshot() *model.Snapshot {
	bridge := pciDevice("0000:00:01.0", "Root Port", model.StatusNoDriverNormal)
	nic := pciDevice("0000:01:00.0", "Network card", model.StatusNoDriver)
	nic.ParentID = bridge.ID
	nic.Candidates = []model.ModuleMatch{{Name: "e1000e", Blacklisted: true, BlacklistSource: "/etc/modprobe.d/x.conf"}}
	gpu := pciDevice("0000:00:02.0", "Graphics", model.StatusOK)
	gpu.Driver = "i915"
	stick := model.Device{
		ID: "usb:1-10", Bus: model.BusUSB, Address: "1-10", Product: "Flash\x1b]0;evil\x07 Disk",
		Diagnosis: model.Diagnosis{Status: model.StatusError, Summary: "errors"},
		Log:       []model.LogEntry{{Time: "12:00", Level: 3, Message: "usb 1-10: device descriptor read/64, error -71"}},
	}
	return &model.Snapshot{
		Devices:    []model.Device{bridge, gpu, nic, stick},
		PortErrors: []model.LogEntry{{Level: 3, Message: "usb 2-1: unable to enumerate USB device"}},
		Log:        model.LogState{Problem: "Permission denied; run with sudo."},
	}
}

type harness struct {
	t      *testing.T
	a      *app
	src    *fakeSource
	cancel context.CancelFunc
}

// start drives the app on a silent screen. vtui's FrameManager is a process
// global, so tests must not run in parallel.
func start(t *testing.T, w, h int, src *fakeSource, explainer explain.Explainer) *harness {
	t.Helper()
	vtui.AppName = appName
	vtui.ConfigDiskLogging(false)
	vtui.CrashDirFull = t.TempDir()
	scr := vtui.NewSilentScreenBuf()
	scr.AllocBuf(w, h)
	vtui.FrameManager.Init(scr)
	ctx, cancel := context.WithCancel(context.Background())
	a := newApp(ctx, Options{Source: src, Explainer: explainer, Version: "test"})
	a.mount(w, h)
	hs := &harness{t: t, a: a, src: src, cancel: cancel}
	t.Cleanup(func() {
		cancel()
		vtui.FrameManager.Shutdown()
		a.wg.Wait()
	})
	a.refresh()
	a.watch()
	hs.waitFor("first snapshot", func() bool { return !a.loading })
	return hs
}

func (h *harness) step() {
	for range 20 {
		vtui.FrameManager.Step(time.Millisecond)
	}
}

func (h *harness) waitFor(what string, done func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.step()
		if done() {
			return
		}
	}
	h.t.Fatalf("timed out waiting for %s\n%s", what, h.screen())
}

func (h *harness) screen() string {
	scr := vtui.FrameManager.Screen()
	var b strings.Builder
	for y := range scr.Height() {
		for x := range scr.Width() {
			b.WriteString(vtui.CellString(scr.GetCell(x, y).Char))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (h *harness) see(want ...string) {
	h.t.Helper()
	got := h.screen()
	for _, w := range want {
		if !strings.Contains(got, w) {
			h.t.Fatalf("screen lacks %q:\n%s", w, got)
		}
	}
}

func (h *harness) send(events ...*vtinput.InputEvent) {
	for _, e := range events {
		vtui.FrameManager.InjectEvents([]*vtinput.InputEvent{e})
		h.step()
	}
}

func (h *harness) key(keys ...uint16) {
	for _, k := range keys {
		h.send(&vtinput.InputEvent{Type: vtinput.KeyEventType, KeyDown: true, VirtualKeyCode: k})
	}
}

func (h *harness) typeText(s string) {
	for _, r := range s {
		h.send(&vtinput.InputEvent{Type: vtinput.KeyEventType, KeyDown: true, Char: r})
	}
}

func (h *harness) click(x, y int) {
	ev := vtinput.InputEvent{
		Type: vtinput.MouseEventType, KeyDown: true, MouseX: int16(x), MouseY: int16(y),
		ButtonState: vtinput.FromLeft1stButtonPressed,
	}
	up := ev
	up.KeyDown = false
	h.send(&ev, &up)
}

// menu picks an item by Alt+title hotkey and item hotkey.
func (h *harness) menu(title, item rune) {
	h.send(&vtinput.InputEvent{Type: vtinput.KeyEventType, KeyDown: true, Char: title, ControlKeyState: vtinput.LeftAltPressed})
	h.typeText(string(item))
}

// find returns the screen position of the first occurrence of s.
func (h *harness) find(s string) (int, int) {
	h.t.Helper()
	for y, line := range strings.Split(h.screen(), "\n") {
		if before, _, ok := strings.Cut(line, s); ok {
			return len([]rune(before)), y
		}
	}
	h.t.Fatalf("%q not on screen:\n%s", s, h.screen())
	return 0, 0
}

func TestInitialScreen(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	h.see("File", "View", "Help", "PCI devices (3, 1 bad)", "USB devices (1, 1 bad)",
		"USB port errors (1)", "?? 01:00.0 Network card", "-- 00:01.0",
		"Kernel log unreadable (try sudo)", "1Help", "2Save", "5Scan", "9Menu", "10Quit")
	if h.a.selected != "usb:1-10" {
		t.Fatalf("selected %q, want the device with errors", h.a.selected)
	}
	h.see("Flash]0;evil Disk", "Status: Kernel errors", "error -71", "KERNEL LOG NOT READABLE")
	if strings.ContainsAny(h.screen(), "\x1b\x07") {
		t.Fatal("control characters reached the screen")
	}
	if strings.Contains(h.screen(), "Device  Help") {
		t.Fatal("Device menu shown without an explainer")
	}
}

func TestSelectionFollowsKeys(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	h.key(vtinput.VK_HOME)
	if h.a.selected != "group:pci" {
		t.Fatalf("Home selected %q", h.a.selected)
	}
	h.see("Overview", "Need attention")
	h.key(vtinput.VK_DOWN, vtinput.VK_DOWN)
	if h.a.selected != "pci:0000:01:00.0" {
		t.Fatalf("Down selected %q", h.a.selected)
	}
	h.see("Network card", "e1000e: not loaded, BLACKLISTED", "AT&T Labs")
	// TreeView does not call OnSelect when Left jumps to the parent.
	h.key(vtinput.VK_LEFT)
	if h.a.selected != "pci:0000:00:01.0" {
		t.Fatalf("Left selected %q", h.a.selected)
	}
	h.see("Root Port")
}

func TestRefreshKeepsSelectionAndExpansion(t *testing.T) {
	src := &fakeSource{snap: snapshot(), events: make(chan struct{})}
	h := start(t, 80, 24, src, nil)
	h.key(vtinput.VK_HOME, vtinput.VK_DOWN, vtinput.VK_LEFT) // collapse the root port
	if strings.Contains(h.screen(), "01:00.0") {
		t.Fatal("child still visible after collapse")
	}
	next := snapshot()
	next.Devices = append([]model.Device{pciDevice("0000:00:00.0", "New host bridge", model.StatusOK)}, next.Devices...)
	src.set(next)
	h.key(vtinput.VK_F5)
	h.waitFor("refresh", func() bool { return strings.Contains(h.screen(), "New host bridge") })
	if h.a.selected != "pci:0000:00:01.0" || strings.Contains(h.screen(), "01:00.0") {
		t.Fatalf("selection %q or collapse lost:\n%s", h.a.selected, h.screen())
	}

	// Hotplug removes the selected device: selection goes to its parent group.
	gone := snapshot()
	gone.Devices = gone.Devices[1:2]
	src.set(gone)
	src.events <- struct{}{}
	h.waitFor("hotplug", func() bool { return strings.Contains(h.screen(), "PCI devices (1)") })
	if h.a.selected != "group:pci" {
		t.Fatalf("selected %q after removal", h.a.selected)
	}
}

func TestCollectionError(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{err: errors.New("sysfs gone")}, nil)
	h.see("COLLECTION FAILED: sysfs gone")
}

func TestDetailsPaneScrolls(t *testing.T) {
	s := snapshot()
	s.Devices[3].Diagnosis.Reasons = []string{strings.Repeat("long words that need wrapping ", 30) + "THEEND"}
	h := start(t, 80, 24, &fakeSource{snap: s}, nil)
	if strings.Contains(h.screen(), "KERNEL LOG NOT") {
		t.Fatal("content should not fit")
	}
	h.key(vtinput.VK_TAB, vtinput.VK_END)
	h.see("KERNEL LOG NOT READABLE")
	h.key(vtinput.VK_HOME)
	h.see("Status: Kernel errors")
	x, y := h.find("Status:")
	h.send(&vtinput.InputEvent{Type: vtinput.MouseEventType, MouseX: int16(x), MouseY: int16(y), WheelDirection: -1, KeyDown: true})
	if h.a.frame.details.top == 0 {
		t.Fatal("wheel did not scroll")
	}
}

func TestMouse(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	x, y := h.find("00:02.0")
	h.click(x, y)
	if h.a.selected != "pci:0000:00:02.0" {
		t.Fatalf("click selected %q", h.a.selected)
	}
	h.see("i915", "built into the kernel")
	x, y = h.find("[-] -- 00:01.0")
	h.click(x, y)
	if h.a.selected != "pci:0000:00:01.0" || strings.Contains(h.screen(), "01:00.0 Network") {
		t.Fatalf("[-] click: selected %q\n%s", h.a.selected, h.screen())
	}
	x, y = h.find("View")
	h.click(x, y)
	h.see("Refresh", "Switch pane")
	x, y = h.find("Switch pane")
	h.click(x, y)
	if !h.a.frame.detailsFocus {
		t.Fatalf("menu item did not run\n%s", h.screen())
	}
}

func TestMenuAndDialogs(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	h.key(vtinput.VK_F9)
	h.see("Export device", "Exit")
	h.key(vtinput.VK_ESCAPE, vtinput.VK_ESCAPE)
	h.key(vtinput.VK_F1)
	h.see("Tree markers")
	h.key(vtinput.VK_ESCAPE)
	if strings.Contains(h.screen(), "Tree markers") {
		t.Fatal("help did not close")
	}
	h.menu('h', 'a')
	h.see("pci-explorer test", "Close")
	h.key(vtinput.VK_ESCAPE)
	h.menu('h', 'w')
	h.see("No collection warnings")
}

func TestExplain(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, fakeExplainer{})
	h.see("Device")
	h.menu('d', 'e')
	h.waitFor("explanation", func() bool { return strings.Contains(h.screen(), "and more") })
	h.see("Because reasons.[31m second line")
}

func TestExport(t *testing.T) {
	t.Chdir(t.TempDir())
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	const name = "pci-explorer-1-10.txt"
	h.key(vtinput.VK_F2)
	h.see("Export device", name)
	h.key(vtinput.VK_RETURN)
	h.see("Diagnostics saved to")
	if data, err := os.ReadFile(name); err != nil || len(data) == 0 {
		t.Fatalf("export: %d bytes, %v", len(data), err)
	}
	h.key(vtinput.VK_RETURN)

	if err := os.WriteFile(name, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.key(vtinput.VK_F2, vtinput.VK_RETURN)
	h.see("already exists")
	h.key(vtinput.VK_ESCAPE)
	if data, _ := os.ReadFile(name); string(data) != "keep me" {
		t.Fatalf("Escape overwrote the file: %q", data)
	}
	h.key(vtinput.VK_F2, vtinput.VK_RETURN)
	x, y := h.find("[ Overwrite ]")
	h.click(x+2, y)
	if data, _ := os.ReadFile(name); string(data) == "keep me" {
		t.Fatalf("file not overwritten\n%s", h.screen())
	}
}

func TestExportTypedPathAndFailure(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	h.key(vtinput.VK_F2)
	h.typeText(filepath.Join("missing", "R&D.txt"))
	h.key(vtinput.VK_RETURN)
	h.see("Export failed", "R&D.txt")
	if strings.Contains(h.screen(), "open pci-explorer-") {
		t.Fatalf("typing did not replace the default name:\n%s", h.screen())
	}
}

func TestResize(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 15}, {30, 8}, {80, 24}} {
		vtui.FrameManager.Resize(size[0], size[1])
		h.step()
		if size[0] < minWidth {
			h.see("Terminal too small")
			continue
		}
		h.see("PCI devices", "Status: Kernel errors")
	}
}

func TestResizeDoesNotLeaveTreeScrolled(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	h.key(vtinput.VK_END)
	vtui.FrameManager.Resize(80, 10)
	h.step()
	vtui.FrameManager.Resize(80, 24)
	h.step()
	h.see("PCI devices")
}

func TestLibraryShortcutsSwallowed(t *testing.T) {
	h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
	ctrlW := &vtinput.InputEvent{Type: vtinput.KeyEventType, KeyDown: true, VirtualKeyCode: vtinput.VK_W, ControlKeyState: vtinput.LeftCtrlPressed}
	h.send(ctrlW)
	h.key(vtinput.VK_F12)
	h.see("PCI devices")
	if !libraryShortcut(ctrlW) || vtui.FrameManager.GetTopFrame() != vtui.Frame(h.a.frame) {
		t.Fatal("library shortcut got through")
	}
}

func TestQuitKeys(t *testing.T) {
	for _, ev := range []vtinput.InputEvent{
		{Type: vtinput.KeyEventType, KeyDown: true, VirtualKeyCode: vtinput.VK_F10},
		{Type: vtinput.KeyEventType, KeyDown: true, VirtualKeyCode: vtinput.VK_C, ControlKeyState: vtinput.LeftCtrlPressed},
	} {
		h := start(t, 80, 24, &fakeSource{snap: snapshot()}, nil)
		h.send(&ev)
		if !vtui.FrameManager.IsShutdown() {
			t.Fatalf("%v did not quit", ev.VirtualKeyCode)
		}
	}
}

func TestPanicInCollectorStopsUI(t *testing.T) {
	src := &fakeSource{snap: snapshot()}
	h := start(t, 80, 24, src, nil)
	src.mu.Lock()
	src.panics = true
	src.mu.Unlock()
	h.key(vtinput.VK_F5)
	h.waitFor("shutdown", vtui.FrameManager.IsShutdown)
	if h.a.fatal == nil || !strings.Contains(h.a.fatal.Error(), "boom in collect") {
		t.Fatalf("fatal = %v", h.a.fatal)
	}
}

func TestRunRejectsBadSetup(t *testing.T) {
	if err := Run(context.Background(), Options{}); err == nil {
		t.Fatal("no source accepted")
	}
}
