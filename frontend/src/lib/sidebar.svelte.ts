const KEY = 'sidebar-width';
const DEFAULT = 256;
const MIN = 200;
const MAX = 480;

const clamp = (width: number, max = MAX) => Math.round(Math.min(Math.max(width, MIN), max));

/** The width of the sidebar in pixels. Only this window needs it, so it is not one of the app's settings. */
class SidebarWidth {
	readonly min = MIN;
	readonly max = MAX;
	current = $state(clamp(Number(localStorage.getItem(KEY)) || DEFAULT));
	/** Whether the user is dragging the edge. */
	dragging = $state(false);
	/** In a small window, the terminals keep at least half of the space. */
	css = $derived(`min(${this.current}px, 50vw)`);

	set(width: number) {
		this.current = clamp(width, Math.min(MAX, innerWidth / 2));
	}

	reset() {
		this.current = DEFAULT;
	}

	save() {
		localStorage.setItem(KEY, String(this.current));
	}
}

export const sidebarWidth = new SidebarWidth();
