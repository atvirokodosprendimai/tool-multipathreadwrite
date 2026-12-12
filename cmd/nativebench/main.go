// Command nativebench runs the native performance baseline that
// docs/bench/native-baseline/PREREGISTRATION.md registers: the same workloads
// against two mrw binaries, interleaved, under a load gate and a wall budget,
// every timing kept. It measures processes, not agents: nothing here says what
// a task costs an agent.
//
//	nativebench -a RELEASE_BIN -b SOURCE_BIN -tree TAGGED_TREE -out DIR
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// seed is the fixtures' seed: every fixture is a function of it and its size.
const seed = 20261029

func main() {
	a := flag.String("a", "", "the release binary")
	b := flag.String("b", "", "the source build under test")
	tree := flag.String("tree", "", "this repository at the tagged tree, for R3")
	out := flag.String("out", "", "the result directory; raw/ is written inside it")
	runs := flag.Int("runs", 30, "timed runs per workload, size and binary")
	warm := flag.Int("warm", 5, "discarded warm-up runs per workload, size and binary")
	budget := flag.Duration("budget", 15*time.Minute, "the wall budget for the whole baseline")
	maxLoad := flag.Float64("max-load", 2.0, "a workload starts only below this 1-minute load average")
	loadWait := flag.Duration("load-wait", 10*time.Minute, "how long to wait for the load gate before stopping")
	flag.Parse()
	if *a == "" || *b == "" || *tree == "" || *out == "" || *runs < 1 || *warm < 0 {
		flag.Usage()
		os.Exit(2)
	}
	binOf = func(i int) string { return [2]string{*a, *b}[i] }
	r := &runner{bins: [2]string{*a, *b}, runs: *runs, warm: *warm, maxLoad: *maxLoad, loadWait: *loadWait, deadline: time.Now().Add(*budget)}
	if err := r.all(*tree, *out); err != nil {
		fmt.Fprintln(os.Stderr, "nativebench:", err)
		os.Exit(1)
	}
}

// sample is one timed run: the raw record kept for every run, failures included.
type sample struct {
	Workload string  `json:"workload"`
	Size     string  `json:"size"`
	Binary   string  `json:"binary"`
	Run      int     `json:"run"`
	WallNS   int64   `json:"wall_ns"`
	CPUNS    int64   `json:"cpu_ns"`
	MaxRSS   int64   `json:"max_rss_bytes"`
	Stdout   int     `json:"stdout_bytes"`
	Exit     int     `json:"exit"`
	Load     float64 `json:"load_before"`
	Invalid  string  `json:"invalid,omitempty"`
}

