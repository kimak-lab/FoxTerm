/** Texts of the checks of projects, see index.ts. */
export const checks = {
	// What a session shows.
	Checking: 'Memeriksa',
	Passed: 'Lulus',
	'Failed|check': 'Gagal',
	Outdated: 'Usang',
	'Took too long': 'Terlalu lama',
	Canceled: 'Dibatalkan',
	'Not checked': 'Belum diperiksa',
	'An agent is working in this folder, so the result will be outdated.': 'Agen sedang bekerja di folder ini, jadi hasilnya akan usang.',
	'The command is running.': 'Perintahnya sedang berjalan.',
	'The command exited with 0.': 'Perintahnya berakhir dengan kode 0.',
	'The command was ended by a signal.': 'Perintahnya dihentikan oleh sinyal.',
	'The command exited with {code}.': 'Perintahnya berakhir dengan kode {code}.',
	'It passed, but an agent has worked in this folder since then.': 'Hasilnya lulus, tetapi agen sudah bekerja lagi di folder ini setelahnya.',
	'It did not pass, but an agent has worked in this folder since then.': 'Hasilnya tidak lulus, tetapi agen sudah bekerja lagi di folder ini setelahnya.',
	'The command took too long, so FoxTerm ended it. That says nothing about the work.': 'Perintahnya terlalu lama, jadi FoxTerm menghentikannya. Ini tidak menunjukkan apa pun tentang hasil kerjanya.',
	'The check was canceled. That says nothing about the work.': 'Pemeriksaannya dibatalkan. Ini tidak menunjukkan apa pun tentang hasil kerjanya.',
	'The check has not run in this folder since FoxTerm was opened.': 'Pemeriksaan belum dijalankan di folder ini sejak FoxTerm dibuka.',
	'The check failed in {count} session': 'Pemeriksaan gagal di {count} session',
	'The check failed in {count} sessions': 'Pemeriksaan gagal di {count} session',
	// The button in the header of a terminal, and what it opens.
	'Check of {name}: {state}': 'Pemeriksaan {name}: {state}',
	Check: 'Pemeriksaan',
	'Took {duration}.': 'Lamanya {duration}.',
	'Also for {names}, in the same folder.': 'Berlaku juga untuk {names}, di folder yang sama.',
	'Output of the check': 'Output pemeriksaan',
	'Only the end is shown.': 'Hanya bagian akhir yang ditampilkan.',
	'It has not written anything.': 'Tidak ada yang ditulis.',
	'Run check': 'Jalankan pemeriksaan',
	'Run again': 'Jalankan lagi',
	'Cancel check': 'Batalkan pemeriksaan',
	'Change…': 'Ubah…',
	// The dialog of a project.
	'Check…': 'Pemeriksaan…',
	'Check of project {project}': 'Pemeriksaan project {project}',
	'A command that tells whether the work is good, such as the one that runs the tests. It passes if it exits with 0. You start it in the header of a session, and it runs in the folder of that session.':
		'Perintah yang menunjukkan apakah hasil kerjanya benar, misalnya perintah yang menjalankan tes. Lulus berarti berakhir dengan kode 0. Anda menjalankannya dari header session, dan perintahnya berjalan di folder session itu.',
	'It runs with all your rights, outside the sandbox of the agent, and so does the code that the agent has written.':
		'Perintah ini berjalan dengan semua hak Anda, di luar sandbox agen. Kode yang ditulis agen ikut berjalan dengan hak itu.',
	'Command|check': 'Perintah',
	'One line. A quick command is best. Leave it empty to have no check.': 'Satu baris. Sebaiknya perintah yang cepat. Kosongkan jika tidak memerlukan pemeriksaan.',
	'Minutes until it is ended': 'Batas waktu dalam menit'
};
