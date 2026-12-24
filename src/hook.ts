#!/usr/bin/env node
/** Dipanggil Claude Code untuk setiap hook. Menambahkan satu baris ringkas ke events.jsonl. */
import { createHash } from "node:crypto";
import { appendFileSync, readFileSync } from "node:fs";
import type { HookEvent } from "./state.js";

const file = process.argv[2];
if (!file) throw new Error("path events.jsonl wajib diisi");

const input = JSON.parse(readFileSync(0, "utf8"));
const args = input.tool_input;
const event: HookEvent = {
  event: input.hook_event_name,
  sessionId: input.session_id,
  source: input.source,
  tool: input.tool_name,
  key: input.tool_name
    ? createHash("sha1").update(`${input.tool_name}\0${canonical(args)}`).digest("hex")
    : undefined,
  detail: input.hook_event_name === "PermissionRequest" ? describe(args) : undefined,
  agent: input.agent_id,
  notification: input.notification_type,
  message: input.last_assistant_message ?? input.message,
  error: input.error,
};
appendFileSync(file, JSON.stringify(event) + "\n", { mode: 0o600 });

function canonical(v: unknown): string {
  return (
    JSON.stringify(v, (_, x) =>
      x && typeof x === "object" && !Array.isArray(x)
        ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : 1)))
        : x,
    ) ?? ""
  );
}

function describe(v: any): string {
  const text = v?.command ?? v?.file_path ?? v?.url ?? JSON.stringify(v) ?? "";
  return String(text).slice(0, 300);
}
