/** Texts of the rules of the page, see index.ts. */
export const domain = {
	// Comments.
	'This computer': 'Komputer ini',
	'{name} (you)': '{name} (Anda)',
	'Delete the comment of {name}': 'Hapus komentar {name}',
	'Comments on {name}, {count} not resolved': 'Komentar di {name}, {count} belum selesai',

	// Control of a terminal.
	'The owner': 'Pemilik',
	'{name} asks for control.': '{name} meminta kendali.',
	'You have control.': 'Anda memegang kendali.',
	'{name} has control. You have asked for it.': '{name} memegang kendali. Anda sudah memintanya.',
	'{name} has control.': '{name} memegang kendali.',
	'{name} took control.': '{name} mengambil kendali.',
	'{name} gave you control.': '{name} memberi Anda kendali.',
	'{name} keeps control.': '{name} tetap memegang kendali.',
	'{name} no longer has control. You can type.': '{name} tidak lagi memegang kendali. Anda dapat mengetik.',
	'{name} asks you to send the shared draft.': '{name} meminta Anda mengirim draf bersama.',

	// Following and who is here.
	'Following {name}': 'Mengikuti {name}',
	'{name} is somewhere you cannot see': '{name} berada di tempat yang tidak dapat Anda lihat',
	'Stopped following {name}: the two views would follow each other.': 'Berhenti mengikuti {name}: kedua tampilan akan saling mengikuti.',
	'Stopped following {name}: they are no longer connected.': 'Berhenti mengikuti {name}: ia sudah tidak terhubung.',
	'Stopped following {name}.': 'Berhenti mengikuti {name}.',
	'Finish typing before you follow someone.': 'Selesaikan ketikan sebelum mengikuti seseorang.',
	'{names} follows you': '{names} mengikuti Anda',
	'{names} follow you': '{names} mengikuti Anda',
	'{count} people': '{count} orang',
	'{first} and {second}': '{first} dan {second}',
	'{names} is typing': '{names} sedang mengetik',
	'{names} are typing': '{names} sedang mengetik',
	'Typing in {project} · {terminal}': 'Mengetik di {project} · {terminal}',
	'Location not shown': 'Lokasi tidak ditampilkan'
} as const;
