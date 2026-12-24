import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

export const SOCKET = process.env.AI_CLI_INTERACTIVE_SOCKET ?? "ai-cli-interactive";
export const CHILD_MARKER = "AI_CLI_INTERACTIVE_CHILD";

const CONF = fileURLToPath(new URL("../tmux.conf", import.meta.url));

/** Identitas sesi induk. Bila diwariskan, sesi anak mengira dirinya bagian dari induk. */
const PARENT_ONLY = [
  "CLAUDECODE",
  "CLAUDE_CODE_CHILD_NOTES_DIR",
  "CLAUDE_CODE_CHILD_SESSION",
  "CLAUDE_CODE_ENTRYPOINT",
  "CLAUDE_CODE_EXECPATH",
  "CLAUDE_CODE_MESSAGING_SOCKET",
  "CLAUDE_CODE_MESSAGING_TOKEN",
  "CLAUDE_CODE_SESSION_ATTENDED",
  "CLAUDE_CODE_SESSION_ID",
  "CLAUDE_CODE_SSE_PORT",
  "CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS",
  "CLAUDE_EFFORT",
  "CLAUDE_PID",
  "CLAUDE_PROJECT_DIR",
  "TMUX",
  "TMUX_PANE",
];

export function childEnv(env: NodeJS.ProcessEnv = process.env): NodeJS.ProcessEnv {
  const out: NodeJS.ProcessEnv = { ...env, [CHILD_MARKER]: "1" };
  for (const name of PARENT_ONLY) delete out[name];
  return out;
}

export function tmux(args: string[], stdin?: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const p = spawn("tmux", ["-L", SOCKET, "-f", CONF, ...args], { env: childEnv() });
    let out = "";
    let err = "";
    p.stdout.setEncoding("utf8").on("data", (d) => (out += d));
    p.stderr.setEncoding("utf8").on("data", (d) => (err += d));
    p.stdin.on("error", () => {});
    p.on("error", reject);
    p.on("close", (code) =>
      code === 0 ? resolve(out) : reject(new Error(err.trim() || `tmux keluar dengan kode ${code}`)),
    );
    p.stdin.end(stdin);
  });
}
