import { Events } from '@wailsio/runtime';
import { UpdateService, type Update } from '../../bindings/ai-cli-interactive';

class Updates {
	/** The newer version that can be installed. */
	available = $state.raw<Update | null>(null);

	/** Follows the checks made by the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = Events.On('update', (e) => {
			fresh = true;
			this.available = e.data;
		});
		void UpdateService.Available().then((update) => {
			if (!fresh) this.available = update;
		});
		return off;
	}
}

export const updates = new Updates();
