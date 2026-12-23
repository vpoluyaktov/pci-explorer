# pci-explorer

[![CI](https://github.com/vpoluyaktov/pci-explorer/actions/workflows/ci.yml/badge.svg)](https://github.com/vpoluyaktov/pci-explorer/actions/workflows/ci.yml)

**You plug a device into your server, it does not work, and you cannot tell why.**

pci-explorer is a terminal explorer for PCI and USB devices on headless Linux. It shows
every device, which driver has it, and what the kernel said about it, and it explains the
status in plain words.

- Turbo Vision style interface with menus, F-keys, dialogs and mouse support
- Works over SSH, ships as one static binary (amd64, arm64, armv7, 386, riscv64)
- Read-only: it never loads a module or changes a setting

![A Wi-Fi adapter with missing firmware: the device is marked in the tree and the details explain what to check](docs/screenshots/kernel-error.png)

*A missing firmware file: the status, the reason, and what to check.*

## What it finds

### A driver that is blocked or missing

For a device without a driver, it lists the modules that match and says whether each one
is loaded or blacklisted, and where.

![A graphics card with no driver because the matching module is blacklisted](docs/screenshots/no-driver.png)

### A USB device that never shows up

A device that fails to enumerate does not appear in `/sys`, and `lsusb` does not list it.
Its kernel messages are collected under **USB port errors**.

![USB enumeration errors listed in their own tree group](docs/screenshots/usb-port-error.png)

### Everything else on the machine

![The device tree and details pane on a real machine](docs/screenshots/main.png)

If the kernel log cannot be read, the screen says so instead of reporting that all is well.

![A warning banner saying the kernel log is unreadable and errors were not checked](docs/screenshots/log-unreadable.png)

Press **F2** to save one device's diagnostics to a text file, ready to paste into a bug
report or forum post.

![The export dialog](docs/screenshots/export.png)

<sub>The main view is from a real machine. The other screenshots use the test data in
`testdata/`.</sub>

## Install

Download the binary for your machine from the
[latest release](https://github.com/vpoluyaktov/pci-explorer/releases/latest). For 64-bit
Intel or AMD:

```
curl -LO https://github.com/vpoluyaktov/pci-explorer/releases/latest/download/pci-explorer_linux_amd64.tar.gz
tar -xzf pci-explorer_linux_amd64.tar.gz pci-explorer
./pci-explorer
```

Other builds: `arm64`, `armv7`, `386` and `riscv64`. Each release includes `SHA256SUMS`.

To build from source you need Go 1.26.6 or newer (older Go downloads it automatically):

```
git clone https://github.com/vpoluyaktov/pci-explorer.git
cd pci-explorer
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' \
  -tags goffi_static,vtui_nogogpu,vtui_noebiten,vtui_nococoa ./cmd/pci-explorer
```

All the tags matter: without `goffi_static` the binary is dynamically linked even with
`CGO_ENABLED=0`.

## Use

```
pci-explorer                              # this machine
pci-explorer --sysroot testdata/sysroot   # try it with the test data
pci-explorer --version
```

| Key | Action |
|-----|--------|
| F1 | Help |
| F2 | Export the selected device |
| F5 | Re-scan |
| F9 | Menu |
| F10, Ctrl+C | Quit (inside a dialog, F10 only closes it) |
| Tab | Switch between tree and details |

The mouse works for selection, scrolling, menus, dialogs and the key bar.
`~` is not expanded in the export path.

| Marker | Meaning |
|--------|---------|
| (none) | A driver is bound |
| `--` | No driver, and none is needed (for example PCI bridges) |
| `??` | No driver, needs attention |
| `!!` | The kernel log or sysfs reports a failure |

An exported file can contain serial numbers. Check it before sharing.

## Kernel log access

The log is read from `/dev/kmsg`, then `journalctl -k`, then `/var/log/kern.log`.
With `kernel.dmesg_restrict=1`, membership of the `adm` or `systemd-journal` group is
usually enough; otherwise run with `sudo`. Without the log, statuses come from sysfs only.

## Limits

This is a hobby project.

- Failure detection matches known kernel messages. An unusual driver error can be missed,
  so `OK` does not prove a device works. Read its kernel log lines.
- Many failure patterns were written from knowledge of kernel message wording and tested
  on invented test data, not captured from real failures.
- Disk errors for unplugged or renamed disks appear only as a warning. Errors on dm, md
  and loop devices and NVMe multipath namespaces are not attributed.
- Not tested: real hotplug events, a real SSH client other than through tmux, running the
  arm64, armv7 and riscv64 binaries, and a user with no log access on a real machine.
- If the UI library panics, a report with stack traces, recent keystrokes and UI text is
  written to `<user cache>/pci-explorer/crashes`.

## Development

```
go test ./...
go vet ./...
PCI_EXPLORER_LIVE=1 go test -v ./internal/collect -run Live   # read-only, real hardware
```

`golangci-lint` must be v2.15.0 or newer to load a Go 1.26 module.

- [ARCHITECTURE.md](ARCHITECTURE.md): layout and contracts.
- [VTUI-NOTES.md](VTUI-NOTES.md): an evaluation of [vtui](https://github.com/unxed/vtui),
  the UI library used here.
- `internal/explain`: the hook for an optional "explain this device" feature. Nothing
  implements it yet.

## License

[MIT](LICENSE). Compiled-in libraries keep their own licenses, as do the
embedded `pci.ids` and `usb.ids` (used under the 3-clause BSD option); see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
