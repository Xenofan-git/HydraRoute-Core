//go:build linux

package tproxy

import (
	"fmt"
	"os"
	"syscall"
)

// Both native panel implementations cooperate on this fixed, root-owned
// host lock. No untrusted lock path or namespace is accepted.
func lockHostInterception() (func(), error) {
	const path = "/run/lock/hydra-mui-tproxy.lock"
	fd, e := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), path)
	var st syscall.Stat_t
	if e = syscall.Fstat(fd, &st); e != nil || st.Uid != 0 || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Mode&0077 != 0 || st.Nlink != 1 {
		f.Close()
		return nil, fmt.Errorf("unsafe host interception lock")
	}
	if e = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, fmt.Errorf("another interception operation is in progress")
	}
	return func() { _ = f.Close() }, nil
}
