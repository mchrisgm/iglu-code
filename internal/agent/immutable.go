package agent

import (
	"os"

	"golang.org/x/sys/unix"
)

// fsImmutableFL is FS_IMMUTABLE_FL from linux/fs.h.
const fsImmutableFL = 0x00000010

// immutable sets or clears FS_IMMUTABLE_FL on an open file, as chattr +i
// does, without following a path.
func immutable(f *os.File, on bool) error {
	fd := int(f.Fd()) //nolint:gosec // file descriptors fit an int
	flags, err := unix.IoctlGetUint32(fd, unix.FS_IOC_GETFLAGS)
	if err != nil {
		return err
	}
	if on {
		flags |= fsImmutableFL
	} else {
		flags &^= fsImmutableFL
	}
	return unix.IoctlSetPointerInt(fd, unix.FS_IOC_SETFLAGS, int(flags))
}
