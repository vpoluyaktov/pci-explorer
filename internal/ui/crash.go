package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"syscall"

	"github.com/unxed/vtui"
)

const appName = "pci-explorer"

// setupVTUI limits what vtui writes. A panic it catches itself ends the process
// after writing a report (stack dump, recent input, UI log) whose path it prints,
// so the report goes to a directory only this user can read. Debug logging stays
// off: VTUI_DEBUG would otherwise create and rotate debug.log in the working
// directory. The returned function removes a temporary fallback directory.
func setupVTUI() (cleanup func(), err error) {
	vtui.AppName = appName
	vtui.ConfigDiskLogging(false)
	cleanup = func() {}

	dir, err := privateCrashDir(cacheBase(os.Geteuid()))
	if err != nil {
		temp, tempErr := os.MkdirTemp("", appName+"-crash-")
		if tempErr != nil {
			vtui.CrashDirFull = os.DevNull
			return cleanup, errors.Join(err, tempErr)
		}
		// Remove fails on a directory holding a report, which is what we want.
		dir, cleanup = temp, func() { _ = os.Remove(temp) }
	}
	vtui.CrashDirFull = dir
	return cleanup, nil
}

// cacheBase is the user's cache directory. Under sudo HOME may still name the
// invoking user's home; root then uses its own, to leave no root-owned files there.
func cacheBase(euid int) string {
	if dir, err := os.UserCacheDir(); err == nil && ownedBy(existingParent(dir), euid) {
		return dir
	}
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return filepath.Join(u.HomeDir, ".cache")
	}
	return ""
}

func existingParent(path string) string {
	for {
		if _, err := os.Stat(path); err == nil || path == filepath.Dir(path) {
			return path
		}
		path = filepath.Dir(path)
	}
}

func ownedBy(path string, uid int) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// privateCrashDir creates base/pci-explorer/crashes with mode 0700.
func privateCrashDir(base string) (string, error) {
	if !filepath.IsAbs(base) {
		return "", errors.New("crash reports: no cache directory")
	}
	dir := filepath.Join(base, appName, "crashes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("crash reports: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("crash reports: %w", err)
	}
	if info.Mode().Type() != fs.ModeDir || !ownedBy(dir, os.Geteuid()) {
		return "", fmt.Errorf("crash reports: %s is not a directory of this user", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory needs the search bit
		return "", fmt.Errorf("crash reports: %w", err)
	}
	return dir, nil
}
