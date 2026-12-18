package seen

import (
	"bufio"
	"bytes"
	"os"
	"slices"
	"strings"
)

// A kept block holds consecutive, already checked records. No path being
// merged falls between them, so the last key orders the entire block.
type keptBlock struct {
	last, text string
}

// A repeat may leave the ledger in place only if saving would produce
// exactly the bytes already on disk. Check while loading, under seen.lock,
// without a second file read, full ledger sort or ledger-sized output buffer.
type repeatRead struct {
	path   string
	info   os.FileInfo
	size   int64
	last   string
	line   bytes.Buffer
	prefix string
	want   Ledger
	paths  []string // Sorted on load for dense reads, nil when retaining blocks.
	kept   []keptBlock
}

func (r *repeatRead) checkLine(raw, path string, o Observation) {
	// An ignored line has an empty path. A duplicate, damaged or unsorted
	// ledger needs the normal rewrite, as does a missing final LF (size).
	if path <= r.last {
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
	r.last = path
	r.size += int64(len(raw)) + 1
}

// selectRecords validates the prefix and all remaining blocks. Keep unrelated
// records in wire order and materialize just the paths the caller might merge.
// On damage, return the blocks consumed so far for the full loader to replay.
func (r *repeatRead) selectRecords(blocks []string, sc *bufio.Scanner) (Ledger, []string) {
	keys := make([]string, 0, len(r.want))
	for path := range r.want {
		keys = append(keys, storedKey(r.prefix, path))
	}
	slices.Sort(keys)
	selected := make(Ledger, len(keys))
	kept := make([]keptBlock, 0, len(blocks)+len(keys))
	var spans, shown [][2]int
	for i := 0; ; i++ {
		if i == len(blocks) {
			if !sc.Scan() {
				break
			}
			blocks = append(blocks, sc.Text())
		}
		block := blocks[i]
		if len(block) > ledgerBlockBytes {
			return nil, blocks
		}
		for rest := block; ; {
			line, tail, more := strings.Cut(rest, "\n")
			obs := Observation{Spans: spans, Shown: shown}
			path, ok := parseRecord(line, &obs)
			if !ok {
				return nil, blocks
			}
			last := r.last
			r.checkLine(line, path, obs)
			if r.info == nil {
				return nil, blocks
			}
			// A count or a whole-file read can separate two ranged rows.
			// Keep the scratch space across both without changing their meaning.
			if len(obs.Spans) != 0 {
				spans = obs.Spans
			}
			if len(obs.Shown) != 0 {
				shown = obs.Shown
			}
			// A new key also splits a block, even though no old row matches.
			if len(keys) > 0 && keys[0] <= path {
				if n := len(block) - len(rest); n > 0 {
					kept = append(kept, keptBlock{last, block[:n-1]})
				}
				block = rest
				for len(keys) > 0 && keys[0] < path {
					keys = keys[1:]
				}
				if len(keys) > 0 && keys[0] == path {
					selected[path] = obs
					spans, shown = nil, nil // The selected entry owns both slices now.
					block = tail
					keys = keys[1:]
				}
			}
			if !more {
				break
			}
			rest = tail
		}
		if block != "" {
			kept = append(kept, keptBlock{r.last, block})
		}
	}
	if sc.Err() != nil {
		return nil, nil // The loader will discard the ledger or report the read error.
	}
	if r.size != r.info.Size() {
		return nil, blocks
	}
	r.kept = kept
	return selected, nil
}

func sameRecord(a, b Observation) bool {
	// Equal slices alone would mistake a count for a whole-file read.
	return a.SHA == b.SHA && a.Written == b.Written && a.Whole() == b.Whole() &&
		slices.Equal(a.Spans, b.Spans) && slices.Equal(a.Shown, b.Shown)
}
