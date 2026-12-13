// Package mcp serves mrw over the Model Context Protocol on stdio, so an agent
// that speaks MCP reaches the same engine the CLI reaches without shell access.
//
// The transport is deliberately hand-rolled. MCP over stdio is JSON-RPC 2.0
// with a handful of methods, and ADR-010 records the decision not to take an
// SDK dependency for a subset this small — mrw has exactly one dependency and
// keeping it that way is a property worth more than the code saved.
//
// Framing follows the specification's stdio transport: one JSON-RPC message per
// line, delimited by newlines, with no embedded newline inside a message. It is
// NOT the Language Server Protocol's Content-Length header, which is the shape
// this package was first written to by mistake and which no MCP host sends.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// legacyVersions are the handshake-era revisions mrw speaks, latest first
// (ADR-067). initialize answers the requested one when it is here, and the
// first otherwise — the lifecycle's "the latest version supported by the
// server". Claude Code 2.1.281 asks for 2025-11-25 (wire capture, 2026-09-24).
var legacyVersions = []string{"2025-11-25", "2025-06-18"}

// negotiate picks the version initialize answers with.
func negotiate(requested string) string {
	for _, v := range legacyVersions {
		if v == requested {
			return v
		}
	}
	return legacyVersions[0]
}

// The 2026-07-28 era (ADR-067 Decision 4). A request carrying
// _meta[metaVersion] is served per request; one without it is served exactly
// as before. mrw keeps no session state, so every version it lists is
// servable on any request — which is what keeps one supported list true on
// -32022, on server/discover and on a retry.
const (
	modernVersion          = "2026-07-28"
	metaVersion            = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities       = "io.modelcontextprotocol/clientCapabilities"
	codeUnsupportedVersion = -32022
)

// supportedVersions is every revision mrw speaks, latest first.
func supportedVersions() []string { return append([]string{modernVersion}, legacyVersions...) }

// era is what one request's _meta asks for. modern means the result is
// decorated with resultType, serverInfo and, on a list, caching hints.
type era struct{ modern bool }

// requestEra reads params._meta once. hasVersion reports whether the request
// named a version at all; a non-nil error refuses the request.
func requestEra(params json.RawMessage) (e era, hasVersion bool, refusal *rpcError) {
	var p struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil {
		return era{}, false, nil
	}
	raw, ok := p.Meta[metaVersion]
	if !ok {
		return era{}, false, nil
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		v = string(raw)
	}
	if !slices.Contains(supportedVersions(), v) {
		return era{}, true, &rpcError{Code: codeUnsupportedVersion, Message: "Unsupported protocol version",
			Data: map[string]any{"supported": supportedVersions(), "requested": v}}
	}
	if v != modernVersion {
		return era{}, true, nil
	}
	if caps := bytes.TrimSpace(p.Meta[metaCapabilities]); len(caps) == 0 || caps[0] != '{' {
		return era{}, true, &rpcError{Code: codeInvalidParams,
			Message: "invalid params: a " + modernVersion + " request must carry _meta " + metaCapabilities}
	}
	return era{modern: true}, true, nil
}

// modernResultMeta is the _meta every modern result carries.
func modernResultMeta() map[string]any {
	return map[string]any{"io.modelcontextprotocol/serverInfo": serverInfo()}
}

// decorate adds the modern result fields to m when the request was modern.
func (e era) decorate(m map[string]any) map[string]any {
	if e.modern {
		m["resultType"] = "complete"
		m["_meta"] = modernResultMeta()
	}
	return m
}

// Discovery and the tool list share ADR-067's cache hints. Extra roots
// make the instructions specific to this launch and expose local paths
// in the schemas, so neither result may be reused across launches.
func setCacheHints(result map[string]any) {
	if len(AllowedRoots) > 0 {
		result["ttlMs"], result["cacheScope"] = 0, "private"
		return
	}
	result["ttlMs"], result["cacheScope"] = 3_600_000, "public"
}

// discoverResult answers server/discover. It is modern-shaped whatever
// version the request named, because the method exists only in that era.
func discoverResult() map[string]any {
	result := map[string]any{
		"resultType":        "complete",
		"supportedVersions": supportedVersions(),
		"capabilities":      map[string]any{"tools": map[string]any{}},
		"_meta":             modernResultMeta(),
		"instructions":      instructionsText(),
	}
	setCacheHints(result)
	return result
}

// JSON-RPC 2.0 error codes, named so a reader does not have to look them up.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
)

// request is one incoming message. ID is a RawMessage rather than a concrete
// type because its ABSENCE is meaningful: a message without an id is a
// notification, and a notification must never be answered.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// response is one outgoing message. Result and Error are both RawMessage with
// omitempty so exactly one of them is ever encoded — a response carrying both
// is malformed, and a struct that makes that representable invites it.
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError carries a code AND a message. A code alone is not a valid JSON-RPC
// error object, and a host has nothing to show a user without the message.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	// Data carries the error's structured detail when the specification
	// defines one — UnsupportedProtocolVersion's supported/requested (ADR-067).
	Data any `json:"data,omitempty"`
}

// tool is one entry of tools/list. A host reads this list rather than the
// source, so a tool without an inputSchema is a tool it cannot call.
type tool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description"`
	InputSchema any    `json:"inputSchema"`
	// OutputSchema is generated from the type the handler returns, never
	// written beside it — see SchemaOf for the measured reason.
	OutputSchema any `json:"outputSchema,omitempty"`
	// Annotations tell a host what the tool DOES, and a host shows them to a
	// user before asking them to approve a call. An annotation that flatters
	// the tool is a lie the user acts on, so they are asserted by observation
	// in TestTheAnnotationsMatchWhatTheToolDoes rather than by reading them.
	Annotations any `json:"annotations,omitempty"`
	// Meta carries host-specific hints. `anthropic/maxResultSizeChars` tells
	// Claude Code how large a result may get; it is the SAME constant the read
	// path enforces, so the advertised limit and the enforced one cannot drift.
	Meta any `json:"_meta,omitempty"`
}

