// Package ui is the vtui front end of pci-explorer.
package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"
	"golang.org/x/term"

	"github.com/vpoluyaktov/pci-explorer/internal/explain"
	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// Source provides device snapshots and hotplug notifications.
type Source interface {
	Collect(ctx context.Context) (*model.Snapshot, error)
	Watch(ctx context.Context) (<-chan struct{}, error)
}

// Options configures Run.
type Options struct {
	Source    Source
	Explainer explain.Explainer // nil: no AI menu item
	Sysroot   string            // shown in the UI when set
	Version   string
}

// Run shows the UI until the user quits or ctx is cancelled. The terminal is
// restored before it returns.
func Run(ctx context.Context, opts Options) (err error) {
	if opts.Source == nil {
		return errors.New("ui: no device source")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("ui: standard input and output must be a terminal")
	}
	noDiskWrites()

	restore, err := vtui.PrepareTerminal()
	if err != nil {
		return fmt.Errorf("ui: prepare terminal: %w", err)
	}
	defer restore()

	width, height, err := vtui.GetTerminalSize()
	if err != nil || width <= 0 || height <= 0 {
		width, height = 80, 24
	}
	scr := vtui.NewScreenBuf()
	scr.AllocBuf(width, height)
	vtui.FrameManager.Init(scr)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	a := newApp(ctx, opts)
	defer func() {
		cancel()
		a.waitWorkers(time.Second)
		if a.fatal != nil {
			err = a.fatal
		}
	}()
	a.mount(width, height)

	stop := context.AfterFunc(ctx, func() {
		vtui.FrameManager.PostTask(a.quit)
	})
	defer stop()

	a.refresh()
	a.watch()
	vtui.FrameManager.Run(vtinput.NewReader(os.Stdin, false))
	return nil
}

// waitWorkers gives background goroutines a bounded time to stop: a read from
// a broken device can hang, and that must not stop the program from exiting.
func (a *app) waitWorkers(limit time.Duration) {
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// noDiskWrites stops vtui from creating debug logs and crash reports: the only
// file this program may create is a user-requested export.
func noDiskWrites() {
	vtui.AppName = "pci-explorer"
	vtui.ConfigDiskLogging(false)
	vtui.CrashDirFull = os.DevNull + "/crashes"
}

func (a *app) quit() { vtui.FrameManager.Shutdown() }

// fail records the first fatal error and stops the UI.
func (a *app) fail(err error) {
	if a.fatal == nil {
		a.fatal = err
	}
	a.quit()
}

// guard turns a panic in UI code into an error returned by Run, after the
// terminal is restored. It must be deferred directly.
func (a *app) guard() {
	if r := recover(); r != nil {
		a.fail(fmt.Errorf("ui: panic: %v\n%s", r, debug.Stack()))
	}
}

func (a *app) safe(f func()) func() {
	return func() {
		defer a.guard()
		f()
	}
}
