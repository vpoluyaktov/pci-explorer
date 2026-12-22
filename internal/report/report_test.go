package report

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWrite(t *testing.T) {
	snap := &model.Snapshot{
		Log:      model.LogState{Source: "/dev/kmsg", Readable: true},
		Taken:    time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC),
		Warnings: []string{"a warning"},
	}
	dev := model.Device{
		ID: "usb:1-2", Bus: model.BusUSB, Address: "1-2", VendorID: "1234", Product: "Evil\x1b]0;x\x07",
		Interfaces: []model.Interface{{Name: "1-2:1.0", Candidates: []model.ModuleMatch{{Name: "acme", Blacklisted: true, BlacklistSource: "/etc/modprobe.d/a.conf"}}}},
		Log:        []model.LogEntry{{Time: "[1.0]", Message: "usb 1-2: bad\x1b[2J"}},
		Diagnosis:  model.Diagnosis{Status: model.StatusNoDriver, Summary: "s", Reasons: []string{"r"}},
	}
	var b strings.Builder
	if err := Write(&b, snap, dev); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"usb:1-2", "Status: No driver", "Matching module: acme (not loaded, blacklisted in /etc/modprobe.d/a.conf)", "usb 1-2: bad[2J", "a warning"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Error("control characters in output")
	}

	snap.Log = model.LogState{Problem: "run with sudo"}
	b.Reset()
	if err := Write(&b, snap, dev); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Not readable: run with sudo") {
		t.Error("unreadable log not reported")
	}
	if err := Write(failWriter{}, snap, dev); err == nil {
		t.Error("want write error")
	}
	if err := Write(&b, nil, dev); err == nil {
		t.Error("want error for nil snapshot")
	}
}
