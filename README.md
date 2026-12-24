# ai-cli-interactive

Aplikasi desktop untuk menjalankan sesi Claude Code interaktif dan shell, dikelompokkan per project, sekaligus server MCP supaya agent lain bisa mengendalikan sesi Claude-nya. Dibuat dengan Wails v3 dan SvelteKit.

## Pemasangan

Butuh Linux dengan GTK 4 dan WebKitGTK 6.0, Go 1.27+, Node.js, `wails3`, dan `claude`.

```bash
wails3 build
claude mcp add -s user ai-cli-interactive -- "$PWD/bin/ai-cli-interactive" mcp
```

## Pemakaian

Jalankan `./bin/ai-cli-interactive`, atau biarkan tool `start` membukanya.

- Satu project adalah satu folder, berapa pun repo di dalamnya. Setiap project bisa berisi banyak terminal: Claude Code atau shell.
- Project dan terminal tersimpan saat aplikasi keluar. Terminal yang tersimpan baru dijalankan saat diklik: Claude melanjutkan percakapan terakhirnya, shell mulai dari awal di folder yang sama.
- Semua terminal satu project tampil bersama dalam grid dua kolom. Seret judulnya untuk memindahkan: ke sisi kiri atau kanan terminal lain untuk berdampingan, ke tepi atas atau bawahnya untuk baris sendiri. Tarik batas di antaranya untuk mengubah ukuran, klik dua kali judulnya untuk memperbesar. Susunannya ikut tersimpan.
- Menghapus project menutup terminalnya, tanpa menyentuh foldernya.
- Menutup jendela saat masih ada terminal yang berjalan hanya menyembunyikannya. Jalankan aplikasi lagi atau pakai ikon tray untuk memunculkannya.
- "Hentikan semua terminal dan keluar" di menu tray menghentikan semua proses.
- Di terminal: `Ctrl+Shift+C` menyalin, `Ctrl+Shift+V` menempel, `Shift+Enter` membuat baris baru di Claude Code.

## Tool MCP

| Tool | Fungsi |
|---|---|
| `start` | Membuka sesi di `cwd`, dengan `model` dan `permission_mode` (`manual`, `plan`, `acceptEdits`) |
| `resume` | Membuka lagi sesi `saved` atau `ended` dan melanjutkan percakapannya |
| `send` | Mengetik prompt atau slash command lalu Enter, hanya saat `idle` |
| `key` | Menekan tombol, misalnya `Down`, `Enter`, `Escape` |
| `wait` | Menunggu sesi selesai atau butuh sesuatu, lalu mengembalikan jawaban terakhir |
| `screen` | Membaca layar dan scrollback |
| `list`, `stop` | Melihat dan menutup sesi |

Sesi disebut dengan nama lengkap `project/terminal`, misalnya `toko-online/api`. `start` cukup memakai nama terminal: sesinya masuk ke project terdekat yang memuat `cwd`, atau ke project baru bila belum ada.

Status dihitung dari hook Claude Code yang dipasang per sesi lewat `--settings`, bukan dari teks layar: `starting`, `idle`, `working`, `question`, `permission`, `ended`, ditambah `saved` untuk sesi yang belum dibuka lagi. Hook dan setelan Anda sendiri tetap berlaku.

## Batasan

- Dialog izin, persetujuan rencana, dan kepercayaan folder hanya bisa dijawab di jendela aplikasi. Semua input MCP ditolak selama dialog itu terbuka.
- Setelah izin disetujui, status tetap `permission` sampai tool selesai berjalan.
- Shell tidak terlihat dari MCP, karena mengetik di shell akan melewati dialog izin.
- Awalan `!`, Shift+Tab, dan perintah seperti `/permissions` atau `/config` ditolak dari MCP karena bisa melewati atau mengubah izin.
- Pagar ini mencegah kecelakaan, bukan batas keamanan. Proses lain milik pengguna yang sama tetap bisa mencari jalan lain.
- Di dalam sesi, server MCP ini tidak menawarkan tool, supaya sesi tidak beranak tanpa henti.

## Struktur

| Lokasi | Isi |
|---|---|
| `main.go`, `app.go`, `service.go` | Subcommand, jendela Wails, dan API untuk UI |
| `internal/session` | Project, penyimpanan, PTY, emulator terminal, status, dan pagar input |
| `internal/control` | Unix socket antara aplikasi, `mcp`, dan `hook` |
| `internal/mcpserver` | Tool MCP |
| `frontend` | UI SvelteKit (SPA) dengan xterm.js dan [shadcn-svelte](https://shadcn-svelte.com). Komponennya di `src/lib/components/ui`, ditambah dengan `npx shadcn-svelte@latest add <nama>` |

Socket dan log berada di `$XDG_RUNTIME_DIR/ai-cli-interactive/`. Daftar project berada di `~/.config/ai-cli-interactive/projects.json`.

| Variabel | Fungsi |
|---|---|
| `CLAUDE_BIN` | Path `claude` lain |
| `AI_CLI_INTERACTIVE_SOCKET` | Nama folder socket dan daftar project, untuk menjalankan instance terpisah |

## Pengembangan

```bash
wails3 task dev    # hot reload
wails3 task test   # vet, test Go, serta pemeriksaan tipe dan test frontend
```

Test memakai Claude tiruan, jadi tidak memakai kuota.
