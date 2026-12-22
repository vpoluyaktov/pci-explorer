package ui

import (
	"strings"

	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"
)

const (
	minWidth  = 40
	minHeight = 10
)

func join(parts []string) string { return strings.Join(parts, " | ") }

func color(s lineStyle) uint64 {
	background := vtui.Palette[vtui.ColTableText]
	switch s {
	case styleHeading:
		return vtui.Palette[vtui.ColTableColumnTitle]
	case styleError:
		return vtui.SetRGBBoth(0, 0xFFFFFF, 0xAA0000)
	case styleWarning:
		return vtui.SetRGBBoth(0, 0x000000, 0xFFCC00)
	case styleOK:
		return vtui.SetRGBBoth(0, 0x55FF55, vtui.GetRGBBack(background))
	}
	return background
}

// mainFrame is the two-pane screen: device tree left, details right.
type mainFrame struct {
	vtui.BaseFrame
	app          *app
	tree         *vtui.TreeView
	details      *textPane
	title        string
	detailsFocus bool
	width        int
	height       int
	treeWidth    int
	capture      func(*vtinput.InputEvent) bool
}

func newMainFrame(a *app) *mainFrame {
	root := buildTree(nil)
	f := &mainFrame{app: a, tree: vtui.NewTreeView(0, 0, 10, 5, root), details: newTextPane(color), title: "Details"}
	f.tree.ShowRoot = false
	f.tree.Flatten()
	return f
}

func (f *mainFrame) tooSmall() bool { return f.width < minWidth || f.height < minHeight }

// ResizeConsole lays out the panes: row 0 menu, row 1 banner, last row keys.
func (f *mainFrame) ResizeConsole(w, h int) {
	defer f.app.guard()
	f.width, f.height = w, h
	f.SetPosition(0, 0, w-1, h-1)
	if f.tooSmall() {
		return
	}
	f.treeWidth = max(24, min(w*42/100, 56))
	f.tree.SetPosition(1, 3, f.treeWidth-2, h-3)
	// TreeView keeps its scroll offset when the view grows, leaving empty rows.
	f.tree.TopPos = max(0, min(f.tree.TopPos, f.tree.ItemCount-f.tree.ViewHeight))
	f.tree.EnsureVisible()
	f.details.SetPosition(f.treeWidth+2, 3, w-2, h-3)
}

func (f *mainFrame) pane(scr *vtui.ScreenBuf, x1, x2 int, title string, focused bool) {
	p := vtui.NewPainter(scr)
	box, boxType := vtui.Palette[vtui.ColTableBox], vtui.SingleBox
	titleColor := vtui.Palette[vtui.ColTableTitle]
	if focused {
		boxType, titleColor = vtui.DoubleBox, vtui.Palette[vtui.ColTableSelectedText]
	}
	p.Fill(x1, 2, x2, f.height-2, ' ', vtui.Palette[vtui.ColTableText])
	p.DrawBox(x1, 2, x2, f.height-2, box, boxType)
	p.DrawTitle(x1, 2, x2, " "+title+" ", titleColor)
}

func (f *mainFrame) Show(scr *vtui.ScreenBuf) {
	defer f.app.guard()
	f.ScreenObject.Show(scr)
	if f.tooSmall() {
		scr.FillRect(0, 0, f.width-1, f.height-1, ' ', color(styleText))
		for i, s := range vtui.WrapText("Terminal too small. Enlarge it, or press F10 to quit.", max(1, f.width)) {
			scr.Write(0, i, vtui.StringToCharInfo(s, color(styleWarning)))
		}
		return
	}
	banner, style := f.app.banner()
	scr.FillRect(0, 1, f.width-1, 1, ' ', color(style))
	scr.Write(1, 1, vtui.StringToCharInfo(vtui.TruncateString(banner, f.width-2, "..."), color(style)))

	f.pane(scr, 0, f.treeWidth-1, "Devices", !f.detailsFocus)
	f.pane(scr, f.treeWidth, f.width-1, f.title, f.detailsFocus)
	f.tree.SetFocus(!f.detailsFocus)
	f.tree.Show(scr)
	f.details.Show(scr)
	f.app.menu.Show(scr)
}

func (f *mainFrame) switchPane() { f.detailsFocus = !f.detailsFocus }

func ctrlPressed(e *vtinput.InputEvent) bool {
	return e.ControlKeyState&(vtinput.LeftCtrlPressed|vtinput.RightCtrlPressed) != 0
}

func altPressed(e *vtinput.InputEvent) bool {
	return e.ControlKeyState&(vtinput.LeftAltPressed|vtinput.RightAltPressed) != 0
}

// libraryShortcut reports vtui's built-in global shortcuts that make no sense
// here: close or clone workspace, window list, screen dump to the home directory.
func libraryShortcut(e *vtinput.InputEvent) bool {
	if e.Type == vtinput.MouseEventType {
		return e.ButtonState == vtinput.RightmostButtonPressed && ctrlPressed(e) && altPressed(e)
	}
	if e.Type != vtinput.KeyEventType {
		return false
	}
	if e.VirtualKeyCode == vtinput.VK_F12 {
		return true
	}
	if !ctrlPressed(e) {
		return false
	}
	switch e.VirtualKeyCode {
	case vtinput.VK_W, vtinput.VK_N, vtinput.VK_TAB:
		return true
	case vtinput.VK_P:
		return e.ControlKeyState&vtinput.ShiftPressed != 0
	}
	return false
}

