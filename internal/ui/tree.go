package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/unxed/vtui"
	"github.com/vpoluyaktov/pci-explorer/internal/model"
)

type nodeKind int

const (
	kindGroup nodeKind = iota
	kindDevice
	kindPortError
)

// nodeData identifies a tree node across refreshes.
type nodeData struct {
	kind   nodeKind
	id     string
	device model.Device
	entry  model.LogEntry
}

func dataOf(n *vtui.TreeNode) nodeData {
	if n == nil {
		return nodeData{}
	}
	d, _ := n.Data.(nodeData)
	return d
}

// visibleNodes mirrors vtui.TreeView's private flattened list, so that
// TreeView.SelectPos can be mapped back to a node.
func visibleNodes(root *vtui.TreeNode) []*vtui.TreeNode {
	var out []*vtui.TreeNode
	var walk func(n *vtui.TreeNode)
	walk = func(n *vtui.TreeNode) {
		out = append(out, n)
		if n.Expanded {
			for _, c := range n.Children {
				walk(c)
			}
		}
	}
	if root != nil {
		for _, c := range root.Children {
			walk(c)
		}
	}
	return out
}

func allNodes(root *vtui.TreeNode, visit func(*vtui.TreeNode)) {
	if root == nil {
		return
	}
	for _, c := range root.Children {
		visit(c)
		allNodes(c, visit)
	}
}

// shortAddress drops the PCI domain when it is the usual 0000.
func shortAddress(d model.Device) string {
	if d.Bus == model.BusPCI {
		return strings.TrimPrefix(d.Address, "0000:")
	}
	return d.Address
}

func deviceLabel(d model.Device) string {
	return sanitize(statusMarker(d.Diagnosis.Status) + shortAddress(d) + " " + deviceName(d))
}

func groupNode(id, title string, count, problems int) *vtui.TreeNode {
	text := fmt.Sprintf("%s (%d)", title, count)
	if problems > 0 {
		text = fmt.Sprintf("%s (%d, %d bad)", title, count, problems)
	}
	return &vtui.TreeNode{Text: text, Expanded: true, Data: nodeData{kind: kindGroup, id: id}}
}

func busGroup(snap *model.Snapshot, bus model.Bus, title string) *vtui.TreeNode {
	nodes := map[string]*vtui.TreeNode{}
	var devices []model.Device
	problems := 0
	for _, d := range snap.Devices {
		if d.Bus != bus {
			continue
		}
		devices = append(devices, d)
		nodes[d.ID] = &vtui.TreeNode{Text: deviceLabel(d), Expanded: true, Data: nodeData{kind: kindDevice, id: d.ID, device: d}}
		if s := d.Diagnosis.Status; s == model.StatusError || s == model.StatusNoDriver {
			problems++
		}
	}
	group := groupNode("group:"+string(bus), title, len(devices), problems)
	for _, d := range devices {
		parent := group
		if p, ok := nodes[d.ParentID]; ok && d.ParentID != d.ID {
			parent = p
		}
		parent.AddChild(nodes[d.ID])
	}
	return group
}

// buildTree returns the hidden root of the device tree.
func buildTree(snap *model.Snapshot) *vtui.TreeNode {
	root := &vtui.TreeNode{Expanded: true}
	if snap == nil {
		return root
	}
	root.AddChild(busGroup(snap, model.BusPCI, "PCI devices"))
	root.AddChild(busGroup(snap, model.BusUSB, "USB devices"))
	if len(snap.PortErrors) > 0 {
		group := groupNode("group:porterrors", "USB port errors", len(snap.PortErrors), 0)
		seen := map[string]int{}
		for _, e := range snap.PortErrors {
			key := e.Time + " " + e.Message
			seen[key]++
			group.AddChild(&vtui.TreeNode{
				Text: sanitize("!! " + e.Message),
				Data: nodeData{kind: kindPortError, id: "porterror:" + key + "#" + strconv.Itoa(seen[key]), entry: e},
			})
		}
		root.AddChild(group)
	}
	return root
}

// defaultSelection picks the most urgent device, else the first one.
func defaultSelection(snap *model.Snapshot) string {
	for _, want := range []model.Status{model.StatusError, model.StatusNoDriver} {
		for _, d := range snap.Devices {
			if d.Diagnosis.Status == want {
				return d.ID
			}
		}
	}
	if len(snap.Devices) > 0 {
		return snap.Devices[0].ID
	}
	return "group:pci"
}
