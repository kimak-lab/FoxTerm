#!/usr/bin/env node
// Claude tiruan: menjalankan hook dari --settings, tanpa memanggil API.
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { createInterface } from "node:readline";

const { hooks } = JSON.parse(readFileSync(process.argv[process.argv.indexOf("--settings") + 1], "utf8"));
const fire = (event, extra = {}) => {
  const h = hooks[event][0].hooks[0];
  const r = spawnSync(h.command, h.args, { input: JSON.stringify({ session_id: "sid", hook_event_name: event, ...extra }) });
  if (r.status !== 0) console.log(String(r.stderr));
};
const izin = { tool_name: "Bash", tool_input: { command: "rm x" } };

console.log(`FAKE nested=${process.env.CLAUDECODE ?? "tidak"} child=${process.env.AI_CLI_INTERACTIVE_CHILD}`);
if (process.cwd().endsWith("untrusted")) console.log("Trust this repository?");
else fire("SessionStart", { source: "startup" });

let menunggu = false;
createInterface({ input: process.stdin }).on("line", (line) => {
  if (menunggu) {
    menunggu = false;
    fire("PostToolUse", izin);
    fire("Stop", { last_assistant_message: "izin dijawab" });
    return;
  }
  fire("UserPromptSubmit", { prompt: line });
  if (line === "butuh izin") {
    menunggu = true;
    fire("PermissionRequest", izin);
    console.log("Izinkan rm x?");
  } else if (line === "keluar") {
    process.exit(3);
  } else {
    setTimeout(() => fire("Stop", { last_assistant_message: `gema: ${line}` }), 500);
  }
});
