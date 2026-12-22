package collect

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"syscall"
)

// maxFile bounds every file read; the largest real input is modules.alias.
const maxFile = 32 << 20

// rootFS reads files below the collection root. Paths are relative and
// slash-separated.
type rootFS interface {
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]string, error)
	Readlink(name string) (string, error)
	Close() error
}

// hostFS is the live system.
type hostFS struct{}

func (hostFS) ReadFile(name string) ([]byte, error) {
	return readRegular(os.OpenFile("/"+name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
}

func (hostFS) ReadDir(name string) ([]string, error) { return readNames(os.Open("/" + name)) }

func (hostFS) Readlink(name string) (string, error) { return os.Readlink("/" + name) }

func (hostFS) Close() error { return nil }

// sandboxFS is a sysroot directory. os.Root refuses any path, including via
// symlinks, that leads outside it.
type sandboxFS struct{ root *os.Root }

func (s sandboxFS) ReadFile(name string) ([]byte, error) {
	return readRegular(s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
}

func (s sandboxFS) ReadDir(name string) ([]string, error) { return readNames(s.root.Open(name)) }

func (s sandboxFS) Readlink(name string) (string, error) { return s.root.Readlink(name) }

func (s sandboxFS) Close() error { return s.root.Close() }

// readRegular reads a regular file, so a FIFO or device node planted in a
// sysroot cannot stall collection.
func readRegular(f *os.File, err error) (data []byte, retErr error) {
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := f.Close(); retErr == nil {
			retErr = cerr
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", f.Name(), fs.ErrInvalid)
	}
	// Only a log grows past the limit, and its newest lines are at the end.
	if info.Size() > maxFile {
		if _, err := f.Seek(info.Size()-maxFile, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, maxFile))
}

func readNames(f *os.File, err error) (names []string, retErr error) {
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := f.Close(); retErr == nil {
			retErr = cerr
		}
	}()
	names, err = f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}
