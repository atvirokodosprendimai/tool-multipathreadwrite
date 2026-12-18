//go:build !darwin && (!linux || (!amd64 && !arm64))

package seen

// Keep synced replacement where we cannot check file metadata and
// advance the timestamp through a checked descriptor.
const canRefresh = false

func (r *repeatRead) refresh() bool { return false }
