/** Status sesi dihitung dari event hook Claude Code, bukan ditebak dari teks layar. */

export interface HookEvent {
  event: string;
  sessionId?: string;
  source?: string;
  tool?: string;
  /** Hash nama tool dan input, untuk mencocokkan PermissionRequest dengan PostToolUse. */
  key?: string;
  detail?: string;
  agent?: string;
  notification?: string;
  message?: string;
  error?: string;
}

export type Status = "starting" | "idle" | "working" | "question" | "permission" | "ended";

interface Pending {
  tool: string;
  key: string;
  detail: string;
  agent?: string;
}

export interface State {
  phase: "starting" | "idle" | "working" | "ended";
  pending: Pending[];
  /** Dialog yang hanya diketahui dari Notification, misalnya izin jaringan sandbox. */
  notice?: string;
  sessionId?: string;
  lastMessage?: string;
  error?: string;
  events: number;
}

export const initialState = (): State => ({ phase: "starting", pending: [], events: 0 });

const QUESTION = "AskUserQuestion";
/** Input tool ini berubah setelah dijawab, jadi dicocokkan lewat nama saja. */
const MATCH_BY_NAME = new Set([QUESTION, "ExitPlanMode"]);

export function reduce(prev: State, e: HookEvent): State {
  const s: State = { ...prev, events: prev.events + 1, sessionId: e.sessionId ?? prev.sessionId };
  const endTurn = (phase: State["phase"]) => {
    s.phase = phase;
    s.notice = undefined;
    // Izin milik subagent latar tetap terbuka walau giliran utama selesai.
    s.pending = s.pending.filter((p) => p.agent);
  };

  switch (e.event) {
    case "SessionStart":
      // Compact bisa terjadi di tengah giliran, jadi tidak mengubah status.
      if (e.source !== "compact") {
        endTurn("idle");
        s.pending = [];
      }
      break;
    case "UserPromptSubmit":
      endTurn("working");
      s.lastMessage = undefined;
      s.error = undefined;
      break;
    case "PermissionRequest":
      s.pending = [
        ...s.pending,
        { tool: e.tool ?? "?", key: e.key ?? "", detail: e.detail ?? "", agent: e.agent },
      ];
      break;
    case "PostToolUse":
    case "PostToolUseFailure": {
      const i = s.pending.findIndex((p) =>
        MATCH_BY_NAME.has(p.tool) ? p.tool === e.tool : p.key === e.key,
      );
      if (i >= 0) s.pending = s.pending.filter((_, n) => n !== i);
      break;
    }
    case "SubagentStop":
      s.pending = s.pending.filter((p) => !p.agent || p.agent !== e.agent);
      break;
    case "Notification":
      if (/^(permission_prompt|elicitation_dialog|elicitation_url_dialog)$/.test(e.notification ?? "")) {
        if (s.pending.length === 0) s.notice = e.message ?? e.notification;
      } else if (/^elicitation_(complete|response)$/.test(e.notification ?? "")) {
        s.notice = undefined;
      }
      break;
    case "Stop":
      endTurn("idle");
      s.lastMessage = e.message;
      break;
    case "StopFailure":
      endTurn("idle");
      s.error = [e.error, e.message].filter(Boolean).join(": ");
      break;
    case "Interrupt":
      endTurn("idle");
      break;
    case "SessionEnd":
      endTurn("ended");
      s.pending = [];
      break;
  }
  return s;
}

export function statusOf(s: State): Status {
  if (s.phase === "ended") return "ended";
  if (s.notice || s.pending.some((p) => p.tool !== QUESTION)) return "permission";
  if (s.pending.length > 0) return "question";
  return s.phase;
}
