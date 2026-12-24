# ai-cli-interactive

Aplikasi desktop untuk menjalankan sesi Claude Code interaktif, sekaligus server MCP supaya agent lain bisa mengendalikannya. Dibuat dengan Wails v3 dan SvelteKit.

## Pemasangan

Butuh Linux dengan GTK 4 dan WebKitGTK 6.0, Go 1.27+, Node.js, `wails3`, dan `claude`.

```bash
wails3 build
claude mcp add -s user ai-cli-interactive -- "$PWD/bin/ai-cli-interactive" mcp
```

## Pemakaian

Jalankan `./bin/ai-cli-interactive`, atau biarkan tool `start` membukanya.

- Menutup jendela saat masih ada sesi hanya menyembunyikannya. Jalankan aplikasi lagi atau pakai ikon tray untuk memunculkannya.
- "Tutup semua sesi dan keluar" di menu tray menghentikan semuanya. Sesi tidak bertahan setelah aplikasi keluar, tetapi percakapannya bisa dilanjutkan dengan `claude --resume`.
- Di terminal: `Ctrl+Shift+C` menyalin, `Ctrl+Shift+V` menempel, `Shift+Enter` membuat baris baru.

## Tool MCP

| Tool | Fungsi |
|---|---|
| `start` | Membuka sesi di `cwd`, dengan `model` dan `permission_mode` (`manual`, `plan`, `acceptEdits`) |
| `send` | Mengetik prompt atau slash command lalu Enter, hanya saat `idle` |
| `key` | Menekan tombol, misalnya `Down`, `Enter`, `Escape` |
| `wait` | Menunggu sesi selesai atau butuh sesuatu, lalu mengembalikan jawaban terakhir |
| `screen` | Membaca layar dan scrollback |
| `list`, `stop` | Melihat dan menutup sesi |

Status dihitung dari hook Claude Code yang dipasang per sesi lewat `--settings`, bukan dari teks layar: `starting`, `idle`, `working`, `question`, `permission`, `ended`. Hook dan setelan Anda sendiri tetap berlaku.

## Batasan

- Dialog izin, persetujuan rencana, dan kepercayaan folder hanya bisa dijawab di jendela aplikasi. Semua input MCP ditolak selama dialog itu terbuka.
- Setelah izin disetujui, status tetap `permission` sampai tool selesai berjalan.
- Awalan `!`, Shift+Tab, dan perintah seperti `/permissions` atau `/config` ditolak dari MCP karena bisa melewati atau mengubah izin.
- Pagar ini mencegah kecelakaan, bukan batas keamanan. Proses lain milik pengguna yang sama tetap bisa mencari jalan lain.
- Di dalam sesi, server MCP ini tidak menawarkan tool, supaya sesi tidak beranak tanpa henti.

## Struktur

| Lokasi | Isi |
|---|---|
| `main.go`, `app.go`, `service.go` | Subcommand, jendela Wails, dan API untuk UI |
| `internal/session` | PTY, emulator terminal, status, dan pagar input |
| `internal/control` | Unix socket antara aplikasi, `mcp`, dan `hook` |
| `internal/mcpserver` | Tool MCP |
| `frontend` | UI SvelteKit (SPA) dengan xterm.js |

Socket dan log berada di `$XDG_RUNTIME_DIR/ai-cli-interactive/`.

| Variabel | Fungsi |
|---|---|
| `CLAUDE_BIN` | Path `claude` lain |
| `AI_CLI_INTERACTIVE_SOCKET` | Nama folder socket, untuk menjalankan instance terpisah |

## Pengembangan

```bash
wails3 task dev    # hot reload
wails3 task test   # vet, test Go, dan pemeriksaan tipe frontend
```

Test memakai Claude tiruan, jadi tidak memakai kuota.

## Versi lama

Versi tmux (`src/`, `test/`, `dist/`, `tmux.conf`, `package.json`) masih ada selama masa peralihan. Lihat [README-tmux.md](README-tmux.md).