// Serve reads newline-delimited JSON-RPC from in and writes it to out until in
// is exhausted, answering for the checkout at root.
//
// It returns nil at a clean EOF: a host closing the pipe is how a session ends,
// not a failure. root is accepted here and unused until the tool handlers land,
// because the transport must be startable in a directory with no ledger, no
// plan and no git — a server that cannot say hello without touching the tree
// has coupled the wire to the filesystem.
func Serve(in io.Reader, out io.Writer, root string) error {
	// root binds the tool handlers to this checkout: the ledger they read and
	// write is the one the CLI uses for the same tree, which is what makes a
	// file read over MCP editable from a shell and the reverse.

	// A bufio.Reader rather than a bufio.Scanner: Scanner caps a token at 64 KB
	// by default, and a write plan travelling as a JSON string inside one
	// tools/call is exactly the message that exceeds it. A silent truncation of
	// an edit plan is the worst failure this package could have.
	r := bufio.NewReader(in)
	w := bufio.NewWriter(out)
	defer func() { _ = w.Flush() }()

	// ADR-121: a request is handled on its own goroutine, and the loop waits
	// for it to finish — so quick answers keep their order — or for a write to
	// release it as its check starts, so a ping or a read sent during a long
	// check is answered. Every line goes out through send, whole, one at a
	// time; at end of input the loop waits for every call in flight.
	var (
		mu       sync.Mutex
		writeErr error
		inflight sync.WaitGroup
	)
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		if writeErr == nil {
			writeErr = write(w, v)
		}
	}
	failed := func() error {
		mu.Lock()
		defer mu.Unlock()
		return writeErr
	}
	for {
		line, over, err := readLine(r, maxRequestBytes)
		if over {
			// ADR-104: answered, not read whole, and the session goes on.
			send(errorResponse(json.RawMessage("null"), codeInvalidRequest, fmt.Sprintf(
				"invalid request: the line is longer than %d bytes, the most this server reads as one message; "+
					"nothing in it was read as a request (the CLI, mrw write, has no such limit)", maxRequestBytes)))
		} else if line != "" {
			done, released := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(released) }) }
			inflight.Add(1)
			go func(line string) {
				defer inflight.Done()
				defer close(done)
				if resp, answer := handle(line, root, release, send); answer {
					send(resp)
				}
			}(line)
			select {
			case <-done:
			case <-released:
			}
		}
		if werr := failed(); werr != nil {
			inflight.Wait()
			return werr
		}
		if err != nil {
			inflight.Wait()
			if werr := failed(); werr != nil {
				return werr
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("mcp: reading stdin: %w", err)
		}
	}
}

// progressEvery is how often a call that carries a progress token hears
// notifications/progress while it runs (ADR-121): a host's idle window for a
// stdio server resets on one (BACKLOG "From ADR-113").
var progressEvery = 15 * time.Second

// startProgress sends notifications/progress for token every progressEvery
// until the returned stop is called; stop returns only once the sender has
// finished, so no progress can follow the call's answer.
func startProgress(token json.RawMessage, notify func(any)) (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(progressEvery)
		defer tick.Stop()
		start := time.Now()
		for n := 1; ; n++ {
			select {
			case <-quit:
				return
			case <-tick.C:
				notify(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{
					"progressToken": token, "progress": n,
					"message": fmt.Sprintf("mrw is still working (%ds)", int(time.Since(start).Seconds())),
				}})
			}
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}

