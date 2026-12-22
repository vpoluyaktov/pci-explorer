package ui

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/unxed/vtui"

	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

// app is the UI state. All fields are owned by the UI goroutine.
type app struct {
	ctx  context.Context
	opts Options
	wg   sync.WaitGroup

	frame *mainFrame
	menu  *vtui.MenuBar

	snap       *model.Snapshot
	selected   string // Device.ID or group id, kept across refreshes
	collapsed  map[string]bool
	loading    bool
	again      bool
	collectErr error
	noHotplug  bool
	fatal      error
}

func newApp(ctx context.Context, opts Options) *app {
	return &app{ctx: ctx, opts: opts, collapsed: map[string]bool{}}
}

// refresh collects off the UI goroutine and applies the result on it. A
// request made while collecting runs once more afterwards.
func (a *app) refresh() {
	if a.loading {
		a.again = true
		return
	}
	a.loading = true
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer a.guardWorker()
		snap, err := a.opts.Source.Collect(a.ctx)
		vtui.FrameManager.PostTask(a.safe(func() { a.collected(snap, err) }))
	}()
}

// guardWorker forwards a panic of a background goroutine to the UI goroutine.
func (a *app) guardWorker() {
	if r := recover(); r != nil {
		err := fmt.Errorf("ui: panic: %v\n%s", r, debug.Stack())
		vtui.FrameManager.PostTask(func() { a.fail(err) })
	}
}

func (a *app) collected(snap *model.Snapshot, err error) {
	a.loading = false
	a.collectErr = err
	if err == nil && snap != nil {
		a.apply(snap)
	}
	if a.again {
		a.again = false
		a.refresh()
	}
}

// apply shows a new snapshot, keeping selection and expansion by id.
func (a *app) apply(snap *model.Snapshot) {
	tv := a.frame.tree
	a.rememberExpansion()
	oldPos := tv.SelectPos
	first := a.snap == nil
	a.snap = snap
	if first {
		a.selected = defaultSelection(snap)
	}

	var parent string
	allNodes(tv.Root, func(n *vtui.TreeNode) {
		if dataOf(n).id == a.selected && n.Parent() != nil {
			parent = dataOf(n.Parent()).id
		}
	})

	tv.Root = buildTree(snap)
	allNodes(tv.Root, func(n *vtui.TreeNode) {
		if a.collapsed[dataOf(n).id] {
			n.Expanded = false
		}
	})
	tv.Flatten()

	index := map[string]int{}
	for i, n := range visibleNodes(tv.Root) {
		index[dataOf(n).id] = i
	}
	pos, ok := index[a.selected]
	if !ok {
		if pos, ok = index[parent]; !ok {
			pos = oldPos
		}
	}
	tv.SetSelectPos(pos)
	a.showSelection(a.selectedData().id == a.selected)
}

func (a *app) rememberExpansion() {
	allNodes(a.frame.tree.Root, func(n *vtui.TreeNode) {
		if len(n.Children) > 0 {
			a.collapsed[dataOf(n).id] = !n.Expanded
		}
	})
}

func (a *app) expandAll() {
	a.collapsed = map[string]bool{}
	tv := a.frame.tree
	node := a.selectedNode()
	allNodes(tv.Root, func(n *vtui.TreeNode) { n.Expanded = true })
	tv.Flatten()
	for i, n := range visibleNodes(tv.Root) {
		if n == node {
			tv.SetSelectPos(i)
		}
	}
	a.syncSelection()
}

func (a *app) selectedNode() *vtui.TreeNode {
	nodes := visibleNodes(a.frame.tree.Root)
	if pos := a.frame.tree.SelectPos; pos >= 0 && pos < len(nodes) {
		return nodes[pos]
	}
	return nil
}

func (a *app) selectedData() nodeData { return dataOf(a.selectedNode()) }

// syncSelection updates the details after input. TreeView.OnSelect is not
// enough: Left, Right and clicks on [+] move the selection without calling it.
func (a *app) syncSelection() {
	if a.selectedData().id != a.selected {
		a.showSelection(false)
	}
}

func (a *app) showSelection(keepScroll bool) {
	data := a.selectedData()
	a.selected = data.id
	var (
		log   model.LogState
		doc   document
		title = "Details"
	)
	if a.snap != nil {
		log = a.snap.Log
	}
	switch data.kind {
	case kindDevice:
		doc = deviceDocument(data.device, log)
		title = sanitize(data.device.Address)
	case kindPortError:
		doc = portErrorDocument(data.entry, log)
	default:
		doc = overviewDocument(a.snap)
	}
	a.frame.title = title
	a.frame.details.setDocument(doc, keepScroll)
	a.updateMenu()
}

// banner is the status row under the menu bar, most important part first.
func (a *app) banner() (string, lineStyle) {
	var parts []string
	style := styleText
	if a.loading {
		parts = append(parts, "Collecting devices...")
	}
	if a.collectErr != nil {
		parts, style = append(parts, "COLLECTION FAILED: "+a.collectErr.Error()), styleError
	}
	if s := a.snap; s != nil {
		if !s.Log.Readable {
			parts = append(parts, "Kernel log unreadable (try sudo): errors NOT checked")
			style = max(style, styleWarning)
			if a.collectErr != nil {
				style = styleError
			}
		}
		if n := len(s.Warnings); n > 0 {
			parts = append(parts, fmt.Sprintf("Warnings: %d (Help menu)", n))
		}
	}
	if a.opts.Sysroot != "" {
		parts = append(parts, "Sysroot: "+a.opts.Sysroot)
	} else if a.noHotplug {
		parts = append(parts, "No hotplug, press F5")
	}
	if len(parts) == 0 && a.snap != nil {
		parts = append(parts, fmt.Sprintf("Kernel %s, %d devices", a.snap.KernelRelease, len(a.snap.Devices)))
	}
	return sanitize(join(parts)), style
}

// watch refreshes on every hotplug notification.
func (a *app) watch() {
	events, err := a.opts.Source.Watch(a.ctx)
	if err != nil {
		a.noHotplug = true
		return
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer a.guardWorker()
		for {
			select {
			case <-a.ctx.Done():
				return
			case _, ok := <-events:
				if !ok {
					return
				}
				vtui.FrameManager.PostTask(a.safe(a.refresh))
			}
		}
	}()
}
