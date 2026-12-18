package seen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/rooted"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/state"
)

// Read records the ledger's identity before reading content. A slow output
// pipe may put a whole write (including a removal) between reading and recording.
type Read struct {
	root, path string
	before     os.FileInfo
	uncertain  bool
}

// BeginRead takes no lock across a read or the delivery of its answer.
func BeginRead(root string) Read {
	top, _ := state.Checkout(root)
	path, err := writePath(top)
	if err != nil {
		return Read{root: root, uncertain: true}
	}
	info, err := os.Lstat(path)
	// On Windows Lstat defers looking up the file ID until SameFile.
	// Capture it now, before serving any content, as in ADR-107. If the
	// lookup failed, a later lookup by name could identify the replacement.
	uncertain := err != nil && !os.IsNotExist(err) || info != nil && !os.SameFile(info, info)
	return Read{root: root, path: path, before: info, uncertain: uncertain}
}

// Every save replaces the ledger. Only if it could have changed do we need
// to check conflicting or absent entries on disk, under the ledger lock.
func (r Read) changed() bool {
	if r.uncertain {
		return true
	}
	if r.path == "" { // Record by the writer itself
		return false
	}
	now, err := os.Lstat(r.path)
	if err != nil {
		return r.before != nil || !os.IsNotExist(err)
	}
	return r.before == nil || !os.SameFile(r.before, now) || !now.ModTime().Equal(r.before.ModTime()) || now.Size() != r.before.Size()
}

// A missing entry may have been dropped. Never reinstate it, or displace
// another version, without checking the file through the same root boundary.
func (r Read) current(path, sha string, hasher *FileHasher) bool {
	full, err := rooted.Resolve(r.root, filepath.FromSlash(path))
	if err != nil {
		return false
	}
	f, fi, err := rooted.OpenRead(r.root, full)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if !fi.Mode().IsRegular() {
		return false
	}
	got, err := hasher.ReadSHA(f, fi.Size())
	return err == nil && got == sha
}

// MaxReadBytes is the read limit (ADR-104), including version checks.
const MaxReadBytes int64 = 1 << 30

// FileHasher reuses one scratch buffer across a batch of sequential checks.
// Its zero value is ready to use. The buffer holds at most 32 KiB.
type FileHasher struct{ buf []byte }

// ReadSHA hashes a previously opened file for a version check. A replacement
// can be much larger than the served file or grow while the lock is held.
func (b *FileHasher) ReadSHA(f io.Reader, size int64) (string, error) {
	if size > MaxReadBytes {
		return "", fmt.Errorf("%d bytes, over the %d-byte read limit", size, MaxReadBytes)
	}
	h := sha256.New()
	// Let io.CopyBuffer size a small read from the limit. Once we
	// need a full block, keep it for the other files in this batch.
	const block = 32 << 10
	if b.buf == nil && size >= block {
		b.buf = make([]byte, block)
	}
	n, err := io.CopyBuffer(h, io.LimitReader(f, size+1), b.buf)
	if err != nil {
		return "", err
	}
	if n != size {
		return "", fmt.Errorf("file size changed during the read (expected %d, read %d)", size, n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
