/**
 * mrw-opencode-plugin (ADR-089) — mrw as opencode tools.
 *
 * mrw_read and mrw_write go through `mrw mcp`, the surface built for a host that
 * can cut a result: a page stays under opencode's output limit, carries
 * checkpoints, and licenses nothing until the caller acknowledges the runs it
 * received whole. A CLI read would license every line it served, and opencode
 * truncates a tool's output at 2,000 lines or 50 KiB, so the hidden tail would
 * be writable unseen (ADR-002 inverted). The other tools run the CLI.
 */

import { type Plugin, type ToolContext, tool } from "@opencode-ai/plugin";
import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { createInterface } from "node:readline";

const z = tool.schema;

// CEILING bounds an mrw_read or mrw_write result in encoded characters. It sits
// under opencode's 50 KiB truncation; a page cut anyway (the 2,000-line limit)
// loses the close markers of its tail, and those runs cannot be acknowledged.
const CEILING = 40_000;

// ---------------------------------------------------------------------------
// Running mrw
// ---------------------------------------------------------------------------

// root is the checkout mrw works in: the worktree, or the session directory
// when opencode has no git worktree and reports "/".
function root(ctx: ToolContext): string {
  return ctx.worktree && ctx.worktree !== "/" ? ctx.worktree : ctx.directory;
}

// resolveBinary prefers the checkout's own build — bin/mrw, bin/mrw.exe on
// Windows — because a PATH mrw may be older than the checkout, and falls back to
// mrw on PATH.
function resolveBinary(dir: string): string {
  const local = path.join(dir, "bin", process.platform === "win32" ? "mrw.exe" : "mrw");
  return fs.existsSync(local) ? local : "mrw";
}

type Run = { stdout: string; stderr: string; exitCode: number };

function run(dir: string, args: string[], abort: AbortSignal): Promise<Run> {
  return new Promise((resolve, reject) => {
    const proc = spawn(resolveBinary(dir), args, { cwd: dir, signal: abort });
    const stdout: Buffer[] = [];
    const stderr: Buffer[] = [];
    proc.stdout.on("data", (chunk: Buffer) => stdout.push(chunk));
    proc.stderr.on("data", (chunk: Buffer) => stderr.push(chunk));
    proc.stdin.on("error", () => {}); // EPIPE: the child stopped reading; its exit code says why
    proc.on("error", reject);
    proc.on("close", (code: number | null) => {
      resolve({
        stdout: Buffer.concat(stdout).toString("utf8"),
        stderr: Buffer.concat(stderr).toString("utf8"),
        exitCode: code ?? -1,
      });
    });
    proc.stdin.end();
  });
}

// cli runs one mrw subcommand and reports it: the exit code first, because it
// is the whole verdict, then stderr, then the output.
async function cli(title: string, ctx: ToolContext, args: string[]) {
  const r = await run(root(ctx), args, ctx.abort);
  const stderr = r.stderr ? `stderr: ${r.stderr.trimEnd()}\n` : "";
  return { title, output: `exit: ${r.exitCode}\n${stderr}${r.stdout || "(no output)"}`, metadata: { exitCode: r.exitCode } };
}

const CANCEL_GRACE_MS = 10_000;

type McpResponse = {
  result?: { content?: { text?: string }[]; isError?: boolean };
  error?: { message?: string };
};