// progressToken is a request's params._meta.progressToken, or nil.
func progressToken(params json.RawMessage) json.RawMessage {
	var p struct {
		Meta struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil || len(p.Meta.ProgressToken) == 0 || string(p.Meta.ProgressToken) == "null" {
		return nil
	}
	return p.Meta.ProgressToken
}

// maxRequestBytes is the longest request line Serve reads as one message
// (ADR-104). ReadString grew without limit, so one line with no newline was held
// whole; past this the line is answered -32600 and the rest of it discarded. A
// plan an MCP host sends travels as one JSON line, so the limit is generous; a
// variable so a test can lower it.
var maxRequestBytes = 64 << 20

// readLine reads one line of at most limit bytes, its newline included. A longer
// line is read to its end and dropped: over reports it, and line is empty.
func readLine(r *bufio.Reader, limit int) (line string, over bool, err error) {
	var b []byte
	for {
		frag, e := r.ReadSlice('\n')
		if !over {
			if len(b)+len(frag) > limit {
				over, b = true, nil
			} else {
				b = append(b, frag...)
			}
		}
		if errors.Is(e, bufio.ErrBufferFull) {
			continue
		}
		return string(b), over, e
	}
}

// write encodes one response and terminates it with a newline. Nothing else is
// ever written to out: the specification requires that a server write nothing
// to stdout that is not a valid MCP message, and this binary prints to stdout
// everywhere else, so that rule is a live constraint rather than boilerplate.
// Diagnostics belong on stderr.
func write(w *bufio.Writer, resp any) error {
	b, err := json.Marshal(resp)
	if err != nil {
		// Marshalling our own response failed, so there is nothing valid to
		// say on stdout. Failing the session is better than emitting garbage
		// a host would have to guess about.
		return fmt.Errorf("mcp: encoding response: %w", err)
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("mcp: writing response: %w", err)
	}
	// Flush per message: a host is waiting on this line before it sends the
	// next one, so a buffered response is a deadlock.
	return w.Flush()
}

// handle turns one input line into at most one response. The bool reports
// whether anything should be written at all, which is how notifications stay
// silent — the distinction a plain "return a response" signature cannot make.
func handle(line string, serveRoot string, release func(), notify func(any)) (response, bool) {
	line = strings.TrimRight(line, "\r\n")
	// ADR-128: a UTF-8 byte-order mark before a message is not part of it. A
	// Windows host writes one at the start of a text stream, and the first
	// request — initialize — was a parse error.
	line = strings.TrimLeft(line, "\xef\xbb\xbf") // every one: a host may write two (issue #537)
	if strings.TrimSpace(line) == "" {
		// A blank line carries no message. Answering it with an error would
		// put a complaint on the wire about something nobody sent.
		return response{}, false
	}

	var req request
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		// The id is unknowable in a message that did not parse, so it is null
		// per JSON-RPC. This is answered rather than dropped: a host that sees
		// a closed pipe cannot tell a crash from a refusal.
		// A JSON array IS valid JSON and is not a message: the 2025-06-18
		// revision dropped batching, so it is refused — but as an invalid
		// REQUEST, because calling it a parse error misdescribes the input.
		if strings.HasPrefix(strings.TrimSpace(line), "[") {
			return errorResponse(json.RawMessage("null"), codeInvalidRequest,
				"invalid request: a JSON array is not a message — this protocol revision does not batch"), true
		}
		return errorResponse(json.RawMessage("null"), codeParse, "parse error: the line is not valid JSON"), true
	}

	// No id means a notification. It gets no response even when it is wrong,
	// which includes notifications/initialized — answering that one is a
	// protocol violation some hosts treat as fatal.
	if len(req.ID) == 0 {
		// ADR-128: a host's cancel stops the call it names while that call is
		// still running; nothing is answered either way.
		if req.Method == "notifications/cancelled" {
			cancelCall(req.Params)
		}
		return response{}, false
	}

	// MCP: a request id MUST NOT be null. It is answered as an invalid request,
	// with the null id it arrived with, and never dispatched (ADR-067).
	if string(req.ID) == "null" {
		return errorResponse(req.ID, codeInvalidRequest, "invalid request: an id must not be null"), true
	}

	// MCP: a request id is a string or an integer (2025-11-25, basic). Any
	// other JSON — true, 1.5, an object — was dispatched and its answer echoed
	// it back, pairing a response with nothing a host could have sent (ADR-078).
	if !validRequestID(req.ID) {
		return errorResponse(json.RawMessage("null"), codeInvalidRequest, "invalid request: an id must be a string or an integer"), true
	}

	if req.JSONRPC != "2.0" {
		return errorResponse(req.ID, codeInvalidRequest, `invalid request: jsonrpc must be "2.0"`), true
	}

	// initialize always selects the legacy era, whatever _meta it carries
	// (ADR-067: precedence 2). Every other method takes its era from _meta.
	if req.Method == "initialize" {
		return resultResponse(req.ID, initializeResult(req.Params))
	}
	e, hasVersion, refusal := requestEra(req.Params)
	if refusal != nil {
		return response{JSONRPC: "2.0", ID: req.ID, Error: refusal}, true
	}

	switch req.Method {
	case "server/discover":
		// Without a version it is malformed, which a dual-era client reads
		// as "legacy" and answers with initialize.
		if !hasVersion {
			return errorResponse(req.ID, codeInvalidParams, "invalid params: server/discover must carry _meta "+metaVersion), true
		}
		return resultResponse(req.ID, discoverResult())
	case "tools/call":
		// ADR-170: with the tools off nothing is read, written or recorded;
		// the refusal names the switch, in either era.
		if ToolsOff {
			return errorResponse(req.ID, codeMethodNotFound, toolsOffRefusal), true
		}
		// The handlers are adapters over the same engine functions cmd/mrw
		// calls; the root is what binds them to this checkout. The era goes
		// in, because a modern result is decorated INSIDE the call, where
		// every ceiling measurement can reserve room for it.
		if tok := progressToken(req.Params); tok != nil {
			stop := startProgress(tok, notify)
			defer stop()
		}
		ctx, finished := registerCall(req.ID)
		defer finished()
		res, rpcErr := callToolCtx(ctx, serveRoot, req.Params, e.modern, release)
		if rpcErr != nil {
			return response{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}, true
		}
		return resultResponse(req.ID, res)
	case "ping":
		// The spec's ping utility: "The receiver MUST respond promptly with an
		// empty response". Hosts send these on a timer to check connection
		// health, and a server that errors every health check is one a host is
		// entitled to drop — so this is a base-protocol obligation, not a
		// capability the ADR chose not to implement. 2026-07-28 removed it; a
		// modern client does not send it, and answering costs nothing.
		// https://modelcontextprotocol.io/specification/2025-06-18/basic/utilities/ping
		return resultResponse(req.ID, e.decorate(map[string]any{}))
	case "tools/list":
		list := map[string]any{"tools": tools()}
		if ToolsOff {
			list["tools"] = []tool{}
		}
		if e.modern {
			setCacheHints(list)
		}
		return resultResponse(req.ID, e.decorate(list))
	default:
		// tools/call lands here until T2 implements the handlers. Declaring the
		// schemas before implementing them keeps tools/list honest from the
		// first commit; answering the call with method-not-found keeps the
		// server honest in the meantime.
		return errorResponse(req.ID, codeMethodNotFound, "method not found: "+req.Method), true
	}
}

