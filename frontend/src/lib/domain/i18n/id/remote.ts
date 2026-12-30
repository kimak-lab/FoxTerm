/** Texts of remote, see index.ts. */
export const remote = {
	// ports.ts
	'On|port': 'Aktif',
	'Off|port': 'Nonaktif',
	Disconnected: 'Terputus',
	'You chose {local} for port {remote}.': 'Anda memilih {local} untuk port {remote}.',
	'{remote} is in use on this computer, so it is {local} here.': '{remote} sedang dipakai di komputer ini, jadi di sini menjadi {local}.',
	'Port {remote} needs administrator rights on this computer, so it is {local} here.':
		'Port {remote} memerlukan hak administrator di komputer ini, jadi di sini menjadi {local}.',
	'Port {remote} is reserved on this computer, so it is {local} here.': 'Port {remote} dicadangkan di komputer ini, jadi di sini menjadi {local}.',
	'Your browser blocks port {remote}, so it is {local} here.': 'Browser Anda memblokir port {remote}, jadi di sini menjadi {local}.',
	'Sign-in redirects, CORS rules, and addresses that name port {remote} may not work.':
		'Redirect login, aturan CORS, dan alamat yang menyebut port {remote} mungkin tidak berfungsi.',
	'Your browser blocks port {local}. Choose another number for this computer to open it.':
		'Browser Anda memblokir port {local}. Pilih nomor lain di komputer ini untuk membukanya.',

	// add-computer.svelte
	'Add computer': 'Tambah komputer',
	'Use the terminals of another computer of yours. On that computer, open Settings > Remote access in FoxTerm, turn it on, and choose Add a device.':
		'Pakai terminal dari komputer Anda yang lain. Di komputer itu, buka Pengaturan > Akses remote di FoxTerm, nyalakan, lalu pilih Tambah perangkat.',
	'How to set it up': 'Cara mengaturnya',
	'Approve this computer on {name}, but only if it shows the same code:': 'Setujui komputer ini di {name}, tetapi hanya jika ia menampilkan kode yang sama:',
	'Connecting to {address}…': 'Menghubungkan ke {address}…',
	'computer or 192.168.1.20': 'nama komputer atau 192.168.1.20',
	'Its name or IP address in your local network or a VPN. Add a port only if you have changed it there, such as computer:30000.':
		'Nama atau alamat IP-nya di jaringan lokal atau VPN. Tambahkan port hanya jika Anda mengubahnya di sana, misalnya komputer:30000.',
	'Name (optional)': 'Nama (opsional)',
	'From the address': 'Dari alamat',

	// agent-access.svelte
	'Agents on {name}': 'Agen di {name}',
	'Lets AI agents on {name} open Claude Code and Codex sessions here. They only see sessions they opened. You confirm every prompt, unless you turn that off below, and always answer permission dialogs yourself.':
		'Mengizinkan agen AI di {name} membuka session Claude Code dan Codex di sini. Mereka hanya melihat session yang mereka buka. Anda mengonfirmasi setiap prompt, kecuali Anda mematikannya di bawah, dan dialog izin selalu Anda sendiri yang menjawab.',
	'Projects that agents may use': 'Project yang boleh dipakai agen',
	Off: 'Nonaktif',
	'Chosen projects (recommended)': 'Project pilihan (disarankan)',
	Projects: 'Project',
	'Folder changed. Allow again': 'Folder berubah. Izinkan lagi',
	'There are no projects on this computer yet.': 'Belum ada project di komputer ini.',
	'All projects': 'Semua project',
	'Also ones that are added later, by you or by an agent on this computer.': 'Termasuk yang ditambahkan nanti, oleh Anda atau oleh agen di komputer ini.',
	'Send their prompts without asking me': 'Kirim prompt mereka tanpa bertanya kepada saya',
	'Nobody reads a prompt before it runs here, so an agent on {name} that was misled can change files and use up your quota unnoticed. You are still asked if there may be other text in the terminal.':
		'Tidak ada yang membaca prompt sebelum dijalankan di sini, jadi agen di {name} yang tersesatkan bisa mengubah file dan menghabiskan kuota Anda tanpa ketahuan. Anda tetap ditanya jika mungkin ada teks lain di terminal.',
	'This decides where agents may open sessions, and what they see. It is not a sandbox: a session can reach files outside of its project, as its permission mode allows.':
		'Ini menentukan di mana agen boleh membuka session, dan apa yang mereka lihat. Ini bukan sandbox: sebuah session bisa menjangkau file di luar project-nya, sejauh diizinkan mode izinnya.',
	'Also close {count} session that agents lose access to': 'Tutup juga {count} session yang tidak bisa diakses agen lagi',
	'Also close {count} sessions that agents lose access to': 'Tutup juga {count} session yang tidak bisa diakses agen lagi',
	'Allow all projects': 'Izinkan semua project',

	// open-port.svelte
	'Your browser blocks port {local}. Choose another number for this computer in Ports.':
		'Browser Anda memblokir port {local}. Pilih nomor lain untuk komputer ini di Port.',
	'The port was turned off.': 'Port sudah dimatikan.',
	'Open port {port} of {name}?': 'Buka port {port} milik {name}?',
	'The link points to localhost on {name}, not on this computer. FoxTerm can make port {port} of {name} available here.':
		'Link ini menunjuk ke localhost di {name}, bukan di komputer ini. FoxTerm bisa membuat port {port} milik {name} tersedia di sini.',
	'Programs on this computer, including agents, can use the port while it is on. localhost cookies are shared with them.':
		'Program di komputer ini, termasuk agen, bisa memakai port ini selama aktif. Cookie localhost dipakai bersama mereka.',
	'{name} is not connected. The port cannot be opened until it is.': '{name} tidak terhubung. Port tidak bisa dibuka sampai terhubung.',
	'Turn on and open': 'Aktifkan dan buka',

	// people.svelte
	'{count} other is connected: {names}': '{count} orang lain terhubung: {names}',
	'{count} others are connected: {names}': '{count} orang lain terhubung: {names}',
	'Connected people': 'Orang yang terhubung',
	'Your location is hidden': 'Lokasi Anda disembunyikan',
	'Follows you': 'Mengikuti Anda',
	'Follow {name}': 'Ikuti {name}',
	Follow: 'Ikuti',
	'Hide where I am': 'Sembunyikan lokasi saya',
	'Others still see that you are connected.': 'Orang lain tetap melihat bahwa Anda terhubung.',

	// ports.svelte
	'Enter a port number from 1 to 65535.': 'Masukkan nomor port dari 1 sampai 65535.',
	'Ports of {name}': 'Port milik {name}',
	'{name} is not connected. Ports cannot be turned on until it is.': '{name} tidak terhubung. Port tidak bisa dinyalakan sampai terhubung.',
	'On {name}': 'Di {name}',
	Here: 'Di sini',
	Status: 'Status',
	'Open port {port}': 'Buka port {port}',
	'Turn off port {port}': 'Matikan port {port}',
	'Turn on port {port}': 'Aktifkan port {port}',
	'Turn off': 'Matikan',
	'Turn on': 'Aktifkan',
	'Remove port {port}': 'Hapus port {port}',
	'Choose the number here for port {port}': 'Pilih nomor di sini untuk port {port}',
	'Choose the number here': 'Pilih nomor di sini',
	'No ports yet. Add the number that a dev server on {name} listens on, such as 5173.':
		'Belum ada port. Tambahkan nomor yang dipakai dev server di {name}, misalnya 5173.',
	'Port on {name}': 'Port di {name}',
	'Port on this computer (optional)': 'Port di komputer ini (opsional)',
	'Port on this computer for port {port}': 'Port di komputer ini untuk port {port}',
	'The same, or the next free one': 'Sama, atau yang kosong berikutnya',
	'Add port…': 'Tambah port…',
	'Programs on this computer, including agents, can use these addresses while they are on. localhost cookies are shared with them.':
		'Program di komputer ini, termasuk agen, bisa memakai alamat ini selama aktif. Cookie localhost dipakai bersama mereka.',

	// remote-settings.svelte
	'Approved on {date}': 'Disetujui pada {date}',
	'Connected from {addresses} since {time}': 'Terhubung dari {addresses} sejak {time}',
	'{editor} since {time}': '{editor} sejak {time}',
	'Let editors on {name} open projects of this computer?': 'Izinkan editor di {name} membuka project komputer ini?',
	'An editor gets a shell here and all files of your user, not only the projects. While one is connected, other programs on that computer, including agents, may be able to use it too.':
		'Editor mendapat shell di sini dan semua file milik user Anda, bukan hanya project. Selama ada yang terhubung, program lain di komputer itu, termasuk agen, mungkin juga bisa memakainya.',
	'Allow editors': 'Izinkan editor',
	'all projects': 'semua project',
	'{count} project': '{count} project',
	'{count} projects': '{count} project',
	'no projects': 'tanpa project',
	'Agents: {access}': 'Agen: {access}',
	off: 'nonaktif',
	'prompts are not confirmed': 'prompt tidak dikonfirmasi',
	'{count} session': '{count} session',
	'{count} sessions': '{count} session',
	'folder changed': 'folder berubah',
	'It is disconnected right away and cannot connect again. What it has already seen or copied cannot be taken back.':
		'Perangkat itu langsung diputus dan tidak bisa terhubung lagi. Apa yang sudah dilihat atau disalinnya tidak bisa ditarik kembali.',
	'Replace the key of this computer?': 'Ganti kunci komputer ini?',
	'All devices are disconnected and removed. Each of them has to remove this computer and add it again. Do this if someone else may have copied the files of FoxTerm.':
		'Semua perangkat diputus dan dihapus. Masing-masing harus menghapus komputer ini lalu menambahkannya lagi. Lakukan ini jika orang lain mungkin sudah menyalin file FoxTerm.',
	'Replace key': 'Ganti kunci',
	'Let your other computers connect': 'Izinkan komputer Anda yang lain terhubung',
	'From your local network or a VPN, on the port below. A computer that you approve can do everything that you can do here: type, answer permission dialogs, and open shells. While this is on, closing the window only hides it.':
		'Dari jaringan lokal atau VPN, di port di bawah. Komputer yang Anda setujui bisa melakukan semua yang bisa Anda lakukan di sini: mengetik, menjawab dialog izin, dan membuka shell. Selama ini aktif, menutup jendela hanya menyembunyikannya.',
	Port: 'Port',
	'UDP, and TCP for networks that block UDP. A firewall on this computer must let both in. If you change it, add this computer again on the others, with the new port.':
		'UDP, dan TCP untuk jaringan yang memblokir UDP. Firewall di komputer ini harus mengizinkan keduanya masuk. Jika Anda mengubahnya, tambahkan lagi komputer ini di komputer lain, dengan port baru.',
	Devices: 'Perangkat',
	'Agents…': 'Agen…',
	Editors: 'Editor',
	'none is connected': 'tidak ada yang terhubung',
	'Stop the editors on {name}': 'Hentikan editor di {name}',
	'Ports of this computer that are open on {name}. It can turn a port on again after you turn it off.':
		'Port komputer ini yang terbuka di {name}. Perangkat itu bisa menyalakan lagi port yang Anda matikan.',
	'Open ports on {name}': 'Port terbuka di {name}',
	'since {time}': 'sejak {time}',
	'Turn off port {port} of {project} on {name}': 'Matikan port {port} milik {project} di {name}',
	'No device can connect yet.': 'Belum ada perangkat yang bisa terhubung.',
	'A device at {address} wants to connect. Approve it only if it shows this code:': 'Perangkat di {address} ingin terhubung. Setujui hanya jika ia menampilkan kode ini:',
	'The codes are the same, approve': 'Kodenya sama, setujui',
	'On the other computer, choose {button} below the list of projects. This waits until {time}.':
		'Di komputer lain, pilih {button} di bawah daftar project. Ditunggu sampai {time}.',
	'Add a device': 'Tambah perangkat',
	Security: 'Keamanan',
	'Key of this computer': 'Kunci komputer ini',
	'Devices recognize this computer by it.': 'Perangkat mengenali komputer ini lewat kunci tersebut.',
	'Replace…': 'Ganti…',
	'Who connected, what was opened, and what was refused. Never what was typed or shown.':
		'Siapa yang terhubung, apa yang dibuka, dan apa yang ditolak. Tidak pernah berisi apa yang diketik atau ditampilkan.',
	Show: 'Tampilkan',
	'{person} and {other}': '{person} dan {other}',
	'port {port}': 'port {port}',
	'Nothing yet': 'Belum ada apa-apa'
} as const;
