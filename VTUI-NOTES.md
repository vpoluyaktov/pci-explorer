# vtui notes

Evaluated at commit `e2859ba` (tag v0.1.447, 2026-12-16), BSD-3-Clause, by building
pci-explorer on it. Line numbers refer to that commit.

## Verdict

**For this kind of app I would pick tview next time. I would pick vtui again only if the
Turbo Vision look and behaviour is the point.**

vtui gives menus, dialogs, F-key bar and mouse support that look and feel right, and we
saw no rendering glitches. The cost is that basics we expected (read the selected tree
node, show wrapped read-only text, shut down cleanly) needed workarounds, and the
library brings in much more than a terminal UI.

The tview side of this comparison comes from knowledge of its API. No second UI was built.

| | vtui | tview |
|---|---|---|
| Menu bar, drop-downs | Built in | Build it yourself |
| Turbo Vision look | Yes | No |
| Tree selection | No getter; callback misses some moves | `GetCurrentNode`, `SetChangedFunc` |
| Wrapped read-only text | Wrote our own | `TextView` |
| Off-thread updates | `PostTask` (worked well) | `QueueUpdateDraw` |
| Headless tests | Yes, global singleton | Yes, simulation screen |
| Static build | Three build tags plus `goffi_static` | Plain `CGO_ENABLED=0` |
| Dependencies | GUI, GPU and FFI stack, three forks | tcell and a few small modules |

## What worked well

- `MenuBar` and `VMenu`: keyboard, mouse, submenu placement.
- `InputBox`, `ShowMessageEx` and `HelpView` (wraps and scrolls).
- `TreeView` drawing and `[+]`/`[-]` clicks.
- Scroll bar, including thumb drag. Key bar clicks.
- Terminal resize handling.
- `FrameManager.PostTask` for collecting off the UI thread.
- Headless testing: `NewSilentScreenBuf`, `FrameManager.Step`, `InjectEvents`, `GetCell`.
- Light at run time: about 21 MB RSS and no measurable idle CPU.

## Bugs

Confirmed by a probe or by reading the code:

1. `keybar.go:153`: no mouse-moved check, so dragging with the button held on a slot
   sends that F-key again on every motion.
2. `treeview.go:230-262`: Left (to parent) and Right (to child) move the selection
   without calling `OnSelect`. `[+]`/`[-]` clicks take the same path (from the code).
3. `common_dialogs.go:304`: `ShowMessage` parses body text for hotkeys, so "AT&T" shows
   as "ATT". Device strings must be escaped as `&&`.
4. `scrollview.go:249`: after a view grows, `EnsureVisible` does not clamp `TopPos`,
   leaving blank rows under the last tree item.
5. `framemanager.go:894`: `Push` does not request a redraw; a dialog pushed outside event
   or task processing stays invisible until `Redraw()`.
6. The `nocrashreport` build tag does not compile (`undefined: AppName`, `getMemLogs`,
   `RecordEvent`).

Suspected, not reproduced: dragging across a tree `[+]` may toggle it repeatedly.

## Missing or awkward

- `TreeView` has no selected-node accessor. We mirror its flattening to map `SelectPos`
  to a node, which will break if vtui changes the order.
- No read-only wrapping text widget. `MultiLineEdit` is an editor without wrap.
- `MenuBar` is drawn only while active; the app positions and draws it.
- Key bar uses 12 equal slots, so at 80 columns "Quit" is clipped to "Qui".
- Tree labels are cut without an ellipsis. `WrapText` collapses runs of spaces.
- Dialogs recentre on resize but do not reflow.
- No SIGTERM or SIGHUP handling; the app must restore the terminal.
- A panic inside `Run` writes a crash report and calls `os.Exit(2)`, so the app cannot
  handle it.
- Global shortcuts the app did not ask for: Ctrl+W, Ctrl+N, F12, Ctrl+Shift+P (writes
  `~/vtui.screen.log`), Ctrl+Alt+RightClick (copies an "f4 Translator Tool" report to the
  clipboard). We filter them out.
- Under a far2l terminal, clipboard use writes `~/.config/<app>/far2l-client-id`
  (from the code, untested).
- A single global `FrameManager` rules out parallel tests, and injected events skip
  `EventFilter`.

## Build and project health

- `CGO_ENABLED=0` alone still produces a dynamically linked binary.
- Importers must copy `replace` directives that point `purego`, `goffi` and `gogpu` at
  the author's forks.
- Requires Go 1.26.6.
- Release binary of this app: 8.9 MB amd64, 8.3 MB arm64.
- Hundreds of tags but no GitHub releases, so there is no stable point or changelog to
  upgrade against. The pace is very high and the history starts in March 2026.