// cellRecord is one cell's boundaries: the load before and after it, its
// start and end, and whether the budget cut it short.
type cellRecord struct {
	Workload   string    `json:"workload"`
	Size       string    `json:"size"`
	LoadBefore float64   `json:"load_before"`
	LoadAfter  float64   `json:"load_after"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Cut        bool      `json:"cut_by_budget,omitempty"`
}

// workload is one (workload, size) cell: prepare runs untimed before each
// timed run, cmd is what is timed, both in dir.
type workload struct {
	name, size string
	dir        string
	prepare    func(bin int) error
	verify     func() error // untimed, after the process has exited
	args       func(bin int) []string
	state      func(bin int) string
	// largest marks a size the budget drops first (the pre-registration's
	// 1,000,000 lines and 500 hunks): these cells run last.
	largest bool
}

type runner struct {
	bins     [2]string
	runs     int
	warm     int
	maxLoad  float64
	loadWait time.Duration
	deadline time.Time
	samples  []sample
	stopped  string
	// raw and cells take each sample and each cell as it ends, so a later
	// failure loses nothing already measured.
	raw, cells *json.Encoder
}

func (r *runner) all(tree, out string) (err error) {
	if err := os.MkdirAll(filepath.Join(out, "raw"), 0o755); err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		enc  **json.Encoder
	}{{"samples.jsonl", &r.raw}, {"cells.jsonl", &r.cells}} {
		fh, err := os.Create(filepath.Join(out, "raw", f.name))
		if err != nil {
			return err
		}
		defer func() {
			if cerr := fh.Close(); err == nil {
				err = cerr
			}
		}()
		*f.enc = json.NewEncoder(fh)
	}
	// The summary is written on every way out, from whatever was measured.
	defer func() {
		if werr := r.write(out); err == nil {
			err = werr
		}
	}()
	work, err := os.MkdirTemp("", "nativebench-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	ctx, cancel := context.WithDeadline(context.Background(), r.deadline)
	defer cancel()
	ws, err := workloads(ctx, work, tree)
	if errors.Is(err, context.DeadlineExceeded) {
		r.stopped = "budget, preparing fixtures"
		return nil
	}
	if err != nil {
		return err
	}
	// The largest sizes run last, so a budget that runs out drops them first.
	sort.SliceStable(ws, func(i, j int) bool { return !ws[i].largest && ws[j].largest })
	for _, w := range ws {
		if r.stopped != "" {
			break
		}
		if err := r.cell(w); err != nil {
			return fmt.Errorf("%s %s: %w", w.name, w.size, err)
		}
	}
	return nil
}

// cell runs one workload: the load gate, the warm-ups, then the timed runs
// interleaved A, B, A, B so drift falls on both binaries.
func (r *runner) cell(w workload) (err error) {
	if !time.Now().Before(r.deadline) {
		r.stopped = fmt.Sprintf("budget, before %s %s", w.name, w.size)
		return nil
	}
	load, ok := r.gate(loadAvg)
	if !ok {
		r.stopped = fmt.Sprintf("load %.2f at %s %s", load, w.name, w.size)
		if !time.Now().Before(r.deadline) {
			r.stopped = fmt.Sprintf("budget, waiting for %s %s", w.name, w.size)
		}
		return nil
	}
	rec := cellRecord{Workload: w.name, Size: w.size, LoadBefore: load, Start: time.Now()}
	defer func() {
		rec.End, rec.LoadAfter = time.Now(), loadAvg(r.deadline)
		err = errors.Join(err, r.cells.Encode(rec))
	}()
	cut := func() error {
		rec.Cut = true
		r.stopped = fmt.Sprintf("budget, inside %s %s", w.name, w.size)
		return nil
	}
	for i := -r.warm; i < r.runs; i++ {
		for bin := 0; bin < 2; bin++ {
			if !time.Now().Before(r.deadline) {
				return cut()
			}
			err := w.prepare(bin)
			if !time.Now().Before(r.deadline) {
				return cut()
			}
			if err != nil {
				return err
			}
			s, err := r.time(w, bin)
			if errors.Is(err, context.DeadlineExceeded) {
				return cut()
			}
			if err != nil {
				return err
			}
			if i >= 0 {
				s.Run, s.Load = i, load
				// A zero exit can still mean the wrong bytes. Preserve the reason
				// and give consumers the same verdict used to stop this cell.
				if err := r.raw.Encode(struct {
					sample
					Valid bool `json:"valid"`
				}{s, s.Invalid == ""}); err != nil {
					return err
				}
				r.samples = append(r.samples, s)
			}
			if !time.Now().Before(r.deadline) {
				return cut()
			}
			if s.Invalid != "" {
				r.stopped = fmt.Sprintf("invalid %s %s %s: %s", w.name, w.size, s.Binary, s.Invalid)
				return errors.New(r.stopped)
			}
		}
	}
	return nil
}

// Pin both the setup and the timed arm to the showing policy for which the
// fixture was written, even when the caller's host withholds showings.
func benchEnv(state string) []string {
	return append(os.Environ(), "XDG_STATE_HOME="+state, "MRW_SHOWN=on", "MRW_MAX_COLS=0")
}

func (r *runner) time(w workload, bin int) (sample, error) {
	ctx, cancel := context.WithDeadline(context.Background(), r.deadline)
	defer cancel()
	c := exec.CommandContext(ctx, r.bins[bin], w.args(bin)...)
	c.WaitDelay = time.Second
	c.Dir = w.dir
	c.Env = benchEnv(w.state(bin))
	var stdout counter
	c.Stdout = &stdout
	miss := w.name == "R3" && w.size == "deep3000"
	var diagnostic readDiagnostic
	if miss {
		c.Stderr = &diagnostic
	}
	start := time.Now()
	err := c.Run()
	wall := time.Since(start)
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		return sample{}, err
	}
	s := sample{Workload: w.name, Size: w.size, Binary: []string{"A", "B"}[bin], WallNS: wall.Nanoseconds(), Stdout: stdout.n, Exit: code}
	if ps := c.ProcessState; ps != nil {
		s.CPUNS = (ps.UserTime() + ps.SystemTime()).Nanoseconds()
		s.MaxRSS = maxRSS(ps)
	}
	// R3's synthetic tree intentionally has no match. All other cells
	// measure successful work, including any write's exact resulting bytes.
	wantExit := 0
	if miss {
		wantExit = 1
	}
	if ctx.Err() != nil {
		s.Invalid = "budget expired"
	} else if s.Exit != wantExit {
		s.Invalid = fmt.Sprintf("exit %d, want %d", s.Exit, wantExit)
	} else if miss && !diagnostic.noMatch() {
		s.Invalid = "expected a no-match diagnostic"
	} else if w.verify != nil {
		if err := w.verify(); err != nil {
			s.Invalid = err.Error()
		}
	}
	return s, nil
}

// gate waits, bounded, for the 1-minute load average to fall below maxLoad.
func (r *runner) gate(measure func(time.Time) float64) (float64, bool) {
	until := r.deadline
	if end := time.Now().Add(r.loadWait); r.loadWait > 0 && end.Before(until) {
		until = end
	}
	var load float64
	for time.Now().Before(until) {
		load = measure(until)
		if !time.Now().Before(until) {
			break
		}
		if load < r.maxLoad {
			return load, true
		}
		if r.loadWait <= 0 {
			break
		}
		time.Sleep(min(15*time.Second, time.Until(until)))
	}
	return load, false
}

func loadAvg(deadline time.Time) float64 {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	b, err := exec.CommandContext(ctx, "sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return 99
	}
	f := strings.Fields(strings.Trim(strings.TrimSpace(string(b)), "{}"))
	if len(f) == 0 {
		return 99
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 99
	}
	return v
}

// An incomplete read also exits 1. Only the last diagnostic distinguishes
// it from a successful search of the no-match fixture (ADR-146).
type readDiagnostic struct{ tail []byte }

func (d *readDiagnostic) Write(p []byte) (int, error) {
	const limit = 4096
	n := len(p)
	d.tail = append(d.tail, p[max(0, n-limit):]...)
	d.tail = d.tail[max(0, len(d.tail)-limit):]
	return n, nil
}

func (d *readDiagnostic) noMatch() bool {
	msg := strings.TrimRight(string(d.tail), "\r\n")
	return strings.HasPrefix(msg[strings.LastIndexByte(msg, '\n')+1:], "mrw: no match:")
}

type counter struct{ n int }

func (c *counter) Write(p []byte) (int, error) { c.n += len(p); return len(p), nil }

// write makes the summary per cell from the samples already kept in
// raw/samples.jsonl:
// p25, p50, p75, p90 and max of wall time, the median CPU and the largest RSS.
func (r *runner) write(out string) error {
	type key struct{ w, size, bin string }
	cells := map[key][]sample{}
	var order []key
	for _, s := range r.samples {
		k := key{s.Workload, s.Size, s.Binary}
		if _, ok := cells[k]; !ok {
			order = append(order, k)
		}
		cells[k] = append(cells[k], s)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "| workload | size | binary | n | failed | p25 ms | p50 ms | p75 ms | p90 ms | max ms | cpu p50 ms | max rss MB | stdout B |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, k := range order {
		ss := cells[k]
		wall, cpu := make([]float64, 0, len(ss)), make([]float64, 0, len(ss))
		var rss int64
		failed := 0
		invalid := false
		for _, s := range ss {
			invalid = invalid || s.Invalid != ""
			wall = append(wall, float64(s.WallNS)/1e6)
			cpu = append(cpu, float64(s.CPUNS)/1e6)
			rss = max(rss, s.MaxRSS)
			if s.Exit != 0 {
				failed++
			}
		}
		if invalid || len(ss) != r.runs {
			fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | invalid | - | - | - | - | - | - | - |\n", k.w, k.size, k.bin, len(ss), failed)
			continue
		}
		sort.Float64s(wall)
		sort.Float64s(cpu)
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.1f | %d |\n",
			k.w, k.size, k.bin, len(ss), failed, pct(wall, 25), pct(wall, 50), pct(wall, 75), pct(wall, 90), wall[len(wall)-1], pct(cpu, 50), float64(rss)/1e6, ss[0].Stdout)
	}
	b.WriteString("\nNonzero exits are counted under failed, including the expected R3 deep3000 no-match exit 1. Incomplete or invalid cells have no percentiles.\n")
	if r.stopped != "" {
		fmt.Fprintf(&b, "\nstopped: %s\n", r.stopped)
	}
	return os.WriteFile(filepath.Join(out, "summary.md"), []byte(b.String()), 0o644)
}

// pct is the nearest-rank percentile of sorted values.
func pct(v []float64, p int) float64 {
	i := (p*len(v)+99)/100 - 1
	return v[max(0, min(i, len(v)-1))]
}

// lines is n generated lines, the same for every seed and n.
func lines(n int, rng *rand.Rand) []string {
	words := []string{"alpha", "beta", "gamma", "delta", "needle", "omega"}
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line %07d %s %d", i+1, words[rng.IntN(len(words)-1)], rng.IntN(1000))
	}
	return out
}

func writeLines(path string, ls []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(ls, "\n")+"\n"), 0o644)
}

// workloads builds every fixture under work and returns the cells in the
// order the pre-registration lists them.
func workloads(ctx context.Context, work, tree string) ([]workload, error) {
	rng := rand.New(rand.NewPCG(seed, seed))
	var ws []workload
	none := func(int) error { return nil }

	// R1: one 40-line range at the middle of a file of 100, 10,000 and 1,000,000 lines.
	for _, n := range []int{100, 10_000, 1_000_000} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Join(work, fmt.Sprintf("r1-%d", n))
		if err := writeLines(filepath.Join(dir, "f.txt"), lines(n, rng)); err != nil {
			return nil, err
		}
		from := max(1, n/2-20)
		spec := fmt.Sprintf("f.txt:%d-%d", from, from+39)
		ws = append(ws, workload{name: "R1", size: strconv.Itoa(n), dir: dir, prepare: none, state: stateOf(dir), largest: n == 1_000_000,
			args: func(int) []string { return []string{"read", spec} }})
	}
	// R2: W specs across W files of 1,000 lines.
	for _, w := range []int{1, 10, 100} {
		dir := filepath.Join(work, fmt.Sprintf("r2-%d", w))
		var specs []string
		for i := 0; i < w; i++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name := fmt.Sprintf("f%03d.txt", i)
			if err := writeLines(filepath.Join(dir, name), lines(1000, rng)); err != nil {
				return nil, err
			}
			specs = append(specs, name+":480-519")
		}
		ws = append(ws, workload{name: "R2", size: strconv.Itoa(w), dir: dir, prepare: none, state: stateOf(dir),
			args: func(int) []string { return append([]string{"read"}, specs...) }})
	}
	// R3: --grep over this repository at the tagged tree, and over a synthetic
	// 3,000-file tree of BenchmarkWalkDeep131's shape.
	ws = append(ws, workload{name: "R3", size: "repo", dir: tree, prepare: none, state: stateOf(work + "/r3-repo"),
		args: func(int) []string { return []string{"read", "--grep", "func Run", "."} }})
	deep := filepath.Join(work, "r3-deep")
	for br := 0; br < 10; br++ {
		d := deep
		for lvl := 0; lvl < 10; lvl++ {
			d = filepath.Join(d, fmt.Sprintf("l%d_%d", lvl, br))
		}
		for f := 0; f < 300; f++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := writeLines(filepath.Join(d, fmt.Sprintf("f%d.txt", f)), []string{"line one", "not here"}); err != nil {
				return nil, err
			}
		}
	}
	ws = append(ws, workload{name: "R3", size: "deep3000", dir: deep, prepare: none, state: stateOf(work + "/r3-deep-state"),
		args: func(int) []string { return []string{"read", "--grep", "needle", "."} }})

	writes, err := writeWorkloads(ctx, work, rng)
	if err != nil {
		return nil, err
	}
	ws = append(ws, writes...)
	// L1: R1 at 10,000 lines with a ledger of exactly E entries before every
	// run: E other files are read once into a template state home, which is
	// copied in before each run, since the timed read itself adds f.txt.
	for _, e := range []int{0, 1000, 10_000} {
		dir := filepath.Join(work, fmt.Sprintf("l1-%d", e))
		if err := writeLines(filepath.Join(dir, "f.txt"), lines(10_000, rng)); err != nil {
			return nil, err
		}
		var list strings.Builder
		for i := 0; i < e; i++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name := fmt.Sprintf("e/%05d.txt", i)
			if err := writeLines(filepath.Join(dir, name), []string{"x"}); err != nil {
				return nil, err
			}
			list.WriteString(name + "\n")
		}
		listPath := filepath.Join(work, fmt.Sprintf("l1-%d.list", e))
		if err := os.WriteFile(listPath, []byte(list.String()), 0o644); err != nil {
			return nil, err
		}
		state := stateOf(dir)
		template := func(bin int) string { return filepath.Join(dir, fmt.Sprintf("template-%d", bin)) }
		filled := [2]bool{}
		prepare := func(bin int) error {
			if !filled[bin] {
				filled[bin] = true
				// A state directory and an empty ledger first, so E = 0 is a
				// ledger of no entries and not a first use; then the E files.
				steps := [][]string{{"read", "--quiet", "f.txt"}, {"seen", "--forget"}}
				if e > 0 {
					steps = append(steps, []string{"read", "--quiet", "--files-from", listPath})
				}
				for _, args := range steps {
					c := exec.CommandContext(ctx, binOf(bin), args...)
					c.Dir, c.Env = dir, benchEnv(template(bin))
					c.Stdout = io.Discard
					if err := c.Run(); err != nil {
						return fmt.Errorf("%v: %w", args, err)
					}
				}
				got, err := ledgerEntries(ctx, binOf(bin), dir, template(bin))
				if err != nil {
					return fmt.Errorf("counting the template ledger: %w", err)
				}
				if got != e {
					return fmt.Errorf("the template ledger holds %d entries, want %d", got, e)
				}
			}
			if err := os.RemoveAll(state(bin)); err != nil {
				return err
			}
			return copyDir(ctx, template(bin), state(bin))
		}
		ws = append(ws, workload{name: "L1", size: strconv.Itoa(e), dir: dir, prepare: prepare, state: state,
			args: func(int) []string { return []string{"read", "f.txt:4981-5020"} }})
	}
	// C1: first use (an empty state home before every run) and warm use.
	c1 := filepath.Join(work, "c1")
	if err := writeLines(filepath.Join(c1, "f.txt"), lines(10_000, rng)); err != nil {
		return nil, err
	}
	cold := func(bin int) string { return filepath.Join(work, fmt.Sprintf("c1-cold-%d", bin)) }
	ws = append(ws, workload{name: "C1", size: "first", dir: c1, state: cold,
		prepare: func(bin int) error { return os.RemoveAll(cold(bin)) },
		args:    func(int) []string { return []string{"read", "f.txt:4981-5020"} }})
	ws = append(ws, workload{name: "C1", size: "warm", dir: c1, prepare: none, state: stateOf(c1),
		args: func(int) []string { return []string{"read", "f.txt:4981-5020"} }})
	return ws, nil
}

// State must stay outside the measured tree. In particular W2 searches ".".
func stateOf(dir string) func(int) string {
	return func(bin int) string { return fmt.Sprintf("%s-state-%d", dir, bin) }
}

func writeWorkloads(ctx context.Context, work string, rng *rand.Rand) ([]workload, error) {
	var ws []workload
	// W1: a plan of H one-line hunks over F files of 1,000 lines, each file put
	// back and shown (untimed) before every timed write (ADR-203).
	for _, hf := range [][2]int{{1, 1}, {50, 10}, {500, 50}} {
		h, f := hf[0], hf[1]
		dir := filepath.Join(work, fmt.Sprintf("w1-%d-%d", h, f))
		orig := map[string][]string{}
		want := map[string][]string{}
		var names []string
		var plan strings.Builder
		for i := 0; i < f; i++ {
			name := fmt.Sprintf("f%03d.txt", i)
			orig[name] = lines(1000, rng)
			want[name] = slices.Clone(orig[name])
			names = append(names, name)
		}
		for j := 0; j < h; j++ {
			name := names[j%f]
			line := 1 + (j/f)*(1000/((h+f-1)/f))
			want[name][line-1] = fmt.Sprintf("edited %d", j)
			fmt.Fprintf(&plan, "@@ %s %d replace\nedited %d\n", name, line, j)
		}
		planPath := filepath.Join(work, fmt.Sprintf("w1-%d-%d.plan", h, f))
		if err := os.WriteFile(planPath, []byte(plan.String()), 0o644); err != nil {
			return nil, err
		}
		state := stateOf(dir)
		prepare := func(bin int) error {
			for _, name := range names {
				if err := ctx.Err(); err != nil {
					return err
				}
				ls := orig[name]
				if err := writeLines(filepath.Join(dir, name), ls); err != nil {
					return err
				}
			}
			c := exec.CommandContext(ctx, binOf(bin), append([]string{"read"}, names...)...)
			c.Dir, c.Env = dir, benchEnv(state(bin))
			// A pipe, not the null device: a read whose answer goes to the null
			// device licenses nothing (ADR-133).
			c.Stdout = io.Discard
			return c.Run()
		}
		ws = append(ws, workload{name: "W1", size: fmt.Sprintf("%dh/%df", h, f), dir: dir, prepare: prepare, state: state, largest: h == 500, verify: verifyFiles(dir, want),
			args: func(int) []string { return []string{"write", "--no-check", planPath} }})
	}
	// W2: the same edit at 10 and 1,000 sites through --grep --sub.
	for _, sites := range []int{10, 1000} {
		dir := filepath.Join(work, fmt.Sprintf("w2-%d", sites))
		ls := lines(sites*10, rng)
		for i := 0; i < sites; i++ {
			ls[i*10] = fmt.Sprintf("site OldName %d", i)
		}
		prepare := func(int) error { return writeLines(filepath.Join(dir, "f.txt"), ls) }
		if err := prepare(0); err != nil {
			return nil, err
		}
		want := slices.Clone(ls)
		for i := range sites {
			want[i*10] = fmt.Sprintf("site NewName %d", i)
		}
		ws = append(ws, workload{name: "W2", size: strconv.Itoa(sites), dir: dir, prepare: prepare, state: stateOf(dir), verify: verifyFiles(dir, map[string][]string{"f.txt": want}),
			args: func(int) []string {
				return []string{"write", "--grep", `\bOldName\b`, "--sub", "NewName", "--no-check", "."}
			}})
	}

	return ws, nil
}

// Check the entire fixture outside the timer. Exit zero alone cannot prove
// that the intended edits landed and every other line stayed unchanged.
func verifyFiles(dir string, files map[string][]string) func() error {
	want := make(map[string]string, len(files))
	for name, ls := range files {
		want[name] = strings.Join(ls, "\n") + "\n"
	}
	return func() error {
		for name, expected := range want {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return err
			}
			if string(got) != expected {
				return fmt.Errorf("%s does not hold the expected edits", name)
			}
		}
		return nil
	}
}

// binOf is set by main before the fixtures are built, so a prepare step reads
// with the binary the timed run will write with.
var binOf = func(int) string { return "mrw" }

// ledgerEntries counts the files `mrw seen` lists in the state home: the
// lines after its header that name a file of dir.
func ledgerEntries(ctx context.Context, bin, dir, state string) (int, error) {
	c := exec.CommandContext(ctx, bin, "seen")
	c.Dir, c.Env = dir, benchEnv(state)
	out, err := c.Output()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(l, ".txt") && strings.Contains(l, " e/") {
			n++
		}
	}
	return n, nil
}

// copyDir copies the tree at from to to, files and directories only.
func copyDir(ctx context.Context, from, to string) error {
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
}
