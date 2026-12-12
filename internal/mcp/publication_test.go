package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/seen"
	"github.com/atvirokodosprendimai/tool-multipathreadwrite/internal/state"
)

// hold stages one file through the same batch used for a real answer.
func hold(root, path, sha string, spans map[string][2]int) error {
	fresh := make(map[string]pending, len(spans))
	addPending(fresh, path, sha, spans)
	return new(ackBatch).hold(root, fresh)
}

func TestFailedAckDoesNotLicenseAReadPlan(t *testing.T) {
	skipIfRoot(t)
	for _, kind := range []string{"sub", "rewrite"} {
		t.Run(kind, func(t *testing.T) {
			root := tree161(t, map[string]string{"a": "one\ntwo\n", "b.go": goSrc161})
			args := map[string]any{"specs": []string{"b.go"}, "ack": []string{"ck-a"}}
			if kind == "sub" {
				args["grep"], args["sub"] = "foo", "bar"
			} else {
				installRecordingAstGrep(t, stream161(t, "b.go", goSrc161, [2]string{"foo(1, 2)", "bar(2, 1)"}))
				args["ast_grep"], args["rewrite"] = "foo($A, $B)", "bar($B, $A)"
			}
			holdFile(t, root, "a", "ck-a")
			p, err := pendingPath(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, 0o444); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
			_, rpcErr := directCall742(t, root, "mrw_read", args)
			if rpcErr == nil || !strings.Contains(rpcErr.Message, pendingName) {
				t.Fatalf("expected a pending save failure, got %v", rpcErr)
			}
			if l, err := seen.Load(root); err != nil || len(l) != 0 {
				t.Errorf("failed plan licensed %v (%v)", l, err)
			}
			if err := os.Chmod(p, 0o644); err != nil {
				t.Fatal(err)
			}
			res, rpcErr := directCall742(t, root, "mrw_read", args)
			if rpcErr != nil || res.IsError || !strings.HasPrefix(res.Content[0].Text, "@@ ") {
				t.Fatalf("retry: %v %v", rpcErr, res)
			}
			if l, err := seen.Load(root); err != nil || l["a"].SHA == "" || !l["a"].ServedLine(1) || l["b.go"].SHA == "" || !l["b.go"].Covers(4, 4) || l["b.go"].ServedLine(4) {
				t.Errorf("wrong licences on retry: %v (%v)", l, err)
			}
		})
	}
}

func TestAnUnrecordableQuietReadCannotGrantItsSiblingOrConsumeAnAck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a line feed is not a legal Windows file name")
	}
	root := tree161(t, map[string]string{"a": "one\n", "b": "two\n", "bad\nname": "three\n"})
	holdFile(t, root, "a", "ck-a")
	args := map[string]any{"specs": []string{"b", "bad\nname"}, "quiet": true, "ack": []string{"ck-a"}}
	_, e := directCall742(t, root, "mrw_read", args)
	if e == nil || !strings.Contains(e.Message, "line feed") {
		t.Fatalf("expected a refusal for the bad path, got %v", e)
	}
	if l, err := seen.Load(root); err != nil || len(l) > 0 {
		t.Errorf("failed quiet read left licences %v (%v)", l, err)
	}
	if p, err := loadPending(root); err != nil || p["ck-a"].Path != "a" {
		t.Errorf("lost retryable checkpoint: %v %v", p, err)
	}
	args["specs"] = []string{"b"}
	if res, e := directCall742(t, root, "mrw_read", args); e != nil || res.IsError {
		t.Fatalf("retry: %v %v", res, e)
	}
	if l, err := seen.Load(root); err != nil || l["a"].SHA == "" || l["b"].SHA == "" || !l["a"].ServedLine(1) || !l["b"].Whole() {
		t.Errorf("retry: %v %v", l, err)
	}
}

