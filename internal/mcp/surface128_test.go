package mcp

import (
	"bytes"
	"encoding/json"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ADR-128. A UTF-8 byte-order mark before the first request — a Windows host's
// default for a text stream — made initialize a parse error, -32700, and the
// session never started.
func TestABOMOnTheFirstLineStillInitializes(t *testing.T) {
	line := string([]byte{0xEF, 0xBB, 0xBF}) + `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	resp, answer := handle(line, t.TempDir(), nil, func(any) {})
	if !answer || resp.Error != nil || resp.Result == nil {
		t.Fatalf("a BOM'd initialize was not answered with a result: %+v", resp)
	}
}

// ADR-128. mrw_write has no force argument, and its read-before-modify
// refusals told the caller to "pass --force", advice that can never be taken.
func TestAnMCPRefusalDoesNotAdviseForce(t *testing.T) {
	root := checkTree113(t, "")
	if err := os.WriteFile(filepath.Join(root, "unread.md"), []byte("never served\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := call(t, root, "mrw_write", map[string]any{"plan": "@@ unread.md 1 replace\nx\n"})
	text := firstText(t, res)
	if !strings.Contains(text, "has not been read") || strings.Contains(text, "--force") {
		t.Errorf("an MCP refusal advised --force, or was not the read refusal:\n%s", text)
	}
}

// ADR-128. An ack id that matched no pending checkpoint was skipped in
// silence, so the caller learned nothing until a later write was refused.
func TestAnUnknownAckIsNamed(t *testing.T) {
	root := checkTree113(t, "")
	res := call(t, root, "mrw_read", map[string]any{"specs": []any{"notes.md"}, "ack": []any{"nosuchid1"}})
	if text := firstText(t, res); !strings.Contains(text, "matched no checkpoint") || !strings.Contains(text, "nosuchid1") {
		t.Errorf("the unknown ack id was not named:\n%s", text)
	}
}

// ADR-128, BACKLOG "From ADR-121". A host's notifications/cancelled was
// dropped, so a write's long check ran to its own bound. The cancel stops it,
// and the check is reported interrupted.
func TestACancelStopsAWritesRunningCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check is a POSIX shell line")
	}
	ps := startServe(t, checkTree113(t, `{"check":"sleep 30"}`))
	start := time.Now()
	ps.send(t, writeCall(7, goEdit113, nil))
	time.Sleep(500 * time.Millisecond) // the write has reached its check
	ps.send(t, map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": 7, "reason": "test"}})
	lines := ps.until(t, 7)
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("the cancelled write answered after %s: the check ran to its end", took)
	}
	w := lines[idAt(lines, 7)]
	res, _ := w["result"].(map[string]any)
	sc, _ := res["structuredContent"].(map[string]any)
	chk, _ := sc["check"].(map[string]any)
	if chk == nil || chk["skipped"] != "interrupted" {
		t.Errorf("the cancelled check was not reported interrupted: %v", w)
	}
}

// The reviews of #343. verifyUnlocked releases gate during a check (ADR-121)
// and restored every per-call value but the unknown-ack note, so with two
// calls overlapping the note was lost, or put on the other call's answer.
func TestAnAckNoteStaysWithItsCallWhenCallsOverlap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check is a POSIX shell line")
	}
	ackWrite := func(id float64, plan string, ack []any, check bool) map[string]any {
		args := map[string]any{"plan": plan, "check": check}
		if ack != nil {
			args["ack"] = ack
		}
		return map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{"name": "mrw_write", "arguments": args}}
	}
	// Serve admits the next call only after the first has answered or
	// released the gate for Verify. Hold that check until answer 2 arrives.
	overlap := func(ack []any, second map[string]any) (map[string]any, map[string]any) {
		t.Helper()
		root := checkTree113(t, `{"check":"i=0; while [ ! -f release ] && [ $i -lt 500 ]; do sleep 0.02; i=$((i+1)); done; test -f release"}`)
		ps := startServe(t, root)
		ps.send(t, ackWrite(1, goEdit113, ack, true))
		ps.send(t, second)
		lines := ps.until(t, 2)
		if idAt(lines, 1) >= 0 {
			t.Fatalf("the first write answered before the second call: %v", lines)
		}
		if err := os.WriteFile(filepath.Join(root, "release"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		b, _ := lines[idAt(lines, 2)]["result"].(map[string]any)
		lines = ps.until(t, 1)
		a, _ := lines[idAt(lines, 1)]["result"].(map[string]any)
		chk, _ := structured(t, a)["check"].(map[string]any)
		if chk["ran"] != true || chk["exit_code"] != float64(0) {
			t.Fatalf("the first check did not run to release: %v", a)
		}
		return a, b
	}
	a, b := overlap([]any{"bogusA"}, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "mrw_read", "arguments": map[string]any{"specs": []any{"notes.md"}}}})
	if s := firstText(t, a); !strings.Contains(s, "bogusA") {
		t.Errorf("a read during the write's check cleared the write's note: %.200q", s)
	}
	if s := firstText(t, b); !strings.Contains(s, "# notes") || strings.Contains(s, "bogusA") {
		t.Errorf("the read did not return its own content: %.200q", s)
	}

	a, b = overlap(nil, ackWrite(2, "@@ a.go 2 replace anchor=\"func A\"\nfunc A() { _ = 2 }\n", []any{"bogusB"}, false))
	if s := firstText(t, a); strings.Contains(s, "bogusB") {
		t.Errorf("the first write's answer carries the second write's note: %.200q", s)
	}
	if s := firstText(t, b); structured(t, b)["applied"] != true || !strings.Contains(s, "bogusB") {
		t.Errorf("the second write did not apply with its own note: %.200q", s)
	}
}

// The Codex review of #343. A cancel names its request by value: 7.0 is the
// request 7, as validRequestID judges it, and a cancel spelled so stops it.
func TestACancelReachesACallWhoseIDIsSpelledDifferently(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check is a POSIX shell line")
	}
	ps := startServe(t, checkTree113(t, `{"check":"sleep 30"}`))
	start := time.Now()
	ps.send(t, writeCall(7, goEdit113, nil))
	time.Sleep(500 * time.Millisecond)
	ps.send(t, map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": json.RawMessage("7.0")}})
	ps.until(t, 7)
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("a cancel for 7.0 did not stop the call 7: %s", took)
	}
	for _, pair := range [][2]string{{"0", "0e9223372036854775808"}, {"7", "70e-1"}, {"7", "0.7e1"}, {"-3", "-3.00"}, {"0", "-0.0"}} {
		if callKey(json.RawMessage(pair[0])) != callKey(json.RawMessage(pair[1])) {
			t.Errorf("%s and %s are one number id and keyed apart", pair[0], pair[1])
		}
	}
	if callKey(json.RawMessage("7")) == callKey(json.RawMessage("8")) {
		t.Error("7 and 8 keyed alike")
	}
	if callKey(json.RawMessage(`"a"`)) != callKey(json.RawMessage(`"\u0061"`)) || callKey(json.RawMessage("7")) == callKey(json.RawMessage(`"7"`)) {
		t.Error("a string id and its escaped spelling differ, or a number and a string of it are one")
	}
}

// The Codex review of #343, its third round. An id a cancel keys alike is
// judged alike, and an id encoding/json would decode lossily is not an id.
func TestAnIDIsJudgedByItsValueAndDecodedLosslessly(t *testing.T) {
	for _, id := range []string{"1e9223372036854775808", "10e9223372036854775807", "100e9223372036854775806", `"😀"`, `"�"`, `"\\ud800"`} {
		if !validRequestID(json.RawMessage(id)) {
			t.Errorf("%s refused", id)
		}
	}
	for _, id := range []string{"1e-9223372036854775809", `"\ud800"`, `"\udc00"`, `"\ud800x"`, `"\ud800A"`, "\"\xff\""} {
		if validRequestID(json.RawMessage(id)) {
			t.Errorf("%q accepted", id)
		}
	}
	ctx, finished := registerCall(json.RawMessage("1e9223372036854775808"))
	defer finished()
	cancelCall(json.RawMessage(`{"requestId":10e9223372036854775807}`))
	if ctx.Err() == nil {
		t.Error("a cancel spelled 10e9223372036854775807 missed the call 1e9223372036854775808")
	}
}

// The Codex review of #343. With no checkpoint pending at all, promote
// returned the acks as sent, so an id sent twice was named twice.
func TestAnUnknownAckIsNamedOnceWithNothingPending(t *testing.T) {
	unknown, err := promote(checkTree113(t, ""), []string{"x", "x"})
	if err != nil || len(unknown) != 1 || unknown[0] != "x" {
		t.Errorf("unknown = %v, %v; want [x]", unknown, err)
	}
}

// The Codex review of #343. A null cancel id read as a string is "", and it
// cancelled the running call whose id is "". It names no call now.
func TestANullCancelIDCancelsNothing(t *testing.T) {
	ctx, finished := registerCall(json.RawMessage(`""`))
	defer finished()
	cancelCall(json.RawMessage(`{"requestId":null}`))
	if ctx.Err() != nil {
		t.Fatal("a null cancel id cancelled the call whose id is the empty string")
	}
	cancelCall(json.RawMessage(`{"requestId":""}`))
	if ctx.Err() == nil {
		t.Error("the pair: a cancel for \"\" did not cancel it")
	}
}

// The in-process review of #343. Reducing the exponent through big.Int made
// an id with a 4M-digit exponent cost 20 s on every request. exponentPlus is
// exact, as big.Int is, and linear.
func TestAnExponentIsReducedExactlyAndInLinearTime(t *testing.T) {
	cases := [][2]string{{"", "0"}, {"+7", "-3"}, {"-0", "5"}, {"999999999999999999", "5"}, {"-1000000000000000000", "3"},
		{"999999999999999999999", "1"}, {"1000000000000000000", "-1"}, {"-999999999999999999999", "-1"}, {"000123456789012345678901", "-7"}}
	r := rand.New(rand.NewSource(128))
	for range 2000 {
		e := strconv.FormatInt(r.Int63(), 10) + strings.Repeat("9", r.Intn(30))
		if r.Intn(2) == 0 {
			e = "-" + e
		}
		cases = append(cases, [2]string{e, strconv.Itoa(r.Intn(2000) - 1000)})
	}
	for _, c := range cases {
		adj, _ := strconv.ParseInt(c[1], 10, 64)
		want, _ := new(big.Int).SetString(strings.TrimPrefix(c[0]+"0", "+"), 10)
		want.Div(want, big.NewInt(10)).Add(want, big.NewInt(adj))
		if got := exponentPlus([]byte(c[0]), adj); got != want.String() {
			t.Errorf("exponentPlus(%q, %d) = %s, want %s", c[0], adj, got, want)
		}
	}
	// A 4M-digit exponent id is still taken and keyed: correctness, not timing.
	id := append([]byte("1e"), bytes.Repeat([]byte("7"), 4<<20)...)
	if !validRequestID(id) || callKey(id) == "" {
		t.Fatal("a 4M-digit exponent id was refused")
	}
	// The reduction is linear, judged by how its time grows with the exponent
	// and not by a wall-clock budget: a 3 s budget failed once at 3.10 s under
	// -race on a loaded machine while the reduction stayed linear. Measured
	// 2026-10-23 on an M-series Mac at load 3: the big.Int reduction #343
	// replaced took 8.9 s at 4M digits, 13.8 times its 1M-digit time; a linear
	// one is about 4 times. exponentPlus alone is timed, repeated until a
	// 1M-digit sample takes 20 ms, in three adjacent 1M/4M pairs so that load
	// meets both halves of a pair; their median ratio over 6 fails (n^1.3 or
	// worse), and pairs that disagree threefold are too noisy to judge. A
	// regression heuristic, not a proof of complexity (the Codex review of #509).
	reduce := func(n, reps int) time.Duration {
		exp := bytes.Repeat([]byte("7"), n)
		start := time.Now()
		for range reps {
			_ = exponentPlus(exp, 1)
		}
		return time.Since(start)
	}
	reps := 1
	for reps < 1<<16 && reduce(1<<20, reps) < 20*time.Millisecond {
		reps *= 2
	}
	var ratios []float64
	for range 3 {
		small := reduce(1<<20, reps)
		ratios = append(ratios, float64(reduce(4<<20, reps))/float64(small))
	}
	sort.Float64s(ratios)
	t.Logf("exponentPlus 1M-to-4M ratios %.1f, %.1f, %.1f over %d repetitions", ratios[0], ratios[1], ratios[2], reps)
	if ratios[2] > 3*ratios[0] {
		t.Skipf("the timing was too noisy to judge growth: 1M-to-4M ratios %.1f, %.1f, %.1f (%d repetitions)", ratios[0], ratios[1], ratios[2], reps)
	}
	if ratios[1] > 6 {
		t.Errorf("exponentPlus at 4M digits took %.1f times its 1M-digit time (ratios %.1f, %.1f, %.1f; %d repetitions): the reduction is not linear", ratios[1], ratios[0], ratios[1], ratios[2], reps)
	}
}