// initializeResult is the whole lifecycle response, not just a version. A reply
// carrying only protocolVersion parses as JSON and still fails negotiation,
// because a host that sees no tools capability never calls tools/list.
func initializeResult(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	// A missing or malformed params is answered with the latest version, not
	// refused: the handshake is how a host learns what this server speaks.
	_ = json.Unmarshal(params, &p)
	return map[string]any{
		"protocolVersion": negotiate(p.ProtocolVersion),
		"serverInfo":      serverInfo(),
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		// The lifecycle spec's field for "how to drive this server". It is the
		// only documentation an MCP-only caller has: it is in a checkout it did
		// not clone from here, so the format has to travel on the wire.
		"instructions": instructionsText(),
	}
}

// serverInfo says what mrw is: the one Implementation every era reports.
func serverInfo() map[string]any {
	return map[string]any{
		"name":        "mrw",
		"title":       "mrw",
		"version":     Version,
		"description": "Reads many file ranges and applies many edits in one call, with a verdict for every edit.",
	}
}

// Version is what the server reports as its own version during initialize. The
// command sets it from the binary's stamp so the wire and `mrw --version` agree.
var Version = "dev"

// ToolsOff is set by `mrw mcp` unless the switch is on (ADR-170): the server
// then lists no tools and refuses every call. Zero is on, so a caller of Serve
// that never meets the subcommand keeps serving.
var ToolsOff bool

