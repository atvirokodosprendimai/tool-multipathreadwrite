package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Run a real process without depending on the host shell or a binary on PATH.
func TestNativeChild(t *testing.T) {
	switch os.Getenv("MRW_NATIVE_TEST") {
	case "refuse":
		os.Exit(1)
	case "miss":
		fmt.Fprintln(os.Stderr, "mrw: no match: no file matched /needle/")
		os.Exit(1)
	case "incomplete":
		fmt.Fprintln(os.Stderr, "mrw: no match: no file matched /needle/")
		fmt.Fprintln(os.Stderr, "mrw: incomplete: could not read one file")
		os.Exit(1)
	case "block":
		time.Sleep(10 * time.Second)
	}
}

type closedLog struct{}

func (closedLog) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func testCell(t *testing.T) (*runner, workload, *bytes.Buffer) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var samples bytes.Buffer
	r := &runner{bins: [2]string{bin, bin}, runs: 1, maxLoad: 1000, deadline: time.Now().Add(20 * time.Second), raw: json.NewEncoder(&samples), cells: json.NewEncoder(io.Discard)}
	dir := t.TempDir()
	w := workload{name: "probe", size: "1", dir: dir, state: func(int) string { return dir }, args: func(int) []string { return []string{"-test.run=^TestNativeChild$"} }, prepare: func(int) error { return nil }}
	return r, w, &samples
}

func TestCellReportsBothLogFailures(t *testing.T) {
	for _, log := range []string{"samples", "cells"} {
		r, w, _ := testCell(t)
		if log == "samples" {
			r.raw = json.NewEncoder(closedLog{})
		} else {
			r.cells = json.NewEncoder(closedLog{})
		}
		if err := r.cell(w); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s: lost log failure: %v", log, err)
		}
	}
}

func TestOnlyAGenuineNoMatchCountsForTheDeepTree(t *testing.T) {
	for _, kind := range []string{"refuse", "incomplete", "miss"} {
		t.Setenv("MRW_NATIVE_TEST", kind)
		r, w, _ := testCell(t)
		w.name, w.size = "R3", "deep3000"
		s, err := r.time(w, 0)
		if err != nil || s.Exit != 1 || (s.Invalid == "") != (kind == "miss") {
			t.Errorf("%s: sample %+v, err %v", kind, s, err)
		}
	}
}

func TestBudgetExpiringDuringSetupStartsNoSample(t *testing.T) {
	r, w, raw := testCell(t)
	w.prepare = func(int) error { r.deadline = time.Now().Add(-time.Second); return nil }
	if err := r.cell(w); err != nil || len(r.samples) != 0 || raw.Len() != 0 || !strings.Contains(r.stopped, "budget") {
		t.Fatalf("started %d samples after deadline: %s (%v)", len(r.samples), r.stopped, err)
	}
}

func TestBudgetAtTheDeadlineCannotStartPreparation(t *testing.T) {
	r, w, raw := testCell(t)
	synctest.Test(t, func(t *testing.T) {
		r.deadline = time.Now()
		w.prepare = func(int) error {
			t.Fatal("started setup at an expired deadline")
			return nil
		}
		if err := r.cell(w); err != nil || !strings.Contains(r.stopped, "budget") || raw.Len() != 0 {
			t.Fatalf("expired: %s (%v), raw %s", r.stopped, err, raw)
		}
	})
}

func TestLoadWaitStopsAtTheFirstDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, test := range []struct{ budget, wait time.Duration }{
			{time.Minute, 3 * time.Second},
			{3 * time.Second, time.Minute},
			{time.Minute, time.Minute},
		} {
			start := time.Now()
			stop := start.Add(min(test.budget, test.wait))
			r := runner{deadline: start.Add(test.budget), loadWait: test.wait, maxLoad: 1}
			load, ok := r.gate(func(deadline time.Time) float64 {
				if !deadline.Equal(stop) {
					t.Errorf("load probe got %v, want %v", deadline, stop)
				}
				if !time.Now().Before(stop) {
					return 0 // This reading would arrive too late to start a sample.
				}
				return 2
			})
			if ok || load != 2 || !time.Now().Equal(stop) {
				t.Fatalf("budget %v, load wait %v: load %v, ok %t after %v", test.budget, test.wait, load, ok, time.Since(start))
			}
		}

		r := runner{deadline: time.Now().Add(time.Minute), loadWait: time.Second, maxLoad: 1}
		if _, ok := r.gate(func(time.Time) float64 {
			time.Sleep(time.Second)
			return 0
		}); ok {
			t.Fatal("accepted a slow probe at expiry")
		}
		r.loadWait = 0
		if _, ok := r.gate(func(time.Time) float64 { return 0 }); !ok {
			t.Fatal("zero wait must allow one immediate probe")
		}
	})
}

