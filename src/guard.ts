import type { Status } from "./state.js";

/**
 * Pagar agar dialog izin tetap dijawab manusia. Ini mencegah kecelakaan, bukan
 * batas keamanan: proses dengan akses shell tetap bisa memanggil tmux langsung.
 */

export const KEYS = {
  Enter: "Enter",
  Escape: "Escape",
  Up: "Up",
  Down: "Down",
  Left: "Left",
  Right: "Right",
  Tab: "Tab",
  Space: "Space",
  Backspace: "BSpace",
  PageUp: "PageUp",
  PageDown: "PageDown",
  "Ctrl+C": "C-c",
  "Ctrl+O": "C-o",
  "1": "1",
  "2": "2",
  "3": "3",
  "4": "4",
  "5": "5",
  "6": "6",
  "7": "7",
  "8": "8",
  "9": "9",
} as const;

export type KeyName = keyof typeof KEYS;

const WHILE_WORKING = new Set<KeyName>(["Escape", "Ctrl+C"]);

const BLOCKED_COMMANDS = [
  "/permissions",
  "/allowed-tools",
  "/config",
  "/settings",
  "/sandbox",
  "/add-dir",
  "/login",
  "/logout",
];

const NEEDS_HUMAN: Partial<Record<Status, string>> = {
  permission: "Sesi menunggu persetujuan izin. Hanya pengguna yang boleh menjawabnya.",
  starting: "Sesi belum siap, mungkin menunggu dialog kepercayaan folder atau login. Hanya pengguna yang boleh menjawabnya.",
  ended: "Sesi sudah berakhir.",
};

/** Mengembalikan alasan penolakan, atau undefined bila boleh. */
export function denySend(status: Status, text: string): string | undefined {
  if (NEEDS_HUMAN[status]) return NEEDS_HUMAN[status];
  if (status === "working") return "Sesi masih bekerja. Panggil wait dulu, atau key Escape untuk menghentikannya.";
  if (status === "question") return "Sesi menampilkan pertanyaan pilihan. Jawab dengan tool key.";

  const trimmed = text.trim();
  if (!trimmed) return "Teks kosong.";
  if (/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/.test(text)) return "Teks mengandung karakter kontrol.";
  if (trimmed.startsWith("!")) return "Awalan ! menjalankan shell tanpa dialog izin, jadi tidak diizinkan.";
  const word = trimmed.split(/\s/, 1)[0]!.toLowerCase();
  // Awalan ikut ditolak karena Enter bisa melengkapinya menjadi perintah penuh.
  const blocked = word.startsWith("/") && BLOCKED_COMMANDS.find((c) => c.startsWith(word));
  if (blocked) return `${blocked} mengubah izin atau akun, jadi hanya boleh dijalankan pengguna.`;
  return undefined;
}

export function denyKey(status: Status, key: KeyName): string | undefined {
  if (NEEDS_HUMAN[status]) return NEEDS_HUMAN[status];
  if (status === "working" && !WHILE_WORKING.has(key)) {
    return "Saat sesi bekerja hanya Escape dan Ctrl+C yang diizinkan, karena dialog izin bisa muncul kapan saja.";
  }
  return undefined;
}
