package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vpoluyaktov/pci-explorer/internal/ui"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name    string
		args    []string
		uiErr   error
		status  int
		out     string
		errText string
		shown   bool
	}{
		{name: "version", args: []string{"--version"}, out: "pci-explorer dev"},
		{name: "help", args: []string{"--help"}, errText: "-sysroot"},
		{name: "bad flag", args: []string{"--nope"}, status: 2, errText: "nope"},
		{name: "argument", args: []string{"extra"}, status: 2, errText: "unexpected argument"},
		{name: "missing sysroot", args: []string{"--sysroot", dir + "/none"}, status: 1, errText: "sysroot"},
		{name: "sysroot", args: []string{"--sysroot", dir}, shown: true},
		{name: "ui error", uiErr: errors.New("no tty"), status: 1, errText: "no tty", shown: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			shown := false
			status := run(context.Background(), tt.args, &out, &errOut, func(_ context.Context, o ui.Options) error {
				shown = true
				if o.Source == nil || o.Version == "" {
					t.Error("options not wired")
				}
				return tt.uiErr
			})
			if status != tt.status || shown != tt.shown {
				t.Fatalf("status %d shown %v; stderr %q", status, shown, errOut.String())
			}
			if !strings.Contains(out.String(), tt.out) || !strings.Contains(errOut.String(), tt.errText) {
				t.Fatalf("stdout %q stderr %q", out.String(), errOut.String())
			}
		})
	}
}
