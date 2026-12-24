import assert from "node:assert/strict";
import { test } from "node:test";
import { denyKey, denySend } from "../dist/guard.js";
import { initialState, reduce, statusOf } from "../dist/state.js";
import { childEnv } from "../dist/tmux.js";

const play = (...events) => events.reduce(reduce, initialState());
const status = (...events) => statusOf(play(...events));
const started = { event: "SessionStart", source: "startup" };
const prompt = { event: "UserPromptSubmit" };
const ask = (key, extra) => ({ event: "PermissionRequest", tool: "Bash", key, ...extra });
const done = (key) => ({ event: "PostToolUse", tool: "Bash", key });

test("siklus giliran normal", () => {
  assert.equal(status(), "starting");
  assert.equal(status(started), "idle");
  assert.equal(status(started, prompt), "working");
  const s = play(started, prompt, { event: "Stop", message: "halo" });
  assert.equal(statusOf(s), "idle");
  assert.equal(s.lastMessage, "halo");
});

test("izin paralel tetap menunggu sampai semuanya selesai", () => {
  assert.equal(status(started, prompt, ask("a"), ask("b"), done("a")), "permission");
  assert.equal(status(started, prompt, ask("a"), ask("b"), done("a"), done("b")), "working");
  assert.equal(status(started, prompt, ask("a"), done("lain")), "permission");
});

test("izin subagent bertahan setelah giliran utama selesai", () => {
  const events = [started, prompt, ask("a", { agent: "x" }), { event: "Stop" }];
  assert.equal(status(...events), "permission");
  assert.equal(status(...events, { event: "SubagentStop", agent: "x" }), "idle");
});

test("izin yang hanya terlihat dari notifikasi", () => {
  const n = { event: "Notification", notification: "permission_prompt", message: "jaringan" };
  assert.equal(status(started, prompt, n), "permission");
  assert.equal(status(started, prompt, n, done("lain")), "permission");
  assert.equal(status(started, prompt, n, { event: "Stop" }), "idle");
  assert.equal(status(started, prompt, { event: "Notification", notification: "idle_prompt" }), "working");
});

test("pertanyaan boleh dijawab, rencana tidak", () => {
  const q = { event: "PermissionRequest", tool: "AskUserQuestion", key: "a" };
  assert.equal(status(started, prompt, q), "question");
  assert.equal(status(started, prompt, q, { event: "PostToolUse", tool: "AskUserQuestion", key: "b" }), "working");
  assert.equal(status(started, prompt, { ...q, tool: "ExitPlanMode" }), "permission");
  assert.equal(status(started, prompt, q, ask("b")), "permission");
});

test("compact di tengah giliran, clear, interupsi, dan error", () => {
  assert.equal(status(started, prompt, { event: "SessionStart", source: "compact" }), "working");
  assert.equal(status(started, { event: "SessionEnd" }), "ended");
  assert.equal(status(started, { event: "SessionEnd" }, { event: "SessionStart", source: "clear" }), "idle");
  assert.equal(status(started, prompt, ask("a"), { event: "Interrupt" }), "idle");
  assert.equal(play(started, prompt, { event: "StopFailure", error: "rate_limit" }).error, "rate_limit");
});

test("pagar input", () => {
  assert.equal(denySend("idle", "halo\ndunia;"), undefined);
  assert.equal(denySend("idle", "/compact"), undefined);
  for (const t of ["", "!ls", "  !ls", "/permissions", "/PERMIS", "/", "/config x", "a\u001b[201~b"]) {
    assert.ok(denySend("idle", t), JSON.stringify(t));
  }
  for (const s of ["starting", "working", "question", "permission", "ended"]) assert.ok(denySend(s, "halo"), s);
  for (const s of ["starting", "permission", "ended"]) {
    assert.ok(denyKey(s, "Enter"), s);
    assert.ok(denyKey(s, "Escape"), s);
  }
  assert.ok(denyKey("working", "Enter"));
  assert.equal(denyKey("working", "Escape"), undefined);
  assert.equal(denyKey("question", "Enter"), undefined);
});

test("identitas sesi induk tidak diwariskan", () => {
  const env = childEnv({ CLAUDECODE: "1", CLAUDE_CODE_MESSAGING_TOKEN: "x", CLAUDE_CONFIG_DIR: "/c", PATH: "/bin" });
  assert.deepEqual(env, { CLAUDE_CONFIG_DIR: "/c", PATH: "/bin", AI_CLI_INTERACTIVE_CHILD: "1" });
});
