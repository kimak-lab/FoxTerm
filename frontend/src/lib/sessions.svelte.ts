import { Events } from '@wailsio/runtime';
import { SessionService } from '../../bindings/ai-cli-interactive';
import { Status, type Info, type StartOptions } from '../../bindings/ai-cli-interactive/internal/session';

export { Status, type Info };

export const statusLabel: Record<Status, string> = {
	[Status.$zero]: '',
	[Status.Starting]: 'Memulai',
	[Status.Idle]: 'Siap',
	[Status.Working]: 'Bekerja',
	[Status.Question]: 'Bertanya',
	[Status.Permission]: 'Butuh izin',
	[Status.Ended]: 'Berakhir'
};

class Sessions {
	list = $state.raw<Info[]>([]);
	#selected = $state<string>();

	/** Sesi yang tampil. Kembali ke sesi pertama bila yang dipilih sudah ditutup. */
	current = $derived(this.list.find((s) => s.id === this.#selected) ?? this.list[0]);

	/** Mengikuti perubahan dari aplikasi. Mengembalikan fungsi untuk berhenti. */
	connect() {
		let fresh = false;
		const off = Events.On('sessions', (e) => {
			fresh = true;
			this.list = e.data ?? [];
		});
		void SessionService.List().then((list) => {
			if (!fresh) this.list = list ?? [];
		});
		return off;
	}

	select(id: string) {
		this.#selected = id;
	}

	async start(options: StartOptions) {
		this.select((await SessionService.Start(options)).id);
	}

	stop(name: string) {
		return SessionService.Stop(name);
	}
}

export const sessions = new Sessions();

export function errorText(e: unknown) {
	return e instanceof Error ? e.message : String(e);
}