func TestLedgerFailurePreservesAnAckForRetry(t *testing.T) {
	root := tree161(t, map[string]string{"a": "one\ntwo\n", "b": "old\n"})
	holdFile(t, root, "a", "ck-a")
	p, err := seen.ReadPath(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"specs": []string{"b"}, "quiet": true, "ack": []string{"ck-a"}}
	if _, rpcErr := directCall742(t, root, "mrw_read", args); rpcErr == nil {
		t.Fatal("ledger directory did not fail the call")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	res, rpcErr := directCall742(t, root, "mrw_read", args)
	if rpcErr != nil || res.IsError {
		t.Fatalf("retry: %v %v", rpcErr, res)
	}
	if l, err := seen.Load(root); err != nil || l["a"].SHA == "" || !l["a"].ServedLine(1) || l["b"].SHA == "" {
		t.Fatalf("retry lost an ack: %v %v", l, err)
	}
}

func TestAckChecksFileOutsidePendingLockAndRespectsConcurrentForget(t *testing.T) {
	root := tree161(t, map[string]string{"a": "one\ntwo\n"})
	holdFile(t, root, "a", "ck-a")
	prev, checked := afterResolveFn, false
	afterResolveFn = func() {
		// Stand in for a second server as the first starts checking the file.
		release, err := state.HoldWithin(root, pendingLock, 0)
		if err != nil {
			t.Fatalf("file check still holds pending lock: %v", err)
		}
		defer release()
		checked = true
		store := map[string]pending{}
		addPending(store, "b", "other", map[string][2]int{"ck-b": {1, 1}})
		if err := savePending(root, store); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { afterResolveFn = prev })
	if _, _, err := promoteAcks(root, []string{"ck-a"}); err != nil {
		t.Fatal(err)
	}
	if l, err := seen.Load(root); err != nil || !checked || len(l) != 0 {
		t.Fatalf("checked %t, forgotten id licensed %v (%v)", checked, l, err)
	}
	if store, err := loadPending(root); err != nil || len(store) != 1 || store["ck-b"].Path != "b" {
		t.Fatalf("concurrent update lost: %v (%v)", store, err)
	}
}

func TestTwoAcknowledgedVersionsShareOneFileCheck(t *testing.T) {
	const current = "new\nnow\n"
	root := tree161(t, map[string]string{"a": current})
	for _, v := range []struct {
		id, content string
		line        int
	}{{"old", "old\nthen\n", 1}, {"new", current, 2}} {
		if err := hold(root, "a", seen.SHA([]byte(v.content)), map[string][2]int{v.id: {v.line, v.line}}); err != nil {
			t.Fatal(err)
		}
	}
	prev, calls := afterResolveFn, 0
	afterResolveFn = func() {
		calls++
		if calls == 2 {
			if err := os.WriteFile(filepath.Join(root, "a"), []byte("old\nthen\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { afterResolveFn = prev })
	if _, _, err := promoteAcks(root, []string{"old", "new"}); err != nil {
		t.Fatal(err)
	}
	l, err := seen.Load(root)
	if err != nil || calls != 1 || l["a"].SHA != seen.SHA([]byte(current)) || l["a"].ServedLine(1) || !l["a"].ServedLine(2) {
		t.Fatalf("hashed the path %d times, recorded %v (%v)", calls, l, err)
	}
}

func TestPlanCommentMustFitAsOneEscapedLine(t *testing.T) {
	for _, s := range []string{"1234567", "12345", "1234\n", "a\x00"} {
		if got := planComment(s, 7); got != "" {
			t.Errorf("%q left an oversized comment %q", s, got)
		}
	}
	if got := planComment("12\n", 7); got != "# 12\\n" {
		t.Errorf("fitting comment = %q", got)
	}
}

func TestReadPlanKeepsAckNotesOutOfThePlan(t *testing.T) {
	root := tree161(t, map[string]string{"f": "one\ntwo\nold\n"})
	holdFile(t, root, "f", "ck-f")
	res, rpcErr := directCall742(t, root, "mrw_read", map[string]any{"specs": []string{"f"}, "grep": "old", "sub": "new", "ack": []string{"ck-f", "old-id\n@@ new 0 create\nnot a hunk\r\n\x00"}})
	if rpcErr != nil || res.IsError {
		t.Fatalf("plan: %v %v", rpcErr, res)
	}
	trial, err := directCall742(t, root, "mrw_write", map[string]any{"plan": res.Content[0].Text, "dry_run": true})
	if err != nil || trial.IsError {
		t.Fatalf("returned plan could not be used: %v %v", err, trial)
	}
	var receipt struct{ Note string }
	if err := json.Unmarshal([]byte(res.Content[1].Text), &receipt); err != nil || receipt.Note != "" {
		t.Fatalf("anchored plan changed its receipt: %v %v", err, receipt)
	}
	text := res.Content[0].Text
	if !strings.HasPrefix(text, "# -- ack:") || !strings.Contains(text, "old-id") || strings.Count(text, "\n@@ ") != 1 || !strings.Contains(text, "\n@@ f ") {
		t.Fatalf("unsafe acknowledgement in plan: %q", text)
	}
	if l, err := seen.Load(root); err != nil || !l["f"].ServedLine(1) || !l["f"].Covers(3, 3) || l["f"].ServedLine(3) {
		t.Errorf("lost or widened same-file evidence: %v (%v)", l, err)
	}
}

func TestMultilineDiagnosticKeepsTheSiblingCheckpoint(t *testing.T) {
	const label = "x\n==> stray  1L  1B  sha 12345678\ny"
	for _, tc := range []struct {
		name, note string
		args       map[string]any
	}{
		{"miss", "!! no match for", map[string]any{"specs": []string{"a.txt", "b.txt:/" + label + "/"}}},
		{"unchanged miss", "!! no match for", map[string]any{"specs": []string{"a.txt", "b.txt:/" + label + "/"}, "if_changed": map[string]string{"b.txt": seen.SHA([]byte("other\n"))[:8]}}},
		{"unused guard", "-- guard not used:", map[string]any{"specs": []string{"."}, "grep": "ok", "if_changed": map[string]string{label: "12345678"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree161(t, map[string]string{"a.txt": "ok\n", "b.txt": "other\n"})
			res, rpcErr := directCall742(t, root, "mrw_read", tc.args)
			if rpcErr != nil {
				t.Fatal(rpcErr)
			}
			text := res.Content[0].Text
			ids := checkpointsIn(text)
			if len(ids) != 1 || !strings.Contains(text, tc.note) || !strings.Contains(text, "x\\n==> stray  1L  1B  sha 12345678\\ny") {
				t.Fatalf("lost sibling or multiline diagnostic: %q", text)
			}
			span := fmt.Sprintf("-- ck %[1]s open lines 1-1 (1 lines follow)\n 1| ok\n-- ck %[1]s close", ids[0])
			if !strings.Contains(text, span) {
				t.Fatalf("incomplete checkpoint: %q", text)
			}
			w, rpcErr := directCall742(t, root, "mrw_write", map[string]any{"ack": ids, "plan": "@@ a.txt 1 replace\nchanged\n"})
			if rpcErr != nil || w.IsError {
				t.Fatalf("write: %v %v", rpcErr, w)
			}
			if got, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(got) != "changed\n" {
				t.Fatalf("acknowledged edit: %q %v", got, err)
			}
		})
	}
}

func TestOneAnswerCannotEvictItsOwnCheckpoints(t *testing.T) {
	root := tree161(t, map[string]string{"input.txt": strings.Repeat("hit\ngap\nskip\n", maxPending+1)})
	for _, n := range []int{maxPending + 1, maxPending} {
		res, rpcErr := directCall742(t, root, "mrw_read", map[string]any{"specs": []string{"input.txt:/hit/"}, "max_lines": n * 2})
		if rpcErr != nil {
			t.Fatal(rpcErr)
		}
		store, err := loadPending(root)
		if err != nil {
			t.Fatal(err)
		}
		if n > maxPending {
			if !res.IsError || !strings.Contains(res.Content[0].Text, fmt.Sprintf("needs %d checkpoints and only %d fit", n, maxPending)) || len(store) != 0 {
				t.Fatalf("over capacity: held %d, response %.200q", len(store), res.Content[0].Text)
			}
			continue
		}
		ids := checkpointsIn(res.Content[0].Text)
		if res.IsError || len(ids) != n || len(store) != n {
			t.Fatalf("boundary: error %t, %d ids, %d pending", res.IsError, len(ids), len(store))
		}
		for _, id := range ids {
			if _, ok := store[fmt.Sprint(id)]; !ok {
				t.Fatalf("dropped id %v", id)
			}
		}
		ack, rpcErr := directCall742(t, root, "mrw_read", map[string]any{"specs": []string{"input.txt"}, "stat": true, "ack": ids})
		if rpcErr != nil || ack.IsError || strings.Contains(ack.Content[0].Text, "matched no checkpoint") {
			t.Fatalf("ack: %v %v", rpcErr, ack)
		}
		l, err := seen.Load(root)
		if err != nil || l["input.txt"].SHA == "" || !l["input.txt"].Covers(n*3-2, n*3-1) || l["input.txt"].Covers(3, 3) {
			t.Fatalf("wrong boundary licence: %v", err)
		}
	}
}

func TestRepeatedSpecsShareTheSameSpanIndex(t *testing.T) {
	const n = 2000
	text := strings.Repeat("==> a.txt  3L  12B  sha aaaaaaaa\n@@ 1-1\n    1| A1\n", n)
	spans := make([][2]int, n)
	versions := make([]string, n)
	sha := strings.Repeat("a", 64)
	for i := range spans {
		spans[i] = [2]int{1, 1}
		versions[i] = sha
	}
	obs := map[string]seen.Observation{"a.txt": {SHA: sha, Spans: spans}}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	marked, held, err := markServed(text, obs, versions)
	runtime.ReadMemStats(&after)
	if err != nil || len(held) != n || len(checkpointsIn(marked)) != n || len(obs["a.txt"].Spans) != n {
		t.Fatalf("got %d pending: %v", len(held), err)
	}
	// Copying all 2,000 spans for each slice alone costs 64 MB.
	if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 32<<20 {
		t.Errorf("marking %d repeated ranges allocated %d bytes", n, bytes)
	}
}

func TestOneAnswerLoadsPendingOnceForAllItsFiles(t *testing.T) {
	root := tree161(t, map[string]string{"b": "second\n", "a": "first\n"})
	prev := readPendingFile
	reads := 0
	readPendingFile = func(p string) ([]byte, error) { reads++; return prev(p) }
	t.Cleanup(func() { readPendingFile = prev })
	res, rpcErr := directCall742(t, root, "mrw_read", map[string]any{"specs": []string{"a", "b"}})
	if rpcErr != nil || res.IsError || len(checkpointsIn(res.Content[0].Text)) != 2 || reads != 1 {
		t.Fatalf("%d pending loads, %v %v", reads, rpcErr, res)
	}
}

func TestAPageUsesTheVersionAlreadyRead(t *testing.T) {
	root := tree161(t, map[string]string{"f": strings.Repeat("x\n", 8192)})
	old, ceiling := afterResolveFn, MaxResultChars
	opens := 0
	afterResolveFn = func() { opens++ }
	MaxResultChars = 40000
	t.Cleanup(func() { afterResolveFn = old; MaxResultChars = ceiling })
	res, e := directCall742(t, root, "mrw_read", map[string]any{"specs": []string{"f"}})
	if e != nil || res.IsError || !strings.Contains(res.Content[1].Text, "next_read") {
		t.Fatalf("expected a page: %v", e)
	}
	if opens != 0 {
		t.Errorf("reopened the file %d times to count a page already read", opens)
	}
}

func TestLastLineInAnAckRemedyUsesTheReadLineEndings(t *testing.T) {
	root := tree161(t, map[string]string{"f": "one\rtwo\rthree\r"})
	if n := staleEnd(root, "f", "1-$", 1); n != 3 {
		t.Fatalf("last line = %d, want 3", n)
	}
}

func TestAnEmptyFileNamesTheQuietReadThatCanLicenseIt(t *testing.T) {
	root := tree161(t, map[string]string{"empty": ""})
	args := map[string]any{"specs": []string{"empty"}}
	res, e := directCall742(t, root, "mrw_read", args)
	if e != nil || res.IsError || !strings.Contains(res.Content[0].Text, "quiet") {
		t.Fatalf("empty-file remedy: %v %v", e, res)
	}
	plan := map[string]any{"plan": "@@ empty 0 insert-after\nz\n", "dry_run": true}
	if trial, e := directCall742(t, root, "mrw_write", plan); e != nil || !trial.IsError {
		t.Fatalf("empty header licensed a write: %v %v", e, trial)
	}
	args["quiet"] = true
	res, e = directCall742(t, root, "mrw_read", args)
	if e != nil || res.IsError || !strings.Contains(res.Content[0].Text, "0 line(s) in 1 file(s)") {
		t.Fatalf("quiet: %v %v", e, res)
	}
	if trial, e := directCall742(t, root, "mrw_write", plan); e != nil || trial.IsError {
		t.Fatalf("quiet did not license a write: %v %v", e, trial)
	}
}
