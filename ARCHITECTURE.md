# pci-explorer architecture

Read-only terminal explorer for PCI and USB devices on headless Linux.
The question it answers: "I plugged a device in, it does not work, why?"

## Constraints

- Single static binary, no cgo, linux/amd64 and linux/arm64.
- Module `github.com/vpoluyaktov/pci-explorer`, `go 1.26.6`.
- UI: vtui pinned at commit `e2859bace4cc2f8d34c38a9404b9ada4159dcf3f` (tag v0.1.447, BSD-3-Clause).
- `go.mod` must copy vtui's replace directives:

```
replace github.com/ebitengine/purego => github.com/unxed/pureffi v0.1.21
replace github.com/go-webgpu/goffi => github.com/unxed/goffi v0.1.9
replace github.com/gogpu/gogpu => github.com/unxed/gogpu v0.53.1-drag.1-altgr.1
```

- Release build (the only one that links statically; `nocrashreport` does not compile):

```
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w -X main.version=$(VERSION)' \
  -tags goffi_static,vtui_nogogpu,vtui_noebiten,vtui_nococoa ./cmd/pci-explorer
```

- Collection is separate from the UI. Only `internal/ui` and `cmd/` import vtui/vtinput.
- The app never writes to the system. It creates only a user-requested export and, under
  `<user cache>/pci-explorer/crashes` (0700), a crash report if vtui panics. The report
  includes recent keystrokes and UI text.

## Packages

```
cmd/pci-explorer    flags (--sysroot DIR, --version), wiring, signals
internal/model      shared types (below); no dependencies
internal/collect    sysfs, modalias matching, modules, blacklist, kernel log, hotplug
internal/ids        pci.ids / usb.ids lookup
internal/diagnose   status rules with plain-words reasons
internal/report     text export of one device
internal/explain    Explainer interface only
internal/ui         vtui front end
testdata/sysroot    fake /sys, /proc, /lib/modules, /etc/modprobe.d, logs
```

## Contract: internal/model

```go
type Bus string

const (
	BusPCI Bus = "pci"
	BusUSB Bus = "usb"
)

type Status int

const (
	StatusOK             Status = iota // driver bound
	StatusNoDriverNormal               // no driver, and none is needed
	StatusNoDriver                     // no driver, needs attention
	StatusError                        // kernel errors
)

func (s Status) String() string // "OK", "No driver (normal)", "No driver", "Kernel errors"

type Device struct {
	ID, ParentID          string // "pci:0000:00:1f.3", "usb:1-10"; ParentID "" for roots
	Bus                   Bus
	Address               string // "0000:00:1f.3" or "1-10"
	Location              string // USB: "bus 001 device 004"
	VendorID, ProductID   string // 4 lowercase hex digits
	SubVendorID, SubProductID string
	Vendor, Product       string // names; "" if unknown
	ClassCode, ClassName  string // PCI "040300", USB "09"
	Revision, Serial      string
	Speed                 string // human readable
	Driver                string // PCI driver; USB device-level driver (usually "usb")
	Modules               []string // modules providing the bound driver(s); empty if built in
	Modalias              string
	Interfaces            []Interface   // USB only
	Candidates            []ModuleMatch // modules matching Modalias, set when unbound
	Log                   []LogEntry    // related kernel lines, oldest first
	Diagnosis             Diagnosis
}

type Interface struct {
	Name                 string // "1-10:1.0"
	ClassCode, ClassName string
	Driver, Modalias     string
	Candidates           []ModuleMatch
}

type ModuleMatch struct {
	Name            string
	Loaded          bool
	Builtin         bool
	Blacklisted     bool
	BlacklistSource string // file path or "kernel command line"
}

type LogEntry struct {
	Time    string // as displayed; may be ""
	Level   int    // syslog 0-7, -1 unknown
	Message string
}

type Diagnosis struct {
	Status  Status
	Summary string   // one line
	Reasons []string // plain-words sentences: why this status, what to check
}

type LogState struct {
	Source   string // "/dev/kmsg", "journalctl -k", "/var/log/kern.log", ""
	Readable bool
	Problem  string // plain words when not readable, mentions sudo
}

type Snapshot struct {
	Devices       []Device // PCI then USB, sorted by address
	PortErrors    []LogEntry // USB enumeration errors matching no present device
	Log           LogState
	KernelRelease string
	Warnings      []string // non-fatal collection problems, shown in the UI
	Taken         time.Time
}
```

