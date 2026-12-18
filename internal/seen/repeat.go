package seen

import (
	"bytes"
	"os"
	"slices"
)

// A repeat may leave the ledger in place only if saving would produce
// exactly the bytes already on disk. Check while loading, under seen.lock,
// without a second file read, map sort or ledger-sized output buffer.
type repeatRead struct {
	path  string
	info  os.FileInfo
	size  int64
	paths []string
	line  bytes.Buffer
}

func (r *repeatRead) checkLine(raw, path string, o Observation) {
	// An ignored line has an empty path. A duplicate, damaged or unsorted
	// ledger needs the normal rewrite, as does a missing final LF (size).
	if path == "" || len(r.paths) > 0 && path <= r.paths[len(r.paths)-1] {
		r.info = nil
		return
	}
	r.line.Reset()
	encodeRecord(&r.line, path, o)
	// Buffer.String would allocate a copy for each record here.
	if !bytes.Equal(r.line.Bytes(), []byte(raw)) {
		r.info = nil
		return
	}
	r.paths = append(r.paths, path)
	r.size += int64(len(raw)) + 1
}

func sameRecord(a, b Observation) bool {
	// Equal slices alone would mistake a count for a whole-file read.
	return a.SHA == b.SHA && a.Written == b.Written && a.Whole() == b.Whole() &&
		slices.Equal(a.Spans, b.Spans) && slices.Equal(a.Shown, b.Shown)
}
