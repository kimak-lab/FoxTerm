package session

import (
	"errors"
	"fmt"
	"strings"
)

// Pagar agar dialog izin tetap dijawab manusia di jendela aplikasi. Hanya berlaku untuk
// input dari MCP. Ini mencegah kecelakaan, bukan batas keamanan: proses dengan akses
// shell tetap bisa memakai cara lain.

type keySeq struct {
	name, normal string
	// app dipakai saat program mengaktifkan mode application cursor keys.
	app string
}

var keys = []keySeq{
	{name: "Enter", normal: "\r"},
	{name: "Escape", normal: "\x1b"},
	{name: "Up", normal: "\x1b[A", app: "\x1bOA"},
	{name: "Down", normal: "\x1b[B", app: "\x1bOB"},
	{name: "Right", normal: "\x1b[C", app: "\x1bOC"},
	{name: "Left", normal: "\x1b[D", app: "\x1bOD"},
	{name: "Tab", normal: "\t"},
	{name: "Space", normal: " "},
	{name: "Backspace", normal: "\x7f"},
	{name: "PageUp", normal: "\x1b[5~"},
	{name: "PageDown", normal: "\x1b[6~"},
	{name: "Ctrl+C", normal: "\x03"},
	{name: "Ctrl+O", normal: "\x0f"},
	{name: "1", normal: "1"}, {name: "2", normal: "2"}, {name: "3", normal: "3"},
	{name: "4", normal: "4"}, {name: "5", normal: "5"}, {name: "6", normal: "6"},
	{name: "7", normal: "7"}, {name: "8", normal: "8"}, {name: "9", normal: "9"},
}

// KeyNames mengembalikan semua tombol yang boleh ditekan lewat MCP.
func KeyNames() []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k.name
	}
	return out
}

func findKey(name string) (keySeq, bool) {
	for _, k := range keys {
		if k.name == name {
			return k, true
		}
	}
	return keySeq{}, false
}

var blockedCommands = []string{
	"/permissions", "/allowed-tools", "/config", "/settings", "/sandbox", "/add-dir", "/login", "/logout",
}

func needsHuman(s Status) error {
	switch s {
	case Permission:
		return errors.New("Sesi menunggu persetujuan izin. Hanya pengguna yang boleh menjawabnya.")
	case Starting:
		return errors.New("Sesi belum siap, mungkin menunggu dialog kepercayaan folder atau login. Hanya pengguna yang boleh menjawabnya.")
	case Ended, Saved:
		return errors.New("Sesi tidak berjalan. Buka lagi dengan tool resume.")
	}
	return nil
}

func checkSend(s Status, text string) error {
	if err := needsHuman(s); err != nil {
		return err
	}
	switch s {
	case Working:
		return errors.New("Sesi masih bekerja. Panggil wait dulu, atau key Escape untuk menghentikannya.")
	case Question:
		return errors.New("Sesi menampilkan pertanyaan pilihan. Jawab dengan tool key.")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return errors.New("Teks kosong.")
	}
	if strings.ContainsFunc(text, func(r rune) bool {
		return r < 0x20 && r != '\t' && r != '\n' || r >= 0x7f && r <= 0x9f
	}) {
		return errors.New("Teks mengandung karakter kontrol.")
	}
	if strings.HasPrefix(trimmed, "!") {
		return errors.New("Awalan ! menjalankan shell tanpa dialog izin, jadi tidak diizinkan.")
	}
	word := strings.ToLower(strings.Fields(trimmed)[0])
	if strings.HasPrefix(word, "/") {
		for _, c := range blockedCommands {
			// Awalan ikut ditolak karena Enter bisa melengkapinya menjadi perintah penuh.
			if strings.HasPrefix(c, word) {
				return fmt.Errorf("%s mengubah izin atau akun, jadi hanya boleh dijalankan pengguna.", c)
			}
		}
	}
	return nil
}

func checkKey(s Status, key string) error {
	if err := needsHuman(s); err != nil {
		return err
	}
	if s == Working && key != "Escape" && key != "Ctrl+C" {
		return errors.New("Saat sesi bekerja hanya Escape dan Ctrl+C yang diizinkan, karena dialog izin bisa muncul kapan saja.")
	}
	return nil
}
