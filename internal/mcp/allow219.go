package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/rooted"
)

// AllowedRoots are the directories the launcher allowed beside the primary
// root (ADR-219), each absolute and a directory when the server started. A call
// names one with the `root` argument; nothing a caller sends can add to it.
var AllowedRoots []string

// Drop is an allow-list entry the launcher wrote that names no directory on
// this machine, with the reason, for the startup line.
type Drop struct {
	Entry  string
	Reason string
}

// varRef matches $NAME and ${NAME}, the only forms an entry may use. os.Expand
// was not used: it also expands $1, $$, $@ and a broken ${ to "" or to text
// without asking the lookup, and an entry such as /srv/$1 would then name
// /srv, a directory nobody wrote (found by the review of ADR-219).
var varRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// ResolveAllowed expands each entry's $VAR and ${VAR} with lookup and keeps the
// entries that then name an absolute directory, cleaned, in order and once
// each. An entry whose variable is unset or empty, that is not absolute after
// expansion, or that is not a directory is dropped with its reason: one
// machine's launcher config names directories another machine may not have,
// and the server must start on both.
func ResolveAllowed(entries []string, lookup func(string) (string, bool)) ([]string, []Drop) {
	var kept []string
	var dropped []Drop
	for _, entry := range entries {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		if strings.Contains(varRef.ReplaceAllLiteralString(entry, ""), "$") {
			dropped = append(dropped, Drop{entry, "a $ that is not $NAME or ${NAME}"})
			continue
		}
		var unset []string
		p := varRef.ReplaceAllStringFunc(entry, func(ref string) string {
			m := varRef.FindStringSubmatch(ref)
			name := m[1] + m[2]
			v, ok := lookup(name)
			if !ok || v == "" {
				unset = append(unset, name)
			}
			return v
		})
		if len(unset) > 0 {
			dropped = append(dropped, Drop{entry, "unset or empty: " + strings.Join(unset, ", ")})
			continue
		}
		// JSON would replace an invalid byte with U+FFFD. A client copying
		// that name could select a different directory.
		if !utf8.ValidString(p) {
			dropped = append(dropped, Drop{entry, "the expanded path is not valid UTF-8"})
			continue
		}
		// filepath.IsAbs, not rooted.IsRooted: on Windows IsRooted accepts
		// C:dir, \dir and /dir, which name a place relative to the current
		// drive or its working directory; an allowed root must be fully
		// qualified (a drive letter and a separator, or a UNC share).
		if !filepath.IsAbs(p) {
			dropped = append(dropped, Drop{entry, fmt.Sprintf("not an absolute path: %s", p)})
			continue
		}
		// Cleaning first could erase a missing component or change where
		// link/.. leads. Publish a cleaned name only for the directory
		// the launcher actually named.
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() {
			dropped = append(dropped, Drop{entry, fmt.Sprintf("not a directory: %s", p)})
			continue
		}
		// Let the engine see the original components. On Windows, cleaning
		// first can hide a trailing dot or space before a .. component.
		resolved, err := rooted.Abs(p)
		if err != nil {
			dropped = append(dropped, Drop{entry, err.Error()})
			continue
		}
		clean := filepath.Clean(p)
		if resolved != p {
			other, err := os.Stat(resolved)
			if err != nil || !os.SameFile(fi, other) {
				dropped = append(dropped, Drop{entry, fmt.Sprintf("cleaned path does not name the same directory: %s", clean)})
				continue
			}
		}
		p = clean
		dup := false
		for _, k := range kept {
			dup = dup || k == p
		}
		if !dup {
			kept = append(kept, p)
		}
	}
	return kept, dropped
}

// servedRoots is the primary root, absolute, then the allowed ones.
func servedRoots(primary string) []string {
	abs, err := filepath.Abs(primary)
	if err != nil {
		abs = primary
	}
	return append([]string{abs}, AllowedRoots...)
}

// callRoot is the root a call runs in (ADR-219): the primary root when the
// arguments carry no `root` (or a null one), else the served root it names,
// compared exactly as published: a spelling that only cleans to a served root
// is not one. Any other value is a refusal, decided before anything is served,
// acknowledged or written.
func callRoot(primary string, args json.RawMessage) (string, string) {
	var a struct {
		Root *json.RawMessage `json:"root"`
	}
	if json.Unmarshal(args, &a) != nil || a.Root == nil {
		return primary, ""
	}
	served := servedRoots(primary)
	var name string
	if err := json.Unmarshal(*a.Root, &name); err == nil && name != "" {
		if name == served[0] {
			return primary, ""
		}
		for _, r := range served[1:] {
			if name == r {
				return r, ""
			}
		}
	}
	listed := served[0]
	if len(served) > 1 {
		listed = rootList(served)
	}
	return "", fmt.Sprintf("root %s is not a root this server serves, so nothing was done: nothing was served or written, "+
		"and an ack sent with this call was not recorded. This server serves %s; omit root for the first. "+
		"Only the launcher adds a root (mrw mcp --allow DIR, or MRW_MCP_ALLOW)",
		string(*a.Root), listed)
}

// A directory can itself contain a comma and a space. JSON keeps the
// boundaries clear and gives the caller values it can copy into a call.
func rootList(roots []string) string {
	b, _ := json.Marshal(roots) // A slice of strings always encodes.
	return string(b)
}

// rootDescription is the `root` argument's description, naming what this
// server serves so a caller can copy a root rather than guess one.
func rootDescription() string {
	d := "The root this call runs in, spelled exactly as listed. Omitted or null: the server's own root. " +
		"The read, the acks, the ledger, the write and its check are all this root's; a plan never spans two roots. " +
		"Send the same root again on every follow-up: a next_read page, an index's after, and the call that sends its acks. " +
		"Only the launcher adds a root, with mrw mcp --allow DIR or MRW_MCP_ALLOW."
	if len(AllowedRoots) == 0 {
		return d + " This server was launched with no other root, so only its own is served."
	}
	return d + " Besides its own root this server serves: " + rootList(AllowedRoots) + "."
}