## Contract: entry points

```go
// collect. root "" or "/" means the live system.
func New(root string) *Collector
func (c *Collector) Collect(ctx context.Context) (*model.Snapshot, error) // names resolved and diagnosed

// collect, hotplug: one value per debounced burst of pci/usb uevents (netlink).
// Returns an error when unavailable (including any non-live root).
func (c *Collector) Watch(ctx context.Context) (<-chan struct{}, error)

// report
func Write(w io.Writer, snap *model.Snapshot, dev model.Device) error

// explain
type Explainer interface {
	Explain(ctx context.Context, dev model.Device) (string, error)
}

// ui
type Source interface {
	Collect(ctx context.Context) (*model.Snapshot, error)
	Watch(ctx context.Context) (<-chan struct{}, error)
}
type Options struct {
	Source    Source
	Explainer explain.Explainer // nil: no AI menu item; app is fully functional
	Sysroot   string            // shown in the UI when set
	Version   string
}
func Run(ctx context.Context, opts Options) error // restores the terminal on return and on ctx cancel
```

## Data sources (all relative to the root)

| Data | Path |
|------|------|
| Devices | `sys/bus/pci/devices`, `sys/bus/usb/devices` (entries are symlinks on a live system) |
| Module aliases, built-ins | `lib/modules/<release>/modules.alias`, `modules.builtin`, `modules.builtin.modinfo` |
| Kernel release | `proc/sys/kernel/osrelease` |
| Loaded modules | `proc/modules` |
| Blacklist | `etc/`, `run/`, `lib/`, `usr/lib/` `modprobe.d/*.conf`; `proc/cmdline` (`module_blacklist=`, `modprobe.blacklist=`) |
| Names | `usr/share/misc/`, `usr/share/hwdata/` `{pci,usb}.ids`; else a gzip copy embedded in the binary |
| Kernel log, live | `/dev/kmsg`, then `journalctl -k`, then `/var/log/kern.log` |
| Kernel log, sysroot | `var/log/kern.log` under the root only; never run commands or read the host |

Module names compare with `-` and `_` treated as equal.

## Status rules

Priority: Error, then NoDriver, then NoDriverNormal / OK.

- **Error**: a related log line reports a real failure (firmware load failure,
  probe failure, `error -N`, timeout, reset failure, over-current, and so on),
  or sysfs shows one. Ordinary informational lines never count.
- **No driver (normal)**: PCI bridges (class `06xx`) other than network bridges,
  and other classes that run without a Linux driver (document each one in code
  with its reason). USB hubs always have the hub driver.
- **No driver**: everything else that is unbound. For USB, judge by the
  interface drivers: the device-level `usb` driver alone does not count. State
  whether a matching module exists, is loaded, is blacklisted, or is absent.
- When the log is unreadable, statuses come from sysfs only and Reasons say
  that kernel errors could not be checked.

## UI

Turbo Vision style: menu bar, tree left, scrollable details right, F-key bar,
dialogs, mouse. Keys: F1 help, F2 export, F5 refresh, F10 quit, Tab switches pane.

- Tree groups: "PCI devices", "USB devices", "USB port errors" (only when non-empty).
  Status is visible in the tree without colour alone (a text marker).
- Details: identity, status with reasons, driver and modules, interfaces,
  matching modules (unbound only), kernel log lines, log source or why unreadable.
- Hotplug or F5 re-collects off the UI thread, applies on it
  (`FrameManager.PostTask`), and keeps selection and expansion by `Device.ID`.
- Export: input box with default `pci-explorer-<address>.txt`; ask before overwrite.
- SIGINT, SIGTERM and SIGHUP restore the terminal.
- Text from devices and logs is untrusted: strip control characters before display
  and export.

## Quality

`go test ./...`, `go vet ./...`, golangci-lint v2.15.0 (`make lint`, installed to `./bin`).
Table-driven tests; collectors are tested against `testdata/sysroot`.
CI (GitHub Actions): lint, vet, test, static build for both architectures. No deployment.