func (f *mainFrame) ProcessKey(e *vtinput.InputEvent) (handled bool) {
	defer f.app.guard()
	if e.Type != vtinput.KeyEventType || !e.KeyDown {
		return false
	}
	if libraryShortcut(e) {
		return true
	}
	if ctrlPressed(e) && e.VirtualKeyCode == vtinput.VK_C {
		f.app.quit()
		return true
	}
	// Leave F9 and Alt+letter to vtui, which opens the menu bar with them.
	if altPressed(e) {
		return false
	}
	switch e.VirtualKeyCode {
	case vtinput.VK_F1:
		f.app.showHelp()
	case vtinput.VK_F2:
		f.app.export()
	case vtinput.VK_F5:
		f.app.refresh()
	case vtinput.VK_F9:
		return false
	case vtinput.VK_F10:
		f.app.quit()
	case vtinput.VK_TAB:
		f.switchPane()
	default:
		return f.paneKey(e)
	}
	return true
}

func (f *mainFrame) paneKey(e *vtinput.InputEvent) bool {
	if f.tooSmall() {
		return false
	}
	if f.detailsFocus {
		return f.details.ProcessKey(e)
	}
	if n := f.app.selectedNode(); e.VirtualKeyCode == vtinput.VK_RETURN && n != nil && len(n.Children) == 0 {
		f.detailsFocus = true
		return true
	}
	handled := f.tree.ProcessKey(e)
	f.app.syncSelection()
	return handled
}

func (f *mainFrame) ProcessMouse(e *vtinput.InputEvent) (handled bool) {
	defer f.app.guard()
	if f.tooSmall() {
		return false
	}
	if f.capture != nil {
		f.capture(e)
		if vtui.IsMouseRelease(e) {
			f.capture = nil
		}
		f.app.syncSelection()
		return true
	}
	x, y := int(e.MouseX), int(e.MouseY)
	if y < 2 || y > f.height-2 {
		return false
	}
	inDetails := x >= f.treeWidth
	if vtui.IsMousePress(e) {
		f.detailsFocus = inDetails
	}
	target := f.tree.ProcessMouse
	if inDetails {
		target = f.details.ProcessMouse
	}
	handled = target(e)
	if handled && vtui.IsMousePress(e) {
		f.capture = target
	}
	f.app.syncSelection()
	return handled || vtui.IsMousePress(e)
}

func (f *mainFrame) GetType() vtui.FrameType { return vtui.TypeUser }

func (f *mainFrame) HandleCommand(cmd int, args any) bool {
	if cmd == vtui.CmQuit {
		f.app.quit()
		return true
	}
	return false
}

func (f *mainFrame) HandleBroadcast(int, any) bool { return false }

func (f *mainFrame) Valid(int) bool { return true }

func (f *mainFrame) GetKeyLabels() *vtui.KeySet {
	// Slots are width/12 cells, so at 80 columns a label has four.
	return &vtui.KeySet{Normal: vtui.KeyBarLabels{
		0: "Help", 1: "Save", 4: "Scan", 8: "Menu", 9: "Quit",
	}}
}

// mount builds the frames and global bars on an initialised FrameManager.
func (a *app) mount(width, height int) {
	fm := vtui.FrameManager
	a.frame = newMainFrame(a)

	a.menu = vtui.NewMenuBar(nil)
	a.menu.SetOwner(a.frame)
	a.menu.SetPosition(0, 0, width-1, 0)
	a.menu.SetVisible(true)
	fm.MenuBar = a.menu
	a.updateMenu()

	keys := vtui.NewKeyBar()
	keys.SetPosition(0, height-1, width-1, height-1)
	keys.SetVisible(true)
	fm.KeyBar = keys

	fm.OnRender = fixQuitLabel
	fm.EventFilter = libraryShortcut

	help := vtui.NewHelpEngine(nil)
	help.AddTopic(&vtui.HelpTopic{Name: "Contents", Lines: helpText})
	vtui.GlobalHelpEngine = help

	fm.Push(vtui.NewDesktop())
	a.frame.ResizeConsole(width, height)
	fm.Push(a.frame)
}

// fixQuitLabel widens the F10 hint: at 72-83 columns vtui's equal-width key
// bar slots leave only three cells for it ("10Qui").
func fixQuitLabel(scr *vtui.ScreenBuf) {
	const slot = 6
	bar := vtui.FrameManager.KeyBar
	if bar == nil || scr.Width()/12 != slot || scr.Height() == 0 {
		return
	}
	scr.Write(9*slot+2, scr.Height()-1, vtui.StringToCharInfo("Quit", vtui.Palette[vtui.ColKeyBarText]))
}
