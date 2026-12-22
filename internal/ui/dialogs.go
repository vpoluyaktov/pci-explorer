package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
	"github.com/vpoluyaktov/pci-explorer/internal/report"
)

var helpText = []string{
	"Why does my plugged-in device not work?",
	"",
	"Tree markers:",
	"  !!  the kernel reported errors",
	"  ??  no driver, needs attention",
	"  --  no driver, and none is needed",
	"      a driver is bound",
	"",
	"Keys:",
	"  Up/Down      select device, or scroll details",
	"  Left/Right   collapse or expand",
	"  Tab          switch between tree and details",
	"  Enter        open details of a device",
	"  F1           this help",
	"  F2           export the selected device to a text file",
	"  F5           collect again",
	"  F9, Alt+key  menu",
	"  F10, Ctrl+C  quit",
	"",
	"The mouse selects, scrolls, expands with [+] and [-], and works the menu, the key bar and dialogs.",
	"",
	"Reading the kernel log usually needs sudo. Without it, errors cannot be detected and statuses come from sysfs only.",
}

func (a *app) updateMenu() {
	item := func(text, shortcut string, action func()) vtui.MenuItem {
		return vtui.MenuItem{Text: text, Shortcut: shortcut, OnClick: a.safe(action)}
	}
	noDevice := a.frame.tree == nil || a.selectedData().kind != kindDevice
	export := item("&Export device...", "F2", a.export)
	export.Disabled = noDevice

	menus := []vtui.MenuBarItem{
		{Label: "&File", SubItems: []vtui.MenuItem{export, {Separator: true}, item("E&xit", "F10", a.quit)}},
		{Label: "&View", SubItems: []vtui.MenuItem{
			item("&Refresh", "F5", a.refresh),
			item("&Switch pane", "Tab", a.frame.switchPane),
			item("Expand &all", "", a.expandAll),
		}},
	}
	if a.opts.Explainer != nil {
		explainItem := item("&Explain this device", "", a.explain)
		explainItem.Disabled = noDevice
		menus = append(menus, vtui.MenuBarItem{Label: "&Device", SubItems: []vtui.MenuItem{explainItem}})
	}
	menus = append(menus, vtui.MenuBarItem{Label: "&Help", SubItems: []vtui.MenuItem{
		item("&Keys and markers", "F1", a.showHelp),
		item("&Warnings", "", a.showWarnings),
		item("&About", "", a.showAbout),
	}})
	a.menu.Items = menus
}

func (a *app) showHelp() {
	vtui.FrameManager.Push(vtui.NewHelpView(vtui.GlobalHelpEngine, "Contents"))
}

// showText opens a dialog with scrollable, wrapped text and returns its pane.
func (a *app) showText(title string, doc document) *textPane {
	width := min(a.frame.width-4, 74)
	height := min(a.frame.height-4, 18)
	dlg := vtui.NewCenteredDialog(width, height, " "+title+" ")
	dlg.ShowClose = true
	pane := newTextPane(dialogColor)
	pane.SetPosition(dlg.X1+2, dlg.Y1+1, dlg.X2-2, dlg.Y2-3)
	pane.setDocument(doc, false)
	closeButton := vtui.NewButton(dlg.X1+(width-9)/2, dlg.Y2-1, "&Close")
	closeButton.OnClick = a.safe(func() { dlg.SetExitCode(0) })
	dlg.AddItem(pane)
	dlg.AddItem(closeButton)
	vtui.FrameManager.Push(dlg)
	return pane
}

func dialogColor(lineStyle) uint64 { return vtui.Palette[vtui.ColDialogText] }

func (a *app) showWarnings() {
	var d document
	if a.snap != nil {
		logDocument(&d, a.snap.Log)
		for _, w := range a.snap.Warnings {
			d.add(styleWarning, 0, "%s", w)
		}
		if len(a.snap.Warnings) == 0 {
			d.add(styleText, 0, "No collection warnings.")
		}
	}
	if a.collectErr != nil {
		d.add(styleError, 0, "Collection failed: %v", a.collectErr)
	}
	a.showText("Warnings", d)
}

func (a *app) showAbout() {
	var d document
	d.add(styleText, 0, "pci-explorer %s", a.opts.Version)
	d.add(styleText, 0, "Read-only PCI and USB explorer.")
	if a.opts.Sysroot != "" {
		d.add(styleText, 0, "Sysroot: %s", a.opts.Sysroot)
	}
	if a.noHotplug {
		d.add(styleText, 0, "Hotplug detection is unavailable; press F5 to refresh.")
	}
	a.showText("About", d)
}

func (a *app) explain() {
	data := a.selectedData()
	if a.opts.Explainer == nil || data.kind != kindDevice {
		return
	}
	var waiting document
	waiting.add(styleText, 0, "Waiting for the explanation...")
	pane := a.showText("Explain "+sanitize(data.device.Address), waiting)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer a.guardWorker()
		text, err := a.opts.Explainer.Explain(a.ctx, data.device)
		vtui.FrameManager.PostTask(a.safe(func() {
			var d document
			if err != nil {
				d.add(styleError, 0, "No explanation: %v", err)
			} else {
				for _, l := range strings.Split(text, "\n") {
					d.add(styleText, 0, "%s", l)
				}
			}
			pane.setDocument(d, false)
		}))
	}()
}

func (a *app) message(title, text string) {
	vtui.ShowMessage(" "+title+" ", escapeHotkey(text), []string{"&Ok"})
}

// export asks for a file name and writes the selected device's diagnostics.
func (a *app) export() {
	data := a.selectedData()
	if a.snap == nil || data.kind != kindDevice {
		a.message("Export", "Select a device in the tree first.")
		return
	}
	snap, dev := a.snap, data.device
	name := "pci-explorer-" + strings.ReplaceAll(sanitize(dev.Address), "/", "_") + ".txt"
	vtui.InputBox(" Export device ", "Save diagnostics to file:", name, func(path string) {
		defer a.guard()
		a.exportTo(strings.TrimSpace(path), snap, dev, false)
	})
}

func (a *app) exportTo(path string, snap *model.Snapshot, dev model.Device, overwrite bool) {
	if path == "" {
		a.message("Export", "No file name given; nothing was written.")
		return
	}
	err := writeReport(path, snap, dev, overwrite)
	switch {
	case err == nil:
		saved := path
		if abs, absErr := filepath.Abs(path); absErr == nil {
			saved = abs
		}
		a.message("Export", "Diagnostics saved to "+saved)
	case errors.Is(err, fs.ErrExist):
		dlg := vtui.ShowMessageEx(" Confirm ", escapeHotkey(path+" already exists. Overwrite it?"),
			[]string{"&Overwrite", "&Cancel"}, vtui.MessageWarn)
		dlg.OnResult = func(code int) {
			defer a.guard()
			if code == 0 {
				a.exportTo(path, snap, dev, true)
			}
		}
	default:
		a.message("Export failed", err.Error())
	}
}

// writeReport creates path, refusing to replace an existing file unless
// overwrite is set, and never writing to anything but a regular file.
func writeReport(path string, snap *model.Snapshot, dev model.Device, overwrite bool) (err error) {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	if info, statErr := os.Stat(path); statErr == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	file, err := os.OpenFile(path, flags, 0o644) //nolint:gosec // the user names the export file
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return report.Write(file, snap, dev)
}
