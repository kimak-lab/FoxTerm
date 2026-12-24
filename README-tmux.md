# ai-cli-interactive

MCP server untuk mengendalikan sesi Claude Code interaktif yang asli. Setiap sesi berjalan di tmux dengan socket terpisah, jadi tetap hidup saat MCP server restart dan bisa Anda buka sendiri.

## Pemasangan

Butuh Node.js 22.18+, tmux, dan `claude`.

```bash
npm install
npm run build
claude mcp add -s user ai-cli-interactive -- "$(command -v node)" "$PWD/dist/index.js"
```

## Tool

| Tool | Fungsi |
|---|---|
| `start` | Membuka sesi di `cwd`, dengan `model` dan `permission_mode` (`manual`, `plan`, `acceptEdits`) |
| `send` | Mengetik prompt atau slash command lalu Enter, hanya saat `idle` |
| `key` | Menekan tombol, misalnya `Down`, `Enter`, `Escape` |
| `wait` | Menunggu sesi selesai atau butuh sesuatu, lalu mengembalikan jawaban terakhir |
| `screen` | Membaca layar dan scrollback |
| `list`, `stop` | Melihat dan menutup sesi |

Membuka sesi di terminal Anda (lepas dengan `Ctrl+b` lalu `d`):

```bash
tmux -L ai-cli-interactive attach -t <nama>
```

## Status

Status dihitung dari hook Claude Code yang dipasang per sesi lewat `--settings`, bukan dari teks layar: `starting`, `idle`, `working`, `question`, `permission`, `ended`. Hook dan setelan Anda sendiri tetap berlaku.

## Batasan

- Dialog izin, persetujuan rencana, dan kepercayaan folder hanya bisa dijawab lewat `attach`. Semua input MCP ditolak selama dialog itu terbuka.
- Setelah izin disetujui, status tetap `permission` sampai tool selesai berjalan.
- Awalan `!`, Shift+Tab, dan perintah seperti `/permissions` atau `/config` ditolak karena bisa melewati atau mengubah izin.
- Pagar ini mencegah kecelakaan, bukan batas keamanan. Proses dengan akses shell tetap bisa memanggil tmux langsung.
- Di dalam sesi anak server ini tidak menawarkan tool, supaya sesi tidak beranak tanpa henti.
- Scrollback kosong bila Claude memakai mode layar penuh. Pakai tombol `PageUp`.
- Event sesi, termasuk jawaban terakhir, disimpan di `~/.local/state/ai-cli-interactive/<nama>/` dan dihapus oleh `stop`.

## Variabel lingkungan

| Variabel | Fungsi |
|---|---|
| `CLAUDE_BIN` | Path `claude` lain |
| `AI_CLI_INTERACTIVE_SOCKET` | Nama socket tmux dan folder state |

## Tes

`npm test` memakai tmux sungguhan dan `claude` tiruan, jadi tidak memakai kuota.
