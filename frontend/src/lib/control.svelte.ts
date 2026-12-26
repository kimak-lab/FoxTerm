import { Events } from '@wailsio/runtime';
import { SessionService } from '../../bindings/foxterm';
import { newsText, type Control, type News } from '#lib/control.ts';

/** How long what has just happened stays with a terminal. */
const NEWS_MS = 8000;

/** Who has control of the terminals, as far as it concerns the user. The computers that run them decide it. */
class Controls {
	/** By computer, "" for this one. */
	#lists = $state.raw<Partial<Record<string, Control[] | null>>>({});
	/** By terminal. */
	#news = $state<Record<string, string>>({});
	#timers = new Map<string, ReturnType<typeof setTimeout>>();

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = Events.On('control', (e) => {
			fresh = true;
			this.#lists = e.data ?? {};
		});
		const offNews = Events.On('control-news', (e) => this.#tell(e.data));
		void SessionService.Controls().then((lists) => {
			if (!fresh) this.#lists = lists ?? {};
		});
		return () => {
			off();
			offNews();
		};
	}

	/** The control of a terminal, if it concerns the user. */
	of(id: string) {
		const computer = id.includes(':') ? id.slice(0, id.indexOf(':')) : '';
		return this.#lists[computer]?.find((c) => c.terminal === id);
	}

	/** What has just happened with a terminal, or "". */
	news(id: string) {
		return this.#news[id] ?? '';
	}

	dismiss(id: string) {
		clearTimeout(this.#timers.get(id));
		this.#timers.delete(id);
		delete this.#news[id];
	}

	#tell(news: News) {
		this.dismiss(news.terminal);
		this.#news[news.terminal] = newsText(news);
		this.#timers.set(
			news.terminal,
			setTimeout(() => this.dismiss(news.terminal), NEWS_MS)
		);
	}
}

export const controls = new Controls();
