package collect

import (
	"context"
	"os"
	"testing"
)

// TestLive collects from the machine running the tests. It only reads, and is
// opt-in: PCI_EXPLORER_LIVE=1 go test -v -run Live ./internal/collect
func TestLive(t *testing.T) {
	if os.Getenv("PCI_EXPLORER_LIVE") == "" {
		t.Skip("set PCI_EXPLORER_LIVE=1 to collect from this machine")
	}
	snap, err := New("").Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("kernel %s, log %q readable=%v, port errors %d", snap.KernelRelease, snap.Log.Source, snap.Log.Readable, len(snap.PortErrors))
	for _, w := range snap.Warnings {
		t.Log("warning:", w)
	}
	for _, d := range snap.Devices {
		t.Logf("%-18s %-18s driver=%s modules=%v %s %s", d.ID, d.Diagnosis.Status, d.Driver, d.Modules, d.Vendor, d.Product)
	}
}
