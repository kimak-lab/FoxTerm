/** Texts of the editors, see index.ts. */
export const editors = {
	// The question when an editor connects.
	'another computer': 'komputer lain',
	'Let {editor} connect to {computer}?': 'Izinkan {editor} terhubung ke {computer}?',
	'A program that looks like {editor} wants to run commands on {computer}, and you have not just opened a project from FoxTerm. It can be your editor that connects again, or an agent. Refuse it if you did not expect it.':
		'Program yang tampak seperti {editor} ingin menjalankan perintah di {computer}, padahal Anda tidak baru saja membuka project dari FoxTerm. Bisa jadi itu editor Anda yang terhubung lagi, atau sebuah agen. Tolak jika Anda tidak menduganya.',
	'Started by': 'Dijalankan oleh',
	'Not known': 'Tidak diketahui',
	'Without an answer, it is refused at {time}.': 'Tanpa jawaban, permintaan ditolak pada {time}.',
	Refuse: 'Tolak',
	'Let it connect': 'Izinkan terhubung',

	// The settings.
	Editors: 'Editor',
	'The Files panel can open a project, a folder, or a file in one of these. For a project of another computer, the editor connects through FoxTerm.':
		'Panel file dapat membuka project, folder, atau file di salah satu editor ini. Untuk project di komputer lain, editor terhubung lewat FoxTerm.',
	'Editor for projects of this computer': 'Editor untuk project komputer ini',
	'Ask the first time': 'Tanya saat pertama kali',
	'It changes to the one that you used last.': 'Berubah ke editor yang terakhir Anda pakai.',
	'Not found': 'Tidak ditemukan',
	'This program cannot be run anymore. Choose another one, or leave this empty.': 'Program ini tidak dapat dijalankan lagi. Pilih yang lain, atau kosongkan.',
	'Leave this empty to let the app find it.': 'Kosongkan agar aplikasi mencarinya sendiri.',
	'Editors for projects of {computer}': 'Editor untuk project di {computer}',
	'Connected: {editors}': 'Terhubung: {editors}',
	'{editor} since {time}': '{editor} sejak {time}',
	'No editor is connected.': 'Tidak ada editor yang terhubung.',
	'Off. Editors on this computer cannot open its projects.': 'Mati. Editor di komputer ini tidak dapat membuka project-nya.',
	'Stop the editors on {computer}': 'Hentikan editor di {computer}',

	// The button and menu that open in an editor.
	project: 'project',
	file: 'file',
	'Choose an editor for this project': 'Pilih editor untuk project ini',
	'Choose an editor for this file': 'Pilih editor untuk file ini',
	'Open this project in…': 'Buka project ini di…',
	'Open this file in…': 'Buka file ini di…',
	'No editor was found. Choose one in Settings…': 'Tidak ada editor yang ditemukan. Pilih di Pengaturan…',
	'Open this project in an editor': 'Buka project ini di editor',
	'Open this project in an editor, on {computer}': 'Buka project ini di editor, di {computer}',
	'Open this file in an editor': 'Buka file ini di editor',
	'Open this file in an editor, on {computer}': 'Buka file ini di editor, di {computer}',
	'Open in another editor': 'Buka di editor lain',
	'Open in': 'Buka di',
	'Choose an editor…': 'Pilih editor…',
	'Open in {editor}, on {computer}': 'Buka di {editor}, di {computer}',
	'Open in {editor}': 'Buka di {editor}',

	// Turning the editors on and opening.
	'While an editor is connected, other programs on this computer, including agents, may be able to use it to run commands on {computer}. FoxTerm also adds a line to the ssh settings of your user, because the editors find the computer there. Editors must be allowed for this device on {computer} too.':
		'Selama editor terhubung, program lain di komputer ini, termasuk agen, mungkin dapat memakainya untuk menjalankan perintah di {computer}. FoxTerm juga menambahkan satu baris ke pengaturan ssh pengguna Anda, karena editor mencari komputer itu di sana. Editor juga harus diizinkan untuk perangkat ini di {computer}.',
	'Let editors open projects of {computer}?': 'Izinkan editor membuka project di {computer}?',
	'Turn on editors': 'Aktifkan editor',
	'Opening {project} on {computer} in {editor}…': 'Membuka {project} di {computer} dengan {editor}…',
	'Opening {project} in {editor}…': 'Membuka {project} di {editor}…'
} as const;