// tools declares the surface. The handlers land in T2; the schemas are declared
// here so a host reading tools/list is never told about a tool that does not
// exist, nor left ignorant of one that does.
func tools() []tool {
	return []tool{
		{
			Name:  "mrw_read",
			Title: "Read file ranges",
			// No outputSchema, on purpose: this tool returns no
			// structuredContent (ADR-023, readResult), and the specification
			// makes a declared schema a promise to return one.
			Annotations: map[string]any{
				"title":           "Read file ranges",
				"readOnlyHint":    true,
				"destructiveHint": false,
				"idempotentHint":  true,
				"openWorldHint":   false,
			},
			Meta: map[string]any{"anthropic/maxResultSizeChars": MaxResultChars},
			Description: triggerRule +
				" One mrw_read serves every site, and each served line is recorded so " +
				"mrw_write may later edit it — served lines record nothing until you acknowledge " +
				"them (see ack). Specs use mrw's own syntax: path, path:10-20, path:A,+N for the line A " +
				"plus the N lines after it, path:/regexp/ so the read " +
				"finds its own site, or path:$ for the last line. A read too large for one answer " +
				"can come back as a PAGE, not a failure: the lines that fit, a -- PARTIAL: line, and a " +
				"next_read spec for the rest. Send it back as specs: [next_read], with the same root if you set one, until next_read is absent, which means there is no further page; " +
				"a spec that missed or a cap that withheld lines is counted in the receipt's problems, and you may only edit lines a page served. " +
				"The served text is the first text block; the receipt (observed spans, problems, " +
				"next_read) is the second, as JSON. " +
				"Set `grep` to a regexp to FIND files you cannot name: it walks the paths " +
				"(or the whole root) and serves every match, and returns an index of matching " +
				"files when the matches are too large to serve. " +
				"With a shell and mrw on PATH, prefer the CLI `mrw read` — it also has " +
				"--context, and `mrw --root DIR read` for any checkout (--root BEFORE the " +
				"subcommand; after `read`, -C is the context flag). Prefer THIS tool with no " +
				"shell. " + markRule,
			InputSchema: map[string]any{
				"type": "object",
				// ADR-093: the schema says what the server enforces — an
				// argument not declared below is refused by name.
				"additionalProperties": false,
				"properties": map[string]any{
					"specs": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "One or more range specs, e.g. internal/x/y.go:40-60. With `grep` or `ast_grep` set these are DIRECTORIES OR FILES TO SEARCH instead, carry no range, and may be omitted to search the whole root.",
						// A worked value, not a sentence about one. The three
						// address forms in one list, because a caller who sees
						// only a line range will make a second call to find the
						// line it should have asked for by regexp.
						"examples": []any{exampleReadSpecs},
					},
					"grep": map[string]any{
						"type":        "string",
						"description": "A regexp. Walks the paths in `specs` (or the whole root when they are omitted) and serves every matching range, so you can find files you cannot name. If the matches are too large to serve you get an INDEX instead — one spec per matching file, no content — which you send back as `specs` to read the ones you want. A path in `specs` may not carry a range when this is set: a range and a grep are two answers to one question.",
						"examples":    []any{"func Serve\\(", "TODO|FIXME"},
					},
					"ast_grep": map[string]any{
						"type":        "string",
						"description": "A structural pattern for the ast-grep CLI on PATH. Walks like grep, maps hits to line ranges, and serves them through the same read; too large to serve, it answers with an INDEX that `after` pages, as grep's does. Missing ast-grep names ast-grep. A hit in a file whose lines end in \\r alone is reported, not served; read that file directly. Do not set grep at the same time: they are two sources of specs.",
						"examples":    []any{"fmt.Println($A)"},
					},
					"exclude": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Globs to skip, matched against BOTH the root-relative path and the basename. Refused without `grep` or `ast_grep`: there is nothing to exclude from. Note that `*` does not cross a separator, which is why the basename is matched too: \"*_test.go\" against the full path alone matches no test file anywhere below the root.",
						"examples":    []any{[]any{"*_test.go", "vendor"}},
					},
					"no_ignore": map[string]any{
						"type":        "boolean",
						"description": "Walk what the walk skips by default: the ignore rules, nested repositories and the binary check; a name Windows will not keep (`trail.`, `aux.txt`) stays skipped. By default a grep or ast_grep walk inside a git checkout skips what .gitignore and .git/info/exclude ignore and does not enter a directory holding its own .git (a nested repository, as git does not), and any walk skips a binary file (a UTF-16/32 BOM, or a NUL in the first 8 KiB); the answer counts what mrw's rules skipped under `skipped` — under ast_grep, what ast-grep pruned itself is not counted. Refused without `grep` or `ast_grep`. A path you name is walked either way.",
					},
					"max_lines": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"description": "Serve at most this many lines of each spec, as `mrw read --max-lines`. Lines past it are reported WITHHELD and license nothing; 0 serves each file's header alone. A capped read still too large for one answer is refused, never paged past the cap.",
						"examples":    []any{40},
					},
					"stat": map[string]any{
						"type":        "boolean",
						"description": "Serve each file's header — lines, bytes and sha — and no content, as `mrw read --stat`. It licenses no write.",
					},
					"count": map[string]any{
						"type":        "boolean",
						"description": "With `grep`: serve each matching file's header and how many of its lines match, then a total, as `mrw read --grep P --count`, and put each file's count in the receipt's `counts`. No line is served, so it licenses no write. Refused without `grep`, and beside `ast_grep`, `stat` or `max_lines`.",
					},
					"max_cols": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"description": "Cut a line longer than this many characters to a window of that width centred on the first match of the read's pattern (the start otherwise), holding the whole match when it fits, marked `[cols A-B of L]`, as `mrw read --max-cols`; 0 cuts nothing. A line served cut is in no checkpoint and licenses no write: read it without max_cols to edit it. A page and its continuation are cut only if each call sends it. Refused beside `count`, which serves no line.",
						"examples":    []any{200},
					},
					"files_from": map[string]any{
						"type":        "string",
						"description": "A file inside the root holding one spec a line, as `mrw read --files-from FILE`: blank lines and # comments are skipped. Not together with specs, grep or ast_grep. `-` is refused: stdin carries the protocol.",
						"examples":    []any{"read.specs"},
					},
					"if_changed": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "Re-read a file you read earlier: an object of path to the sha you hold, 8 to 64 hex digits of its sha256 (the 8 a header prints are enough), as `mrw read --if-changed`. Each spec of a file that still has that sha is answered with one line, `==> PATH  unchanged since sha SHA — N lines, B bytes not served`, instead of its text, with no checkpoint, and listed in the receipt's `unchanged`; a file that changed is served as ever. An unchanged answer records nothing, so it licenses no write, and it is not an error. A path no spec of the call serves is refused, except under `grep` or `ast_grep`, where a file the walk did not reach is named, not refused. Not together with count, stat, quiet, sub or rewrite. A JSON object keeps the last of a repeated key, so two guards on one file cannot be told apart here. The index of a grep too large to serve is not judged: send `if_changed` with the specs you resend. A page's next_read is one plain spec: send it as `specs: [next_read]` with `if_changed` again to have it judged.",
						"examples":             []any{map[string]any{"internal/x/y.go": "8dc37337"}},
					},
					"root": map[string]any{
						"type":        []any{"string", "null"},
						"description": rootDescription(),
					},
					"ack": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "The checkpoint ids from a previous read that served lines. A served answer brackets each run of lines with `-- ck <id> open lines A-B (N lines follow)` and `-- ck <id> close`, and licenses NO write until you send its ids back here. " + AckRule + " Omit an id and its lines stay unwritable, which is the point: a host can cut a result before you see it, and mrw cannot tell.",
						"examples":    []any{[]any{"3f8a1c4d90b27e56"}},
					},
					"after": map[string]any{
						"type":        "string",
						"description": "Resume a paged index: send the SAME `grep` or `ast_grep` again with this set to the `next_index` the previous call returned, and matching files at or before it are skipped. Files are walked in path order, so this is a position you can read rather than an opaque cursor. Repeat until `next_index` is empty.",
					},
					"sub": map[string]any{
						"type":        "string",
						"description": "With `grep`: return a PLAN instead of lines, as `mrw read --grep P --sub R`: each matching line rewritten by this replacement (Go regexp: $1 and ${name} expand, $$ is a literal dollar, and a reference to a group the pattern does not define is refused; \"\" deletes the match), one replace hunk per line that changes, as the answer's text and nothing else. The planned lines are licensed without an ack: nothing is shown, so there is nothing to acknowledge, and each hunk carries the file's sha, so the plan applies to that version or to none. Pass the text to mrw_write as `plan`, or skip the read and call mrw_write with `grep` and `sub`. A plan too large for one answer is refused, not paged. Refused without `grep`, beside `ast_grep`, and beside `count`, `stat`, `quiet`, `max_cols`, `max_lines`, `files_from` and `after`.",
						"examples":    []any{"New"},
					},
					"rewrite": map[string]any{
						"type":        "string",
						"description": "With `ast_grep`: return a PLAN of ast-grep's own rewrite of each match to this replacement (its $A metavariables expand; \"\" deletes the match), as `mrw read --ast-grep P --rewrite R`: one replace hunk per span of changed lines, licensed as `sub`'s are, with the line after each span. Passed to mrw_write as `plan` in a later call, the plan is judged like any other: where the line after is licensed and not shown (the lines a write produced, a `quiet` read's, a plan from an earlier call), a multi-line replace that ends before the last line is refused until the line after it is shown (ADR-208). `mrw_write` with `ast_grep` and `rewrite` makes and applies it in one call and is not refused for it. Matches that overlap are refused. Refused without `ast_grep` and beside the arguments `sub` is refused beside.",
						"examples":    []any{"bar($B, $A)"},
					},
					"quiet": map[string]any{
						"type":        "boolean",
						"description": "License what the read serves and return no line of it, as `mrw read --quiet`: each file's header and `-- licensed N line(s) in M file(s)`. For lines you already know. It licenses at once, with no ack, because nothing is shown for a host to cut. Refused beside `count`, `stat`, `sub` and `rewrite`.",
					},
				},
				"required": []string{},
			},
		},
		{
			Name:         "mrw_write",
			Title:        "Apply an edit plan",
			OutputSchema: writeSchema(),
			Annotations: map[string]any{
				"title": "Apply an edit plan",
				// It writes files. A host shows this before asking a user to
				// approve the call, so understating it is a lie they act on.
				"readOnlyHint":    false,
				"destructiveHint": true,
				// Not idempotent: once a plan lands the ledger knows the files
				// wholly, so a re-sent plan whose hunks still validate — an
				// insert-after, for one — applies a second time (ADR-113).
				"idempotentHint": false,
				"openWorldHint":  false,
			},
			Meta: map[string]any{"anthropic/maxResultSizeChars": MaxResultChars},
			Description: triggerRule +
				" Every edit travels in ONE plan and every hunk gets a verdict, so " +
				"a replacement that matched nothing is reported rather than silently skipped. All " +
				"or nothing: if any hunk fails validation, nothing is written. Every address resolves against " +
				"the ORIGINAL file, so several hunks in one file need no offset arithmetic. mrw " +
				"will not edit a line it has not served you — read it with mrw_read first. If you " +
				"can run shell commands, prefer the CLI `mrw write`. With check: true, after any write that lands, a " +
				"prose-only one included, this tool runs the project's check and returns its verdict in `check`: a check that " +
				"ran and failed is not an error — the write applied, and the tree is changed and unverified — while one that " +
				"could not run (no check declared or inferred, no shell) is an error with the applied receipt (ADR-205). " +
				"Without check: true no check runs (ADR-187); then runs steps declared in .quality-harness.json after the write, and after a passing check when check: true. " +
				"The write lands before the check runs, so after a lost answer read " +
				"the files before re-sending the plan. Prefer THIS tool with no shell; it needs no --json because " +
				"its answer is already structured. " + markRule,
			InputSchema: map[string]any{
				"type": "object",
				// ADR-093, as for mrw_read.
				"additionalProperties": false,
				"properties": map[string]any{
					"root": map[string]any{
						"type":        []any{"string", "null"},
						"description": rootDescription(),
					},
					"ack": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "The checkpoint ids from the read this plan was written against. An unacknowledged serve licenses nothing, so a hunk addressing lines you have not acknowledged is refused. " + AckRule,
						"examples":    []any{[]any{"3f8a1c4d90b27e56"}},
					},
					"check": map[string]any{
						"type":    "boolean",
						"default": false,
						"description": "Run the project's check after any write that lands, prose-only included, as `mrw write --check` " +
							"does: .quality-harness.json declares it or a go.mod infers it, and with neither the answer is an error " +
							"with the applied receipt and `check.ran` false (ADR-205). Default false " +
							"(ADR-187): no check runs and the harness is not read unless `then` names a step. " +
							"The verdict is the receipt's `check`.",
					},
					"then": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
						"description": "Names of steps declared in .quality-harness.json \"steps\", run in order — the CLI's --then. With check: true " +
							"they run after a write that landed and whose check passed, and are not run when that check fails or cannot run; " +
							"without check they run on their own after the write that landed (not when its read ledger could not be updated). A name the project " +
							"did not declare refuses the write. A step that ran and failed is data; one that could not start " +
							"is an error. Verdicts are the receipt's `then`. No ad-hoc command: --then-sh is CLI-only.",
						"examples": []any{[]any{"vet"}},
					},
					"dry_run": map[string]any{
						"type": "boolean",
						"description": "Validate and report without writing anything. The receipt is the " +
							"same shape, with dry_run true and no file written; a grep+sub or ast_grep+rewrite dry run " +
							"adds each change as hunks[].before and after.",
					},
					"echo_pad": map[string]any{
						"type":    "integer",
						"default": 0,
						"description": "Print N lines after an applied body so a surviving closer is visible. " +
							"Default 0. Not a checker: a closer in the pad does not fail the hunk. Negative is refused.",
					},
					"strict_balance": map[string]any{
						"type":    "boolean",
						"default": false,
						"description": "Refuse a single-line replace on a non-prose path whose line's {} () [] do not " +
							"balance and whose body does not match them — the wrap-tail shape. A refusal is a failed " +
							"hunk: siblings skip, nothing is written. Off by default; the same hunk then applies with " +
							"a balance row. Braces inside string literals count, so drop it for that plan.",
					},
					"format": map[string]any{
						"type":        "string",
						"enum":        []string{"plan", "apply_patch", "search_replace"},
						"default":     "plan",
						"description": "plan (default) is the native @@ document. apply_patch compiles a Codex *** Begin Patch document. search_replace compiles an Aider SEARCH/REPLACE document; a block that quotes every line it replaces, exactly and matching once, needs no read first (end a multi-line block with the closer you keep, or read the line after it). Both use the same compile→Parse→Apply path as write --format. git is refused.",
					},
					"plan": map[string]any{
						"type": "string",
						"description": "The plan document (omit it only when `grep` with `sub`, or `ast_grep` with `rewrite`, makes the plan). Each hunk is a header line " +
							"`@@ <path> <address> <op> [guards]` followed by its body lines. " +
							"Ops: replace, insert-after, insert-before, delete, create, unlink, rename. " +
							"unlink takes address `-` and no body; rename takes address `-` and one body line, the destination path. Among line-range ops, ONLY delete may carry no body: an empty file is `@@ new.txt 0 " +
							"create body=0`, and a bare create with nothing under it is " +
							"refused, because a lost body reads exactly like one never " +
							"written. body=@path loads the body from a root-relative file. from=PATH:ADDR copies " +
							"the lines N, N-M, A,+N, $ or N-$ of a file you have read, as it was before the plan, in place " +
							"of a body: refused unless you were served those lines; with a delete of the same range it moves a block. An address " +
							"is a line number, an N-M range, A,+N (the line A plus the N lines " +
							"after it, refused if it runs past the last line), $ for the last " +
							"line, or a pattern — " +
							"/regexp/ or /from/,/to/. The START pattern must match EXACTLY ONE " +
							"line; none or several fails that hunk, naming the lines it matched, unless " +
							"occurrence=N picks the Nth match — refused unless every match before it was served. " +
							"The END is a DELIMITER, not a site: the first match at or after the " +
							"start, so it may match many times. Addresses " +
							"resolve against the ORIGINAL file. Guards: sha=<hex> is checked on every op; " +
							"lines=<n> and anchor=\"<text>\" are refused on create, unlink and rename. " +
							"sha= and lines= are always optional. " +
							"anchor= is REQUIRED on a replace addressing more than one " +
							"line, and may be omitted elsewhere. An anchor is worth most " +
							"taken from the NNN| content a read printed. A replace of more than one line also needs " +
							"the line after its range served, unless the range ends at the file's last line. " +
							"Pass the ck ids from that read as ack; a serve licenses nothing until you do. " +
							"A body line beginning with @@ needs body=<n> raw=true.",
						// The format is bespoke and no model has it in training
						// data (ADR-009's premise), so one plan that really
						// applies is worth more than the paragraph above it.
						// TestEveryEmbeddedExamplePlanReallyApplies dry-runs it.
						"examples": []string{examplePlan},
					},
					"grep": map[string]any{
						"type":        "string",
						"description": "A regexp. With `sub`, and in place of `plan`: walk the root, rewrite each matching line, and apply the plan that makes as ONE plan, as `mrw write --grep P --sub R`: every site, one verdict per hunk, nothing written if any fails or any matching file could not be read. The same change at many sites with none of them in your context. Use dry_run first to see it.",
						"examples":    []any{"\\bOld\\b"},
					},
					"sub": map[string]any{
						"type":        "string",
						"description": "With `grep`: the replacement for each matching line (Go regexp: $1 and ${name} expand, $$ is a literal dollar, and a reference to a group the pattern does not define is refused; \"\" deletes the match). It rewrites one line for one line, so it holds no line break. Refused without `grep`, and beside `plan` or `format`.",
						"examples":    []any{"New"},
					},
					"ast_grep": map[string]any{
						"type":        "string",
						"description": "A structural pattern for the ast-grep CLI on PATH. With `rewrite`, and in place of `plan`: apply ast-grep's own rewrite of every match as one plan, as `mrw write --ast-grep P --rewrite R`. Matches that overlap are refused. Missing ast-grep names ast-grep.",
						"examples":    []any{"foo($A, $B)"},
					},
					"rewrite": map[string]any{
						"type":        "string",
						"description": "With `ast_grep`: the replacement for each match (its $A metavariables expand; \"\" deletes the match). Refused without `ast_grep`, and beside `grep`.",
						"examples":    []any{"bar($B, $A)"},
					},
					"exclude": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Globs to skip in the walk of `grep` or `ast_grep`, matched against BOTH the root-relative path and the basename. Refused without one of them.",
						"examples":    []any{[]any{"*_test.go", "vendor"}},
					},
					"no_ignore": map[string]any{
						"type":        "boolean",
						"description": "In the walk of `grep` or `ast_grep`, walk what the ignore rules, the binary check and nested repositories skip; a name Windows will not keep stays skipped. Refused without one of them.",
					},
					"paths": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Root-relative files and directories the walk of `grep` or `ast_grep` starts at, as the CLI's paths after `mrw write --grep P --sub R`; omitted, the whole root is walked. A path outside the root is refused, and a path carries no range. Refused without `grep` or `ast_grep`.",
						"examples":    []any{[]any{"internal", "cmd/app/main.go"}},
					},
				},
				"required": []string{},
			},
		},
	}
}