// ADR-219. A write can be on disk before its check finishes. Keep stdin open
// for cancellation and wait for the receipt that says what actually landed.
function callMcp(ctx: ToolContext, dir: string, name: string, args: Record<string, unknown>): Promise<McpResponse> {
  ctx.abort.throwIfAborted();
  const cwd = root(ctx);
  const request = { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } };
  const argv = ["--root", dir, "mcp", "--max-result-chars", String(CEILING)];
  // MRW_MCP=on also works with binaries that predate --enable (ADR-170).
  const proc = spawn(resolveBinary(cwd), argv, { cwd, env: { ...process.env, MRW_MCP: "on" } });
  return new Promise((resolve, reject) => {
    let response: McpResponse | undefined;
    let grace: NodeJS.Timeout | undefined;
    let stderr = "";
    // A server can also answer and then fail to exit on EOF. Bound both
    // waits, keeping any receipt we got before the deadline.
    const boundShutdown = () => {
      grace ??= setTimeout(() => {
        resolve(response ?? { error: { message: "mrw mcp did not answer cancellation within 10 s. The tree state is unknown. Inspect it before retrying." } });
        proc.kill("SIGKILL");
      }, CANCEL_GRACE_MS);
    };
    const cancel = () => {
      proc.stdin.write(JSON.stringify({
        jsonrpc: "2.0", method: "notifications/cancelled", params: { requestId: request.id },
      }) + "\n");
      boundShutdown();
    };
    const cleanup = () => {
      clearTimeout(grace);
      ctx.abort.removeEventListener("abort", cancel);
    };

    proc.stderr.setEncoding("utf8").on("data", chunk => { stderr += chunk; });
    // The child can reject a large request before it has drained the pipe.
    proc.stdin.on("error", () => {});
    proc.on("error", err => {
      cleanup();
      reject(err);
    });
    proc.on("close", (code, signal) => {
      cleanup();
      const status = signal ? `received ${signal}` : `exited ${code}`;
      const why = `mrw mcp ${status} without an answer${stderr.trim() ? ": " + stderr.trim() : ""}`;
      resolve(response ?? { error: { message: why } });
    });
    // readline preserves a UTF-8 character split across stdout chunks.
    createInterface({ input: proc.stdout }).on("line", line => {
      if (response) return;
      try {
        const msg = JSON.parse(line);
        // ADR-104: an oversized request is refused before the server can
        // read its id. This process only handles one request.
        const protocolError = msg?.id === null && msg.error;
        if (!protocolError && (msg?.id !== request.id || (!msg.result && !msg.error))) return;
        response = msg;
      } catch {
        return; // not a JSON-RPC line
      }
      ctx.abort.removeEventListener("abort", cancel);
      proc.stdin.end();
      boundShutdown();
    });
    proc.stdin.write(JSON.stringify(request) + "\n");
    ctx.abort.addEventListener("abort", cancel, { once: true });
  });
}

async function mcp(title: string, ctx: ToolContext, dir: string, name: string, args: Record<string, unknown>) {
  const response = await callMcp(ctx, dir, name, args);
  if (!response.result) {
    const why = response.error?.message ?? "missing MCP result";
    return { title, output: `error: ${why}`, metadata: { isError: true } };
  }
  const text = (response.result.content ?? []).map((c) => c.text ?? "").join("\n\n");
  const isError = response.result.isError === true;
  // Neutral on purpose: a write can land and then report an error — its check
  // could not run, its ledger could not record it (ADR-102, ADR-113) — and
  // "refused" would contradict the receipt below and invite a second apply.
  const lead = name === "mrw_write" ? "error: read the answer before retrying — a write it reports as applied DID land\n" : "error:\n";
  return { title, output: (isError ? lead : "") + text, metadata: { isError } };
}

// set copies the fields the caller gave; an empty string or a zero is given.
function set(from: Record<string, unknown>, map: Record<string, string>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, to] of Object.entries(map)) if (from[k] !== undefined) out[to] = from[k];
  return out;
}

// ---------------------------------------------------------------------------
// Tools
// ---------------------------------------------------------------------------

