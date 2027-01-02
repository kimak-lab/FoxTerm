import { imageText } from '#lib/domain/board.ts';
import { errorText } from '#lib/domain/errors.ts';
import { BoardService } from '#lib/infra/backend.ts';
import { boards } from '#lib/state/board.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

type Ready = { id: string; name: string };

/** An image that is being made ready, or could not be. */
export interface Upload {
	key: number;
	name: string;
	error: string;
	/** Tries it again, if that can help. */
	retry?: () => void;
}

const base64 = (file: Blob) =>
	new Promise<string>((resolve, reject) => {
		const reader = new FileReader();
		reader.onload = () => resolve(String(reader.result).replace(/^[^,]*,/, ''));
		reader.onerror = () => reject(reader.error ?? new Error());
		reader.readAsDataURL(file);
	});

/** As in internal/domain/picture, so that a large file is not read for nothing. */
const MAX_SOURCE = 20 << 20;

/** Images for one text. They stay on this computer until the text is saved. */
export class Uploads {
	list = $state.raw<Upload[]>([]);
	busy = $derived(this.list.some((u) => !u.error));
	readonly #put: (text: string) => void;
	#keys = 0;

	/** put writes something at the cursor of the text. */
	constructor(put: (text: string) => void) {
		this.#put = put;
	}

	dismiss(key: number) {
		this.list = this.list.filter((u) => u.key !== key);
	}

	async #add(name: string, make: (account: string, org: string) => Promise<Ready>) {
		const place = boards.place;
		if (!place) return;
		const key = ++this.#keys;
		this.list = [...this.list, { key, name, error: '' }];
		try {
			const image = await make(place.account, place.org);
			if (image.id) this.#put(imageText(image));
			this.dismiss(key);
		} catch (e) {
			const retry = () => {
				this.dismiss(key);
				void this.#add(name, make);
			};
			this.list = this.list.map((u) => (u.key === key ? { ...u, error: errorText(e), retry } : u));
		}
	}

	choose() {
		return this.#add(t('Image'), (account, org) => BoardService.ChooseImage(account, org));
	}

	/** Takes images out of a paste. Text is left to the editor. */
	paste(e: ClipboardEvent) {
		const files = [...(e.clipboardData?.files ?? [])].filter((f) => f.type.startsWith('image/'));
		if (files.length) {
			e.preventDefault();
			for (const f of files)
				void this.#add(f.name || t('Image'), async (account, org) => {
					if (f.size > MAX_SOURCE) throw new Error(t('Image is too large. The limit is 20 MB.'));
					return BoardService.AddImage(account, org, f.name || 'image.png', await base64(f));
				});
			return;
		}
		// The webview of Linux does not say that there is an image. Then the app looks itself.
		if (e.clipboardData?.types.some((type) => type.startsWith('text/'))) return;
		e.preventDefault();
		void this.#add(t('Image'), (account, org) => BoardService.PasteImage(account, org));
	}
}
