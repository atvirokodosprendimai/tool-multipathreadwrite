//go:build !darwin && !linux

package seen

// Use the original synced replacement where we cannot advance the
// timestamp through a checked descriptor.
const canRefresh = false

func (r *repeatRead) refresh() bool { return false }