// This check must cross the process boundary. A child left running to
// completion would exit successfully, even if its parent marked it late.
func TestBudgetStopsTheChild(t *testing.T) {
	t.Setenv("MRW_NATIVE_TEST", "block")
	r, w, raw := testCell(t)
	w.prepare = func(int) error { r.deadline = time.Now().Add(300 * time.Millisecond); return nil }
	if err := r.cell(w); err != nil || !strings.Contains(r.stopped, "budget") || len(r.samples) != 1 || r.samples[0].Invalid != "budget expired" || r.samples[0].Exit == 0 {
		t.Fatalf("interrupted child: %s (%v), raw %s", r.stopped, err, raw)
	}
}

func TestCellRejectsSuccessWithTheWrongBytes(t *testing.T) {
	r, w, raw := testCell(t)
	w.verify = func() error { return errors.New("wrong bytes") }
	if err := r.cell(w); err == nil {
		t.Fatalf("unverified result accepted: %s", raw)
	}
	var row map[string]any
	if err := json.Unmarshal(raw.Bytes(), &row); err != nil || row["exit"] != float64(0) || row["valid"] != false || row["invalid"] != "wrong bytes" {
		t.Fatalf("unverified result: %v, raw %s", err, raw)
	}
}

func TestRefusalsAreRawEvidenceButNeverSuccessfulTimings(t *testing.T) {
	r, w, raw := testCell(t)
	t.Setenv("MRW_NATIVE_TEST", "refuse")
	if err := r.cell(w); err == nil {
		t.Error("timing an unexpected refusal succeeded")
	}
	if !strings.Contains(raw.String(), `"exit":1`) {
		t.Fatalf("failure missing from raw log: %s", raw)
	}
	dir := t.TempDir()
	if err := r.write(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	if err != nil || !bytes.Contains(b, []byte("invalid")) {
		t.Fatalf("refusal presented as an ordinary timing: %s (%v)", b, err)
	}
}

func TestNativeWriteWorkloadsChangeExactlyTheRequestedSites(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "mrw.exe")
	if out, err := exec.Command("go", "build", "-o", bin, "../mrw").CombinedOutput(); err != nil {
		t.Fatalf("building mrw: %v %s", err, out)
	}
	old := binOf
	binOf = func(int) string { return bin }
	t.Cleanup(func() { binOf = old })
	t.Setenv("MRW_SHOWN", "off")
	work := t.TempDir()
	ws, err := writeWorkloads(t.Context(), work, rand.New(rand.NewPCG(seed, seed)))
	if err != nil {
		t.Fatal(err)
	}
	r := runner{bins: [2]string{bin, bin}, deadline: time.Now().Add(time.Minute)}
	n := 0
	for _, w := range ws {
		if w.name != "W1" && w.name != "W2" {
			continue
		}
		n++
		if w.name == "W2" {
			if rel, err := filepath.Rel(w.dir, w.state(0)); err != nil || filepath.IsLocal(rel) {
				t.Errorf("W2 searches its state: %s %v", rel, err)
			}
		}
		if err := w.prepare(0); err != nil {
			t.Fatal(err)
		}
		s, err := r.time(w, 0)
		if err != nil || s.Exit != 0 || s.Invalid != "" {
			t.Errorf("%s %s: exit %d %v %s", w.name, w.size, s.Exit, err, s.Invalid)
		}
		names, err := filepath.Glob(filepath.Join(w.dir, "f*.txt"))
		if err != nil {
			t.Fatal(err)
		}
		want, got := 0, 0
		if _, err := fmt.Sscanf(w.size, "%d", &want); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			got += bytes.Count(b, []byte("edited ")) + bytes.Count(b, []byte("site NewName "))
		}
		if w.verify == nil {
			t.Fatal("no postcondition")
		}
		if err := os.WriteFile(names[0], []byte("wrong\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if w.verify() == nil {
			t.Error("wrong bytes passed verification")
		}
		if got != want {
			t.Errorf("%s %s changed %d lines, want %d", w.name, w.size, got, want)
		}
	}
	if n != 5 {
		t.Fatalf("exercised %d write workloads, want 5", n)
	}
}
