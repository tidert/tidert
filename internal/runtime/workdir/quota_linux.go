//go:build linux

package workdir

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	fsIocGetXattr   = 0x801c581f
	fsIocSetXattr   = 0x401c5820
	fsXflagProjInh  = 0x00000200
	quotaCounterRel = ".quota-next-project"
)

type fsxattr struct {
	xflags     uint32
	extsize    uint32
	nextents   uint32
	projid     uint32
	cowextsize uint32
	pad        [8]byte
}

func getXattr(fd int) (fsxattr, error) {
	var a fsxattr
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), fsIocGetXattr, uintptr(unsafe.Pointer(&a)))
	if e != 0 {
		return a, e
	}
	return a, nil
}

func setXattr(fd int, a fsxattr) error {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), fsIocSetXattr, uintptr(unsafe.Pointer(&a)))
	if e != 0 {
		return e
	}
	return nil
}

func openNoFollow(p string) (int, bool, error) {
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, false, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, false, err
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return fd, true, nil
	case unix.S_IFREG:
		return fd, false, nil
	}
	unix.Close(fd)
	return -1, false, syscall.EINVAL
}

func projectOf(dir string) (uint32, bool, error) {
	fd, _, err := openNoFollow(dir)
	if err != nil {
		return 0, false, err
	}
	defer unix.Close(fd)
	a, err := getXattr(fd)
	if err != nil {
		return 0, false, err
	}
	return a.projid, a.xflags&fsXflagProjInh != 0, nil
}

func nextProject(root string) (uint32, error) {
	f, err := os.OpenFile(filepath.Join(root, quotaCounterRel), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return 0, err
	}
	defer unix.Flock(int(f.Fd()), unix.LOCK_UN)
	b := make([]byte, 32)
	n, _ := f.ReadAt(b, 0)
	cur, _ := strconv.ParseUint(strings.TrimSpace(string(b[:n])), 10, 32)
	if cur < 1000 {
		cur = 1000
	}
	next := cur + 1
	if err := f.Truncate(0); err != nil {
		return 0, err
	}
	if _, err := f.WriteAt([]byte(strconv.FormatUint(next, 10)+"\n"), 0); err != nil {
		return 0, err
	}
	return uint32(cur), nil
}

func tagTree(dir string, id uint32) error {
	return filepath.WalkDir(dir, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fd, isDir, oerr := openNoFollow(p)
		if oerr != nil {
			return nil
		}
		defer unix.Close(fd)
		a, gerr := getXattr(fd)
		if gerr != nil {
			return gerr
		}
		a.projid = id
		if isDir {
			a.xflags |= fsXflagProjInh
		}
		return setXattr(fd, a)
	})
}

func ensureQuota(root, dir string) error {
	id, inherit, err := projectOf(dir)
	if err != nil {
		return fmt.Errorf("workspace quota: read %s: %w", dir, err)
	}
	if id != 0 && inherit {
		return nil
	}
	if id == 0 {
		if id, err = nextProject(root); err != nil {
			return fmt.Errorf("workspace quota: allocate: %w", err)
		}
	}
	if err := tagTree(dir, id); err != nil {
		return fmt.Errorf("workspace quota: tag %s: %w", dir, err)
	}
	return nil
}
