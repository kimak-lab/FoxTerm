import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { Client } from "@modelcontextprotocol/client";
import { StdioClientTransport } from "@modelcontextprotocol/client/stdio";

const path = (p) => fileURLToPath(new URL(p, import.meta.url));
const SOCKET = `ai-cli-interactive-test-${process.pid}`;
const tmp = mkdtempSync(join(tmpdir(), "aci-"));
const env = {
  ...process.env,
  CLAUDECODE: "1",
  CLAUDE_BIN: path("fake-claude.mjs"),
  AI_CLI_INTERACTIVE_SOCKET: SOCKET,
  XDG_STATE_HOME: join(tmp, "state"),
};
delete env.AI_CLI_INTERACTIVE_CHILD;

async function connect(extra = {}) {
  const client = new Client({ name: "test", version: "0" });
  await client.connect(
    new StdioClientTransport({ command: process.execPath, args: [path("../dist/index.js")], env: { ...env, ...extra } }),
  );
  return client;
}
let client;
const callOn = async (c, name, args = {}) => {
  const r = await c.callTool({ name, arguments: args });
  return { text: r.content[0].text, error: !!r.isError };
};
const call = (name, args) => callOn(client, name, args);

before(async () => {
  mkdirSync(join(tmp, "untrusted"));
  client = await connect();
});
after(async () => {
  await client.close();
  try {
    execFileSync("tmux", ["-L", SOCKET, "kill-server"], { stdio: "ignore" });
  } catch {}
  rmSync(tmp, { recursive: true, force: true });
});

describe("e2e", { concurrency: true }, () => {
test("percakapan, izin, restart server, dan stop", async () => {
  let r = await call("start", { name: "a", cwd: tmp });
  assert.match(r.text, /status: idle/);
  assert.match(r.text, /nested=tidak child=1/);

  await call("send", { name: "a", text: "halo; dunia;" });
  r = await call("wait", { name: "a", timeout_seconds: 10 });
  assert.match(r.text, /status: idle[\s\S]*gema: halo; dunia;/);

  await call("send", { name: "a", text: "butuh izin" });
  r = await call("wait", { name: "a", timeout_seconds: 10 });
  assert.match(r.text, /status: permission[\s\S]*Bash rm x[\s\S]*attach -t a/);
  assert.ok((await call("key", { name: "a", keys: ["Enter"] })).error);
  assert.ok((await call("send", { name: "a", text: "ya" })).error);

  // Server MCP baru harus menemukan kembali sesi beserta statusnya.
  const second = await connect();
  assert.match((await callOn(second, "list")).text, /^a\tpermission\t/m);
  await second.close();

  // Pengguna menjawab langsung di terminal.
  execFileSync("tmux", ["-L", SOCKET, "send-keys", "-t", "a", "Enter"]);
  r = await call("wait", { name: "a", timeout_seconds: 10 });
  if (/status: permission/.test(r.text)) {
    await new Promise((f) => setTimeout(f, 1000));
    r = await call("wait", { name: "a", timeout_seconds: 10 });
  }
  assert.match(r.text, /izin dijawab/);

  assert.match((await call("stop", { name: "a" })).text, /claude --resume sid/);
  assert.doesNotMatch((await call("list")).text, /^a\t/m);
});

test("dialog kepercayaan folder tidak bisa dijawab lewat MCP", async () => {
  const r = await call("start", { name: "b", cwd: join(tmp, "untrusted") });
  assert.match(r.text, /status: starting[\s\S]*attach -t b[\s\S]*Trust this/);
  assert.ok((await call("key", { name: "b", keys: ["Enter"] })).error);
  await call("stop", { name: "b" });
});

test("proses yang mati terlihat sebagai ended", async () => {
  await call("start", { name: "c", cwd: tmp });
  await call("send", { name: "c", text: "keluar" });
  assert.match((await call("wait", { name: "c", timeout_seconds: 5 })).text, /status: ended/);
  await call("stop", { name: "c" });
});

test("argumen tidak valid ditolak", async () => {
  assert.ok((await call("start", { name: "d", cwd: "relatif" })).error);
  assert.ok((await call("screen", { name: "tidak-ada" })).error);
});

test("sesi anak tidak mendapat tool", async () => {
  const child = await connect({ AI_CLI_INTERACTIVE_CHILD: "1" });
  const tools = await child.listTools().then((r) => r.tools, () => []);
  assert.deepEqual(tools, []);
  await child.close();
});
});