// resultResponse marshals a successful result. A marshalling failure is
// reported to the caller as an internal error rather than silently dropped.
func resultResponse(id json.RawMessage, result any) (response, bool) {
	b, err := json.Marshal(result)
	if err != nil {
		return errorResponse(id, codeInternal, "could not encode result: "+err.Error()), true
	}
	return response{JSONRPC: "2.0", ID: id, Result: b}, true
}

// errorResponse builds an error reply carrying both a code and a message.
func errorResponse(id json.RawMessage, code int, msg string) response {
	return response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// jsonNumber splits a JSON number into its integer digits, its fraction digits
// and its exponent.
var jsonNumber = regexp.MustCompile(`^-?([0-9]+)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$`)

// validRequestID reports whether id is a JSON string or a number whose value is
// an integer. MCP's RequestId is `string | integer`, and JSON Schema's integer is
// a value, not a spelling, so 1.0 and 1e3 are integers: a check on the literal
// refused a conforming client's request (the review of #239). The id is judged
// from its digits and echoed exactly as sent, so no value is rounded on the way.
func validRequestID(id json.RawMessage) bool {
	var s string
	if json.Unmarshal(id, &s) == nil {
		return lossless(bytes.TrimSpace(id))
	}
	m := jsonNumber.FindSubmatch(id)
	return m != nil && integral(m[1], m[2], m[3])
}

// lossless reports whether the JSON string raw decodes with nothing replaced.
// encoding/json turns invalid UTF-8 and an unpaired surrogate escape into
// U+FFFD without an error, so "\ud800", "\udc00" and "�" decoded to one
// id, and a cancel for one stopped the call of another (the Codex review of
// #343). An id that cannot be decoded as sent is not a valid request id.
func lossless(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		r := hex4(raw[i+1 : i+5])
		i += 4
		switch {
		case r >= 0xDC00 && r <= 0xDFFF:
			return false
		case r >= 0xD800 && r <= 0xDBFF:
			if i+7 > len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			if lo := hex4(raw[i+3 : i+7]); lo < 0xDC00 || lo > 0xDFFF {
				return false
			}
			i += 6
		}
	}
	return true
}

