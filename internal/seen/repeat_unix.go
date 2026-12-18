//go:build darwin || linux

package seen

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const canRefresh = true

// refresh advances the generation seen by Read.changed. Only touch the
// private file we loaded, never a link target. Any uncertainty (including a
// coarse or backwards clock) leaves publication to the normal synced save.
func (r *repeatRead) refresh() bool {
	const writeAccess = 2 // W_OK
	if r.info.Mode() != 0o600 || syscall.Access(filepath.Dir(r.path), writeAccess) != nil {
		return false
	}
	f, err := os.OpenFile(r.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !os.SameFile(fi, r.info) || fi.Mode() != r.info.Mode() ||
		fi.Size() != r.size || !fi.ModTime().Equal(r.info.ModTime()) {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 {
		return false
	}
	// On Darwin an ACL can allow writes and timestamp updates but
	// deny replacement on the file or removal of children in its parent.
	const deleteOK = 1 << 12 // _DELETE_OK in sys/unistd.h
	if runtime.GOOS == "darwin" && syscall.Access(r.path, deleteOK) != nil {
		return false
	}
	now := time.Now()
	if !now.After(fi.ModTime()) {
		return false
	}
	tv := syscall.NsecToTimeval(now.UnixNano())
	if err := syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv}); err != nil {
		return false
	}
	after, err := os.Lstat(r.path)
	return err == nil && os.SameFile(fi, after) && after.Size() == r.size &&
		after.Mode() == fi.Mode() && after.ModTime().After(fi.ModTime())
}