const toolRead = tool({
  description:
    "Use for every file read in this checkout, in place of other read tools: one call serves " +
    "every site. Read line ranges from files, or find them with grep. Addresses: path:12-45, path:12, " +
    "path:A,+N, path:$, path:/regexp/, path:/from/,/to/. A served read licenses NOTHING until " +
    "acknowledged: the answer brackets each run of lines with '-- ck <id> open lines A-B (N lines " +
    "follow)' and '-- ck <id> close'; send an id in ack (here or on mrw_write) only if you hold " +
    "BOTH its markers and counted its N lines. A read too large may come back as a PAGE: when its receipt carries " +
    "next_read, one spec string, send it back as a one-element array, specs: [next_read], until next_read is absent.",
  args: {
    specs: z
      .array(z.string())
      .optional()
      .describe(
        "Range specs, e.g. internal/x/y.go:40-60 or path:/regexp/. With grep or astGrep set, these are " +
          "the directories or files to search instead, carry no range, and may be omitted to search " +
          "the whole checkout.",
      ),
    grep: z
      .string()
      .optional()
      .describe(
        "A regexp. Walks specs (or the whole checkout) and serves every matching range, to find files " +
          "you cannot name. Too many matches return an INDEX, one spec per file and no content: send " +
          "the ones you want back as specs.",
      ),
    astGrep: z
      .string()
      .optional()
      .describe("A structural pattern for the ast-grep CLI on PATH; walks like grep. Not together with grep."),
    exclude: z
      .array(z.string())
      .optional()
      .describe(
        "Globs to skip, matched against the root-relative path and the basename ('*_test.go', " +
          "'vendor'). Only with grep or astGrep: without them it is refused.",
      ),
    noIgnore: z.boolean().optional().describe("Include ignored files, binary files and nested repositories when searching with grep or astGrep."),
    after: z.string().optional().describe("The next_index of an INDEX page, to fetch the next page."),
    maxLines: z.number().int().min(0).optional().describe("Serve at most this many lines of each spec; 0 serves headers only. The rest is WITHHELD and licenses nothing."),
    maxCols: z.number().int().min(0).optional().describe("Limit long lines to a window of this many characters around the first match, or at the start. Zero keeps full lines. A shortened line cannot be acknowledged. Omit when count is true."),
    count: z.boolean().optional().describe("With grep, return matching line counts per file and a total. Serves no lines and licenses no edits."),
    stat: z.boolean().optional().describe("Serve each file's header (lines, bytes, sha) and no content. Licenses nothing."),
    ifChanged: z.record(z.string(), z.string()).optional().describe(
      "Map file paths to their previous SHA-256 hashes (8–64 hex digits). The 8 digits in a read header suffice. Unchanged files return a notice with no checkpoint. Changed files are served normally. Resend this map with next_read.",
    ),
    filesFrom: z.string().optional().describe("A file in the checkout holding one spec a line (# comments skipped). Not together with specs or grep."),
    ack: z
      .array(z.string())
      .optional()
      .describe(
        "ck ids from an earlier read whose open and close markers you both hold and whose N lines " +
          "you counted. Acknowledging licenses those lines for mrw_write.",
      ),
    root: z.string().optional().describe("Another checkout to read instead of this one."),
  },
  async execute(args, ctx) {
    const dir = args.root ?? root(ctx);
    const call = set(args, { specs: "specs", grep: "grep", astGrep: "ast_grep", exclude: "exclude", noIgnore: "no_ignore", after: "after", ack: "ack", maxLines: "max_lines", maxCols: "max_cols", count: "count", stat: "stat", ifChanged: "if_changed", filesFrom: "files_from" });
    return mcp("mrw read", ctx, dir, "mrw_read", call);
  },
});

