import { existsSync, mkdirSync, openSync, readSync, closeSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { isAbsolute, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { KEYS, denyKey, denySend, type KeyName } from "./guard.js";
import { initialState, reduce, statusOf, type State, type Status } from "./state.js";
import { SOCKET, tmux } from "./tmux.js";

const ROOT = join(process.env.XDG_STATE_HOME || join(homedir(), ".local", "state"), SOCKET);
const HOOK = fileURLToPath(new URL("./hook.js", import.meta.url));
const HOOK_EVENTS = [
  "SessionStart",
  "UserPromptSubmit",
  "PermissionRequest",
  "PostToolUse",
  "PostToolUseFailure",
  "SubagentStop",
  "Notification",
  "Stop",
  "StopFailure",
  "Interrupt",
  "SessionEnd",
];

export const NAME = /^[a-z0-9][a-z0-9-]{0,31}$/;
export const PERMISSION_MODES = ["manual", "plan", "acceptEdits"] as const;

export interface StartOptions {
  name: string;
  cwd: string;
  model?: string;
  permissionMode: (typeof PERMISSION_MODES)[number];
}

export interface Snapshot {
  name: string;
  status: Status;
  state: State;
}

const dirOf = (name: string) => join(ROOT, name);
const eventsOf = (name: string) => join(dirOf(name), "events.jsonl");
const target = (name: string) => `=${name}:`;
export const attachCommand = (name: string) => `tmux -L ${SOCKET} attach -t ${name}`;

/** Membaca events.jsonl secara bertahap, supaya polling tetap murah pada sesi panjang. */
class EventLog {
  private offset = 0;
  private rest = Buffer.alloc(0);
  state = initialState();

  constructor(private readonly file: string) {}

  refresh(): State {
    const size = existsSync(this.file) ? statSync(this.file).size : 0;
    if (size > this.offset) {
      const chunk = Buffer.alloc(size - this.offset);
      const fd = openSync(this.file, "r");
      try {
        this.offset += readSync(fd, chunk, 0, chunk.length, this.offset);
      } finally {
        closeSync(fd);
      }
      const data = Buffer.concat([this.rest, chunk]);
      const end = data.lastIndexOf(10) + 1;
      this.rest = data.subarray(end);
      for (const line of data.subarray(0, end).toString("utf8").split("\n")) {
        if (line) this.state = reduce(this.state, JSON.parse(line));
      }
    }
    return this.state;
  }
}

const logs = new Map<string, EventLog>();
const queues = new Map<string, Promise<unknown>>();

/** Input ke satu sesi dijalankan berurutan, supaya dua teks tidak bercampur. */
function exclusive<T>(name: string, fn: () => Promise<T>): Promise<T> {
  const run = (queues.get(name) ?? Promise.resolve()).then(fn, fn);
  queues.set(name, run.catch(() => {}));
  return run;
}

async function panes(): Promise<Map<string, { dead: boolean }>> {
  let out: string;
  try {
    out = await tmux(["list-panes", "-a", "-F", "#{session_name} #{pane_dead}"]);
  } catch (e) {
    if (/no server running|error connecting|no sessions/i.test((e as Error).message)) return new Map();
    throw e;
  }
  return new Map(
    out.trim().split("\n").filter(Boolean).map((line) => {
      const [name, dead] = line.split(" ");
      return [name!, { dead: dead === "1" }];
    }),
  );
}

export async function snapshot(name: string): Promise<Snapshot> {
  const pane = (await panes()).get(name);
  if (!pane) throw new Error(`Sesi "${name}" tidak ada. Lihat tool list.`);
  let log = logs.get(name);
  if (!log) logs.set(name, (log = new EventLog(eventsOf(name))));
  const state = log.refresh();
  return { name, state, status: pane.dead ? "ended" : statusOf(state) };
}

export async function list(): Promise<(Snapshot & { cwd: string })[]> {
  return Promise.all(
    [...(await panes()).keys()].map(async (name) => {
      const meta = join(dirOf(name), "meta.json");
      const cwd = existsSync(meta) ? JSON.parse(readFileSync(meta, "utf8")).cwd : "?";
      return { ...(await snapshot(name)), cwd };
    }),
  );
}

export async function start(o: StartOptions): Promise<Snapshot> {
  if (!isAbsolute(o.cwd) || !statSync(o.cwd, { throwIfNoEntry: false })?.isDirectory()) {
    throw new Error(`cwd harus folder absolut yang sudah ada: ${o.cwd}`);
  }
  if ((await panes()).has(o.name)) throw new Error(`Sesi "${o.name}" sudah ada.`);

  const dir = dirOf(o.name);
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  logs.delete(o.name);

  const hook = { type: "command", command: process.execPath, args: [HOOK, eventsOf(o.name)], timeout: 10 };
  const settings = join(dir, "settings.json");
  writeFileSync(
    settings,
    JSON.stringify({ hooks: Object.fromEntries(HOOK_EVENTS.map((e) => [e, [{ hooks: [hook] }]])) }),
    { mode: 0o600 },
  );
  writeFileSync(join(dir, "meta.json"), JSON.stringify({ cwd: o.cwd }), { mode: 0o600 });

  await tmux([
    "new-session", "-d", "-s", o.name, "-x", "140", "-y", "45", "-c", o.cwd, "--",
    process.env.CLAUDE_BIN || "claude",
    "--settings", settings,
    "--permission-mode", o.permissionMode,
    ...(o.model ? ["--model", o.model] : []),
  ]);
  return waitUntil(o.name, (s) => s.status !== "starting", 15_000);
}

export async function screen(name: string, history = 0): Promise<string> {
  await snapshot(name);
  const out = await tmux(["capture-pane", "-p", "-J", "-t", target(name), ...(history ? ["-S", `-${history}`] : [])]);
  return out.replace(/[ \t]+$/gm, "").replace(/\n{3,}/g, "\n\n").trim();
}

export async function send(name: string, text: string): Promise<Snapshot> {
  return exclusive(name, async () => {
    const before = await snapshot(name);
    const denied = denySend(before.status, text);
    if (denied) throw new Error(denied);

    // Lewat buffer, karena send-keys menafsirkan titik koma di akhir teks.
    const buffer = `send-${name}`;
    await tmux(["load-buffer", "-b", buffer, "-"], text.trim());
    await tmux(["paste-buffer", "-p", "-r", "-d", "-b", buffer, "-t", target(name)]);
    await sleep(300);

    const now = await snapshot(name);
    if (now.status !== "idle") throw new Error(`Status berubah menjadi ${now.status}. Teks sudah diketik, tetapi belum dikirim.`);
    await tmux(["send-keys", "-t", target(name), "Enter"]);
    // Slash command lokal tidak memicu event, jadi batas waktunya pendek.
    return waitUntil(name, (s) => s.state.events > now.state.events, 3_000);
  });
}

export async function key(name: string, keys: KeyName[]): Promise<Snapshot> {
  return exclusive(name, async () => {
    for (const k of keys) {
      const denied = denyKey((await snapshot(name)).status, k);
      if (denied) throw new Error(denied);
      await tmux(["send-keys", "-t", target(name), KEYS[k]]);
      await sleep(200);
    }
    return snapshot(name);
  });
}

export const wait = (name: string, timeoutMs: number) =>
  waitUntil(name, (s) => s.status !== "working" && s.status !== "starting", timeoutMs);

export async function stop(name: string): Promise<Snapshot> {
  const last = await snapshot(name);
  await tmux(["kill-session", "-t", `=${name}`]);
  logs.delete(name);
  rmSync(dirOf(name), { recursive: true, force: true });
  return last;
}

/** Mengembalikan keadaan terakhir saat kondisi terpenuhi atau waktu habis. */
async function waitUntil(name: string, done: (s: Snapshot) => boolean, timeoutMs: number): Promise<Snapshot> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const s = await snapshot(name);
    if (done(s) || s.status === "ended" || Date.now() >= deadline) return s;
    await sleep(250);
  }
}
