/** Texts of the worktrees, see index.ts. */
export const worktrees = {
	// The list.
	'Worktrees of {project}': 'Worktree {project}',
	'Made with “In a new worktree” in a new terminal. Closing a terminal does not remove its worktree.':
		'Dibuat dengan “Di worktree baru” pada terminal baru. Menutup terminal tidak menghapus worktree-nya.',
	'There are none.': 'Belum ada.',
	'From {repo}': 'Dari {repo}',
	'Its project was removed.': 'Project-nya sudah dihapus.',
	'The folder is gone.': 'Folder-nya sudah tidak ada.',
	'Terminals: {names} ({count} running)': 'Terminal: {names} ({count} berjalan)',
	'Terminals: {names}': 'Terminal: {names}',
	'Make the folder of worktree {branch} again': 'Buat lagi folder worktree {branch}',
	'Create again': 'Buat lagi',
	'Remove worktree {branch}': 'Hapus worktree {branch}',
	'Remove…': 'Hapus…',

	// Removing one.
	'Remove worktree': 'Hapus worktree',
	'Looking at what is in it…': 'Memeriksa isinya…',
	'Remove the worktree of branch {branch}?': 'Hapus worktree branch {branch}?',
	'Close the terminals that run in it first: {names}.': 'Tutup dulu terminal yang berjalan di dalamnya: {names}.',
	'It is locked. Run "git worktree unlock" for {path} first.': 'Worktree terkunci. Jalankan "git worktree unlock" untuk {path} dulu.',
	'Changes that are not committed': 'Perubahan yang belum di-commit',
	'New files': 'File baru',
	'Ignored by Git, deleted too': 'Diabaikan Git, ikut terhapus',
	'Marked so that Git does not show changes': 'Ditandai agar Git tidak menampilkan perubahan',
	'Commits on no branch, lost': 'Commit tanpa branch, akan hilang',
	'Commits only on this branch, kept with it': 'Commit yang hanya ada di branch ini, tetap tersimpan bersamanya',
	'May contain work that cannot be checked': 'Mungkin berisi pekerjaan yang tidak dapat diperiksa',
	'Still there after an earlier removal': 'Masih tersisa setelah penghapusan sebelumnya',
	'The folder {path} is already gone. This makes Git forget the worktree. The branch is kept.':
		'Folder {path} sudah tidak ada. Ini membuat Git melupakan worktree-nya. Branch tetap disimpan.',
	'An earlier removal did not finish. This deletes {path} with what is still in it.':
		'Penghapusan sebelumnya belum selesai. Ini menghapus {path} beserta isinya yang tersisa.',
	'This deletes {path} and everything in it. The branch is kept.': 'Ini menghapus {path} beserta semua isinya. Branch tetap disimpan.',
	'It has no uncommitted, new, or ignored files.': 'Tidak ada file yang belum di-commit, baru, atau diabaikan.',
	'The terminals {names} stay, and open in the folder of the repository afterwards.':
		'Terminal {names} tetap ada, dan setelah ini dibuka di folder repository.',
	'Delete the branch {name} too?': 'Hapus juga branch {name}?',
	'The worktree is removed. The branch has a commit that no other branch, remote, or tag has. Deleting the branch loses it.':
		'Worktree sudah dihapus. Branch ini punya satu commit yang tidak ada di branch, remote, atau tag lain. Menghapus branch akan menghilangkannya.',
	'The worktree is removed. The branch has {count} commits that no other branch, remote, or tag has. Deleting the branch loses them.':
		'Worktree sudah dihapus. Branch ini punya {count} commit yang tidak ada di branch, remote, atau tag lain. Menghapus branch akan menghilangkannya.',
	'The worktree is removed. The branch has no commits that are only there.': 'Worktree sudah dihapus. Branch ini tidak punya commit yang hanya ada di situ.',
	'Commits only on this branch': 'Commit yang hanya ada di branch ini',
	'Delete branch': 'Hapus branch',
	'Keep branch': 'Pertahankan branch'
} as const;
