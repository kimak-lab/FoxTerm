/** Texts of screen, see index.ts. */
export const screen = {
	// screen.ts
	'Nobody has control': 'Tidak ada yang memegang kendali',
	'View only': 'Hanya lihat',
	'You have control': 'Anda memegang kendali',
	'{name} has control': '{name} memegang kendali',
	'Copying between the two computers is turned off on {name}, in Settings > Remote access.':
		'Salin-tempel antar kedua komputer dimatikan di {name}, di Pengaturan > Akses remote.',
	'To copy between the two computers, set up the screen again on {name}, in Settings > Remote access, and keep “Allow Clipboard Access” on in the dialog.':
		'Untuk menyalin antar kedua komputer, atur ulang layar di {name}, di Pengaturan > Akses remote, dan biarkan “Allow Clipboard Access” aktif di dialognya.',
	'To copy between the two computers, update FoxTerm on {name}.': 'Untuk menyalin antar kedua komputer, perbarui FoxTerm di {name}.',
	'{count} bytes': '{count} byte',
	'{count} file': '{count} file',
	'{count} files': '{count} file',
	'Copy {what} ({size}) to {name}?': 'Salin {what} ({size}) ke {name}?',
	'Copy {what} ({size}) from {name}?': 'Salin {what} ({size}) dari {name}?',
	'Copying {what} to {name}: {done} of {size}': 'Menyalin {what} ke {name}: {done} dari {size}',
	'Copying {what} from {name}: {done} of {size}': 'Menyalin {what} dari {name}: {done} dari {size}',

	'This computer cannot show the video, because its web view is too old. On Linux, FoxTerm needs WebKitGTK 2.44 or newer for this.':
		'Komputer ini tidak bisa menampilkan video, karena web view-nya terlalu lama. Di Linux, FoxTerm memerlukan WebKitGTK 2.44 atau yang lebih baru untuk ini.',
	'This computer cannot show the video. On Linux, WebKitGTK needs the package gstreamer1.0-plugins-good, and FoxTerm a restart after that.':
		'Komputer ini tidak bisa menampilkan video. Di Linux, WebKitGTK memerlukan paket gstreamer1.0-plugins-good, lalu FoxTerm perlu dijalankan ulang.',
	'This computer cannot show the video: {error}': 'Komputer ini tidak bisa menampilkan video: {error}',

	// state/screen.svelte.ts
	'The connection has ended. Close this window and open the screen again.': 'Koneksi sudah berakhir. Tutup jendela ini lalu buka layarnya lagi.',

	// state/screen-sharing.svelte.ts
	'The window is shared, nobody watches': 'Jendela dibagikan, tidak ada yang melihat',
	'The screen is shared, nobody watches': 'Layar dibagikan, tidak ada yang melihat',
	'{names} watches this window': '{names} melihat jendela ini',
	'{names} watches this screen': '{names} melihat layar ini',
	'{names} watch this window': '{names} melihat jendela ini',
	'{names} watch this screen': '{names} melihat layar ini',

	// screen-sharing.svelte
	'Your devices can watch, but not use the mouse and keyboard. To let them, set up again and turn on “Allow Remote Interaction” in the dialog.':
		'Perangkat Anda bisa melihat, tetapi tidak bisa memakai mouse dan keyboard. Untuk mengizinkannya, atur ulang dan nyalakan “Allow Remote Interaction” di dialog.',
	'When this computer is locked, GNOME shows its screen to nobody. The GNOME extension “Allow Locked Remote Desktop” changes that. It is not installed, and FoxTerm does not install it.':
		'Saat komputer ini terkunci, GNOME tidak menampilkan layarnya kepada siapa pun. Ekstensi GNOME “Allow Locked Remote Desktop” mengubah hal itu. Ekstensi ini belum terpasang, dan FoxTerm tidak memasangnya.',
	'When this computer is locked, GNOME shows its screen to nobody. The extension “Allow Locked Remote Desktop” is installed, but turned off.':
		'Saat komputer ini terkunci, GNOME tidak menampilkan layarnya kepada siapa pun. Ekstensi “Allow Locked Remote Desktop” sudah terpasang, tetapi dimatikan.',
	'The extension “Allow Locked Remote Desktop” is on, so a locked screen can be opened too. Whoever unlocks it from a device has to type the password, and it is locked again when nobody watches anymore.':
		'Ekstensi “Allow Locked Remote Desktop” aktif, jadi layar yang terkunci juga bisa dibuka. Yang membuka kuncinya dari sebuah perangkat harus mengetik password, dan layar terkunci lagi saat tidak ada yang melihat.',
	Screen: 'Layar',
	'Checking this computer…': 'Memeriksa komputer ini…',
	'Let your devices open the screen': 'Izinkan perangkat Anda membuka layar',
	'Sharing was stopped, so no device can open the screen.': 'Berbagi layar dihentikan, jadi tidak ada perangkat yang bisa membuka layar.',
	'Every device above can open this screen at any time, also when nobody is here, and use the mouse and keyboard.':
		'Setiap perangkat di atas bisa membuka layar ini kapan saja, juga saat tidak ada orang di sini, serta memakai mouse dan keyboard.',
	'You choose a screen once in a dialog of your desktop. Then every device above can open it at any time, also when nobody is here, and use the mouse and keyboard. Turn on “Allow Remote Interaction” and keep “Allow Clipboard Access” and “Remember this selection” on in that dialog.':
		'Anda memilih layar satu kali di dialog desktop Anda. Setelah itu setiap perangkat di atas bisa membukanya kapan saja, juga saat tidak ada orang di sini, serta memakai mouse dan keyboard. Nyalakan “Allow Remote Interaction” dan biarkan “Allow Clipboard Access” serta “Remember this selection” aktif di dialog itu.',
	'Allow again': 'Izinkan lagi',
	'Waiting for the dialog…': 'Menunggu dialog…',
	'Set up again…': 'Atur ulang…',
	'Set up…': 'Atur…',
	'Copy and paste between the two computers': 'Salin-tempel antar kedua komputer',
	'Text, pictures, and files, for the device that has control. What is copied on it can be read by the programs here while it has control.':
		'Teks, gambar, dan file, untuk perangkat yang memegang kendali. Apa yang disalin di sana bisa dibaca program di sini selama ia memegang kendali.',
	'This does not work yet: set up the screen again, and keep “Allow Clipboard Access” on in the dialog.':
		'Ini belum berfungsi: atur ulang layar, dan biarkan “Allow Clipboard Access” aktif di dialog.',
	'Share something else now': 'Bagikan yang lain sekarang',
	'Until you stop, devices only see what you choose. After that, they cannot open the screen until you allow it again.':
		'Sampai Anda menghentikannya, perangkat hanya melihat apa yang Anda pilih. Setelah itu, mereka tidak bisa membuka layar sampai Anda mengizinkannya lagi.',
	'Share a window…': 'Bagikan jendela…',
	'Share a screen…': 'Bagikan layar…',
	'Take back control': 'Ambil kembali kendali',

	// screen-view.svelte
	'the other computer': 'komputer lain',
	'Connecting to {name}…': 'Menghubungkan ke {name}…',
	'Waiting for the first picture…': 'Menunggu gambar pertama…',
	'Screen of {name}': 'Layar {name}',
	'Every key goes to {name} while the screen has the keyboard. {keys} brings it back here.':
		'Semua tombol dikirim ke {name} selama layar memegang keyboard. {keys} mengembalikannya ke sini.',
	'Use the mouse and keyboard of {name}': 'Pakai mouse dan keyboard {name}',
	'You can only watch this screen. If it is your computer, set up the screen there again, and allow remote interaction in the dialog.':
		'Anda hanya bisa melihat layar ini. Jika ini komputer Anda, atur ulang layar di sana, dan izinkan interaksi remote di dialognya.',
	'Release control': 'Lepas kendali',
	'Take control': 'Ambil kendali',
	'Shortcuts that this computer would take itself': 'Shortcut yang biasanya ditangkap komputer ini sendiri',
	'Send keys': 'Kirim tombol',
	'Send keys to {name}': 'Kirim tombol ke {name}',
	'No copy and paste': 'Tanpa salin-tempel',
	'Take control and type the password to unlock it. It is locked again after you leave.':
		'Ambil kendali lalu ketik password untuk membuka kuncinya. Layar terkunci lagi setelah Anda keluar.',
	Locked: 'Terkunci',
	'Others who watch': 'Orang lain yang melihat',
	'How long a message takes to {name} and back': 'Waktu yang dibutuhkan pesan ke {name} dan kembali',
	'{delay} ms': '{delay} ms',
	'Show the screen in its own size': 'Tampilkan layar dalam ukuran aslinya',
	'Show all of the screen': 'Tampilkan seluruh layar',
	Fit: 'Sesuaikan',
	'Files copied': 'File yang disalin'
} as const;
