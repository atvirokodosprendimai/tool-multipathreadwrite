//go:build darwin || (linux && (amd64 || arm64))

package seen

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const canRefresh = true

// refresh advances the generation seen by Read.changed. Only touch the
// private file we loaded, never a link target. Any uncertainty (including a
// coarse or backwards clock) leaves publication to the normal synced save.
func (r *repeatRead) refresh() bool {
	// Access checks real IDs, but creating the replacement uses effective
	// IDs. Leave that decision to the save when they differ.
	if os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() {
		return false
	}
	const writeSearch = 3 // W_OK | X_OK
	parent := filepath.Dir(r.path)
	if r.info.Mode() != 0o600 || syscall.Access(parent, writeSearch) != nil {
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
	if !ok || st.Nlink != 1 || int(st.Uid) != os.Geteuid() || !plainMetadata(f) {
		return false
	}
	dir, err := os.OpenFile(parent, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	if !plainMetadata(dir) {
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