// hex4 reads four hex digits; json.Unmarshal has already accepted them.
func hex4(b []byte) uint64 {
	n, _ := strconv.ParseUint(string(b), 16, 32)
	return n
}

// integral reports whether whole.frac × 10^exp is an integer. Only the
// trailing zeros of the digits matter: the value is an integer when the
// exponent carries the point past every non-zero fraction digit. An exponent
// too long to parse is decided by its sign, which is all that matters then.
func integral(whole, frac, exp []byte) bool {
	digits := string(whole) + string(frac)
	sig := strings.TrimRight(digits, "0")
	if strings.TrimLeft(sig, "0") == "" {
		return true // zero, however it is spelled
	}
	// By exponentPlus, as callKey reduces it: an int sum of an exponent near
	// MaxInt64 and the trailing zeros overflowed, so 10e9223372036854775807 was
	// refused while 1e9223372036854775808, the same value, was accepted, and a
	// cancel spelled one way missed the call spelled the other (the Codex
	// review of #343).
	return !strings.HasPrefix(exponentPlus(exp, int64(len(digits)-len(sig))-int64(len(frac))), "-")
}

// exponentPlus returns exp + adj as a canonical decimal string. adj is a digit
// count, bounded by the 64 MiB request line, so it is far below 10^18. It
// works in time linear in exp's length: big.Int's decimal conversion is
// quadratic, and an id whose exponent had 4M digits took 20 s on every
// request (the in-process review of #343).
func exponentPlus(exp []byte, adj int64) string {
	s := string(exp)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(strings.TrimLeft(s, "+-"), "0")
	const width = 18
	if len(s) <= width {
		var n int64
		if s != "" {
			n, _ = strconv.ParseInt(s, 10, 64)
		}
		if neg {
			n = -n
		}
		return strconv.FormatInt(n+adj, 10)
	}
	// |exp| ≥ 10^18 > |adj|: the sign is exp's, and the magnitude moves by
	// adj toward it, carrying at most once out of the low 18 digits.
	k := adj
	if neg {
		k = -adj
	}
	head := []byte(s[:len(s)-width])
	tail, _ := strconv.ParseInt(s[len(s)-width:], 10, 64)
	tail += k
	switch {
	case tail >= 1e18:
		tail -= 1e18
		for i := len(head) - 1; ; i-- {
			if i < 0 {
				head = append([]byte{'1'}, head...)
				break
			}
			if head[i] != '9' {
				head[i]++
				break
			}
			head[i] = '0'
		}
	case tail < 0:
		tail += 1e18
		for i := len(head) - 1; i >= 0; i-- {
			if head[i] != '0' {
				head[i]--
				break
			}
			head[i] = '9'
		}
	}
	mag := strings.TrimLeft(string(head)+fmt.Sprintf("%018d", tail), "0")
	if neg {
		return "-" + mag
	}
	return mag
}

