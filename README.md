# pci-explorer

A terminal PCI and USB device explorer for headless Linux servers. It is meant for one
question: "I plugged a device in, it does not work, why?"

It is read-only, works over SSH and ships as one static binary. It is a hobby project.

## Build

Needs Go 1.26.6 or newer (older Go downloads it automatically).

```
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' \
  -tags goffi_static,vtui_nogogpu,vtui_noebiten,vtui_nococoa ./cmd/pci-explorer
```

Add `GOARCH=arm64` for arm64. All the tags matter: without `goffi_static` the binary is
dynamically linked even with `CGO_ENABLED=0`.

## Use

```
pci-explorer                              # this machine
pci-explorer --sysroot testdata/sysroot   # a fake /sys tree
pci-explorer --version
```

| Key | Action |
|-----|--------|
| F1 | Help |
| F2 | Export the selected device to a text file |
| F5 | Re-scan |
| F9 | Menu |
| F10, Ctrl+C | Quit (inside a dialog, F10 only closes it) |
| Tab | Switch between tree and details |

The mouse works for selection, scrolling, menus, dialogs and the key bar.
`~` is not expanded in the export path.

## Status markers

| Marker | Meaning |
|--------|---------|
| (none) | A driver is bound |
| `--` | No driver, and none is needed (for example PCI bridges) |
| `??` | No driver; the details show matching modules and whether they are loaded or blacklisted |
| `!!` | The kernel log or sysfs reports a failure |

The details pane explains each status in plain words. A USB device that fails to
enumerate never appears in `/sys`, so its messages are listed under **USB port errors**.

An exported file can contain serial numbers. Check it before sharing.

## Kernel log access

The log is read from `/dev/kmsg`, then `journalctl -k`, then `/var/log/kern.log`.
With `kernel.dmesg_restrict=1`, membership of the `adm` or `systemd-journal` group is
usually enough; otherwise run with `sudo`. If the log cannot be read, the UI says so and
statuses come from sysfs only.

## Limits

- Failure detection matches known kernel messages. An unusual driver error can be missed,
  so `OK` does not prove a device works. Read its kernel log lines.
- Many failure patterns were written from knowledge of kernel message wording and tested
  on invented fixtures, not captured from real failures.
- Disk errors for unplugged or renamed disks appear only as a warning. Errors on dm, md
  and loop devices and NVMe multipath namespaces are not attributed.
- Not tested: real hotplug events, a real SSH client other than through tmux, running the
  arm64 binary, and a user with no log access on a real machine.
- If vtui panics, a report with stack traces, recent keystrokes and UI text is written to
  `<user cache>/pci-explorer/crashes`.

## Development

```
go test ./...
go vet ./...
PCI_EXPLORER_LIVE=1 go test -v ./internal/collect -run Live   # read-only, real hardware
```

`golangci-lint` must be v2.15.0 or newer to load a Go 1.26 module.

Layout and contracts are in [ARCHITECTURE.md](ARCHITECTURE.md). The evaluation of the UI
library is in [VTUI-NOTES.md](VTUI-NOTES.md). The `Explainer` interface in
`internal/explain` is the hook for an optional "explain this device" feature; nothing
implements it yet.

## Third-party

See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for the licences of compiled-in
libraries and of the embedded `pci.ids` and `usb.ids` (used under the 3-clause BSD option).