const toolWrite = tool({
  description:
    "Use for every edit, create, delete or rename in this checkout, in place of other edit tools: " +
    "put every site in ONE plan. Every hunk gets a verdict; a plan that fails validation " +
    "writes nothing. Addresses resolve against the ORIGINAL file. Ops: replace, insert-after, " +
    "insert-before, delete, create, unlink, rename. A new file is '@@ path 0 create'. A " +
    "multi-line replace needs anchor= AND, unless its range ends at the last line, a served line " +
    "after it: read past the end first. mrw refuses to change an existing line it cannot license (mrw_instructions " +
    "says how a line is licensed); acknowledging the complete checkpointed runs you received from mrw_read licenses their lines. A write runs no check unless check: true " +
    "asks for it (ADR-187): with it, after any write that lands, prose-only included, the project's check runs and is reported in the receipt's check; a failed " +
    "check leaves the write applied, and one that could not run is an error with the applied receipt (ADR-205). " +
    "For a repeated edit, give grep with sub (one hunk per changed line) or astGrep with rewrite (syntax matches). " +
    "Each pair builds a plan from the current files. Omit plan and format. A grep replacement with no changes is refused. " +
    "No read or ack is needed first. Give paths to limit the walk. Omitted or empty paths walk the whole checkout.",
  args: {
    plan: z.string().optional().describe(
      "The plan document. Each hunk: '@@ <path> <address> <op> [guards]' + body lines.\n" +
        "Example:\n" +
        '@@ internal/apply/apply.go 42-58 replace anchor="func Apply" lines=17\n' +
        "        ... new lines ...\n" +
        "@@ cmd/mrw/main.go 12 insert-after\n" +
        '        "sort"\n' +
        "Omit when grep with sub or astGrep with rewrite builds the plan.",
    ),
    ack: z
      .array(z.string())
      .optional()
      .describe("The ck ids of the complete checkpointed mrw_read runs you received; acknowledging them licenses the lines they served."),
    dryRun: z.boolean().optional().describe("Validate and report without writing: the same receipt, with dry_run true."),
    check: z
      .boolean()
      .optional()
      .describe("Run the project's check after any write that lands, prose-only included (default false: no check runs unless true; with no check declared or inferred the answer is an error with the applied receipt)."),
    then: z
      .array(z.string())
      .optional()
      .describe("Steps declared in .quality-harness.json, by name, run in order: after a passing check when check is true (not run if it fails or cannot run), on their own when check is not asked for. No ad-hoc command."),
    format: z
      .enum(["plan", "apply_patch", "search_replace"])
      .optional()
      .describe(
        "plan (default) is the native @@ document; apply_patch compiles a Codex *** Begin Patch " +
          "document; search_replace compiles an Aider SEARCH/REPLACE document. If SEARCH matches " +
          "whole lines exactly once, those lines need no prior mrw_read. For a multi-line replacement " +
          "before EOF, keep the following line after at least one replacement line in REPLACE and at " +
          "the end of SEARCH, or read and acknowledge the following line. For a pure deletion, read " +
          "and acknowledge the lines to remove, then use a native delete with anchor=.",
      ),
    echoPad: z
      .number()
      .int()
      .optional()
      .describe("Print N lines after each applied body so a surviving closer is visible. Not a checker. Default 0."),
    strictBalance: z
      .boolean()
      .optional()
      .describe(
        "Refuse a single-line replace on a code path when the line it replaces has unbalanced {} () [] " +
          "and the body does not carry the same imbalance (the wrap-tail shape). Off by default.",
      ),
    grep: z
      .string()
      .optional()
      .describe("A regular expression (Go RE2). With sub, the plan replaces each match, one hunk per line it changes. Not together with plan or format."),
    sub: z
      .string()
      .optional()
      .describe("Replaces each entire grep match. Use dryRun to preview broad patterns. Use ${1} for a capture group, $$ for a dollar sign, or an empty string to delete each match."),
    astGrep: z.string().optional().describe("Structural pattern for the ast-grep CLI on PATH. Pair with rewrite."),
    rewrite: z.string().optional().describe("Replacement template for astGrep, e.g. fresh($B, $A) for old($A, $B)."),
    paths: z
      .array(z.string())
      .optional()
      .describe("Root-relative files and directories to search with either generator. Omitted or empty searches the whole checkout."),
    exclude: z.array(z.string()).optional().describe("Skip matching paths or basenames when generating a plan with grep or astGrep."),
    noIgnore: z.boolean().optional().describe("Include ignored files, binary files and nested repositories when generating a plan. Explicit exclusions still apply."),
  },
  async execute(args, ctx) {
    const call = set(args, {
      plan: "plan", ack: "ack", dryRun: "dry_run", check: "check", then: "then", format: "format", echoPad: "echo_pad", strictBalance: "strict_balance",
      grep: "grep", sub: "sub", astGrep: "ast_grep", rewrite: "rewrite", paths: "paths",
      exclude: "exclude", noIgnore: "no_ignore",
    });
    return mcp("mrw write", ctx, root(ctx), "mrw_write", call);
  },
});

