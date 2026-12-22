package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestPrivateCrashDir(t *testing.T) {
	base := t.TempDir()
	dir, err := privateCrashDir(base)
	if err != nil || dir != filepath.Join(base, appName, "crashes") || mode(t, dir) != 0o700 {
		t.Fatalf("dir %q, %v", dir, err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // loosened on purpose
		t.Fatal(err)
	}
	if _, err := privateCrashDir(base); err != nil || mode(t, dir) != 0o700 {
		t.Fatalf("existing directory not tightened: %v", err)
	}

	linked := t.TempDir()
	if err := os.MkdirAll(filepath.Join(linked, appName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(linked, appName, "crashes")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{linked, "", "relative"} {
		if dir, err := privateCrashDir(bad); err == nil {
			t.Errorf("base %q accepted: %s", bad, dir)
		}
	}
}

func TestCacheBase(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	if got := cacheBase(os.Geteuid()); got != cache {
		t.Fatalf("own cache: %q", got)
	}
	if got := cacheBase(os.Geteuid() + 1); got == cache {
		t.Fatal("used a cache directory owned by another user")
	}
}

func TestSetupVTUIFallsBackToTemp(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", blocked)
	t.Setenv("TMPDIR", t.TempDir())
	cleanup, err := setupVTUI()
	if err != nil {
		t.Fatal(err)
	}
	dir := vtui.CrashDirFull
	if !strings.HasPrefix(dir, os.TempDir()) || mode(t, dir) != 0o700 {
		t.Fatalf("fallback %q", dir)
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("empty fallback left behind: %v", err)
	}
}

type panicFrame struct{ *mainFrame }

// ProcessKey ignores the focus event Push sends and panics on the key press.
func (panicFrame) ProcessKey(e *vtinput.InputEvent) bool {
	if e.KeyDown {
		panic("forced vtui panic")
	}
	return false
}

// A panic vtui catches itself exits the process, so it runs in a child.
func TestVTUIPanicKeepsStack(t *testing.T) {
	const child = "PCIEXPLORER_PANIC_CHILD"
	if os.Getenv(child) != "" {
		if _, err := setupVTUI(); err != nil {
			t.Fatal(err)
		}
		scr := vtui.NewSilentScreenBuf()
		scr.AllocBuf(80, 24)
		vtui.FrameManager.Init(scr)
		vtui.FrameManager.Push(panicFrame{newMainFrame(newApp(t.Context(), Options{}))})
		vtui.FrameManager.InjectEvents([]*vtinput.InputEvent{{Type: vtinput.KeyEventType, KeyDown: true}})
		time.AfterFunc(5*time.Second, vtui.FrameManager.Shutdown)
		vtui.FrameManager.Run()
		return
	}
	cache := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestVTUIPanicKeepsStack$") //nolint:gosec // this test binary
	cmd.Env = append(os.Environ(), child+"=1", "XDG_CACHE_HOME="+cache)
	out, err := cmd.CombinedOutput()
	reports, globErr := filepath.Glob(filepath.Join(cache, appName, "crashes", "crash_*.log"))
	if err == nil || globErr != nil || len(reports) != 1 || !strings.Contains(string(out), reports[0]) {
		t.Fatalf("err %v, reports %v, output:\n%s", err, reports, out)
	}
	data, err := os.ReadFile(reports[0])
	if err != nil || !strings.Contains(string(data), "panicFrame.ProcessKey") {
		t.Fatalf("report lacks the stack: %v\n%s", err, data)
	}
}

func TestLongNameKeepsStatusVisible(t *testing.T) {
	long := strings.Repeat("Very Long Name ", 200) + "TAIL"
	dev := pciDevice("0000:00:02.0", long, model.StatusNoDriver)
	h := start(t, 80, 24, &fakeSource{snap: &model.Snapshot{Devices: []model.Device{dev}}}, nil)
	h.see("Status: No driver", "...")
	full := false
	for _, l := range deviceDocument(dev, model.LogState{}) {
		full = full || strings.Contains(l.text, "TAIL")
	}
	if !full {
		t.Fatal("full name missing from details")
	}
	h.key(vtinput.VK_HOME)
	h.see("Need attention", "...")
}