// calls holds the cancel of each running tools/call by its request id
// (ADR-128), so notifications/cancelled can stop it. Each entry is the call's
// own token, so a call that finishes removes only its own entry, never one a
// later call under a reused id put there (the in-process review of #343).
var calls = struct {
	sync.Mutex
	m map[string]*callEntry
}{m: map[string]*callEntry{}}

// callEntry is one running call's cancel.
type callEntry struct{ cancel context.CancelFunc }

// registerCall gives a tools/call its context and keeps the cancel under the
// request's id; the returned func forgets it and releases the context.
func registerCall(id json.RawMessage) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	key := callKey(id)
	e := &callEntry{cancel: cancel}
	calls.Lock()
	calls.m[key] = e
	calls.Unlock()
	return ctx, func() {
		calls.Lock()
		if calls.m[key] == e {
			delete(calls.m, key)
		}
		calls.Unlock()
		cancel()
	}
}

// callKey spells a request id by its value, not its spelling (the Codex
// reviews of #343): "a" and "a" are one string id, and 7, 7.0, 7e0 and
// 70e-1 one number id, as validRequestID judges them. A number is reduced to
// its significant digits and an exponent kept as a big integer, so an exponent
// past what big.Rat or an int holds still compares by value; zero is one key
// however it is spelled. A string and a number stay apart.
func callKey(id json.RawMessage) string {
	raw := bytes.TrimSpace(id)
	var s string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &s) == nil {
		return "s:" + s
	}
	m := jsonNumber.FindSubmatch(raw)
	if m == nil {
		return "?:" + string(raw)
	}
	digits := strings.TrimLeft(string(m[1])+string(m[2]), "0")
	trimmed := strings.TrimRight(digits, "0")
	if trimmed == "" {
		return "n:0"
	}
	sign := ""
	if raw[0] == '-' {
		sign = "-"
	}
	return "n:" + sign + trimmed + "e" + exponentPlus(m[3], int64(len(digits)-len(trimmed))-int64(len(m[2])))
}

// cancelCall stops the running call notifications/cancelled names. A cancel
// for a call that finished, or that never existed, is ignored, as the
// protocol says a receiver may.
func cancelCall(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	// A null, or an id that is not a valid request id, names no call: null
	// read as a string is "" and would cancel the call whose id is "" (the
	// Codex review of #343).
	if json.Unmarshal(params, &p) != nil || len(p.RequestID) == 0 || string(bytes.TrimSpace(p.RequestID)) == "null" || !validRequestID(p.RequestID) {
		return
	}
	calls.Lock()
	e := calls.m[callKey(p.RequestID)]
	calls.Unlock()
	if e != nil {
		e.cancel()
	}
}