const toolCheck = tool({
  description:
    "Run the project's declared check, scoped to the working set or to the paths you name. " +
    "After mrw_write, name the files it wrote: with no paths the check covers the working set " +
    "(mrw_iter), which a write does not change. NOT read-only: the declared command may " +
    "generate code or write fixtures. Exit 0 means passed, 2 includes no runnable check, 3 means the check did not pass.",
  args: {
    paths: z.array(z.string()).optional().describe("Files or directories to check; omit for the working set."),
  },
  async execute(args, ctx) {
    return cli("mrw check", ctx, ["check", "--", ...(args.paths ?? [])]);
  },
});

const toolStats = tool({
  description:
    "Print what became of the plans this checkout has been given — applied, refused, " +
    "partially_applied, failed_check, check_not_run — plus the recent-window pattern, strict-balance pricing and stale-number pricing (both stay in --json after a reset).",
  args: {
    json: z.boolean().optional(),
  },
  async execute(args, ctx) {
    return cli("mrw stats", ctx, args.json ? ["stats", "--json"] : ["stats"]);
  },
});

const toolSeen = tool({
  description:
    "Print the read-before-modify ledger: which lines are licensed for a write. Use when a " +
    "write is refused for a line you believe you read. prune removes the state of checkouts " +
    "that are gone; dryRun with prune shows what it would remove.",
  args: {
    prune: z.boolean().optional(),
    dryRun: z.boolean().optional(),
  },
  async execute(args, ctx) {
    const mrwArgs = ["seen"];
    if (args.prune) mrwArgs.push("--prune");
    if (args.dryRun) mrwArgs.push("--dry-run");
    return cli("mrw seen", ctx, mrwArgs);
  },
});

const toolIter = tool({
  description:
    "Show the working set with no arguments. To edit it, supply operation and put its operands in args. " +
    "The original form with the verb first in args also works.",
  args: {
    operation: z.enum(["add", "rm", "clear", "note"]).optional(),
    args: z.array(z.string()).optional().describe("Specs for add, paths or specs for rm, text for note. Omit for clear."),
  },
  async execute(args, ctx) {
    const operands = args.args ?? [];
    const argv = args.operation ? [args.operation, ...operands] : operands;
    return cli("mrw iter", ctx, ["iter", "--", ...argv]);
  },
});

const toolVersion = tool({
  description: "Print mrw's version string.",
  args: {},
  async execute(_args, ctx) {
    return cli("mrw version", ctx, ["version"]);
  },
});

const toolInstructions = tool({
  description: "Read the mrw CLI guide from the binary. The default includes recipes and the full contract.",
  args: {
    core: z.boolean().optional().describe("Return the short session-start rules (--core)."),
  },
  async execute(args, ctx) {
    return cli("mrw instructions", ctx, args.core ? ["instructions", "--core"] : ["instructions"]);
  },
});

// ---------------------------------------------------------------------------
// Plugin entry point
// ---------------------------------------------------------------------------

export const mrwPlugin: Plugin = async () => ({
  tool: {
    mrw_read: toolRead,
    mrw_write: toolWrite,
    mrw_check: toolCheck,
    mrw_stats: toolStats,
    mrw_seen: toolSeen,
    mrw_iter: toolIter,
    mrw_version: toolVersion,
    mrw_instructions: toolInstructions,
  },
});
