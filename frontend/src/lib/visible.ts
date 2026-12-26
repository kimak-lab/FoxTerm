/**
 * Which terminals the page shows. The app combines this with whether its window has the focus, to
 * decide whether the user has to be told about a terminal.
 */

/** How long the list has to settle, so that tiles that are just being rebuilt are not reported as gone. */
const SETTLE = 100;

export interface View {
	settingsOpen: boolean;
	/** Something else of the page is over the terminals, such as the maximized files panel. */
	covered?: boolean;
	/** The terminals of the project on display. */
	terminals: readonly { id: string; name: string }[];
	maximized?: { id: string };
	/** The names of the tiles of the grid that are not scrolled out of sight. */
	onScreen: ReadonlySet<string>;
}

/** The IDs of the terminals that the page shows. */
export function visibleTerminals({ settingsOpen, covered, terminals, maximized, onScreen }: View): string[] {
	if (settingsOpen || covered) return [];
	if (maximized) return [maximized.id];
	return terminals.filter((t) => onScreen.has(t.name)).map((t) => t.id);
}

/**
 * Whether enough of a tile can be seen: half of it, or half of the grid's area if the tile is taller
 * than that. The arguments are heights, shown being the part of the tile inside the area.
 */
export const isOnScreen = (shown: number, tile: number, area: number) => shown > 0 && shown >= Math.min(tile, area) / 2;

/** Returns a function that sends the list of terminals, but only if it has changed. */
export function reporter(send: (ids: string[]) => PromiseLike<unknown>) {
	let latest: string[] = [];
	// Unset at first, because the app may still have the list of the page before a reload.
	let sent: string | undefined;
	let timer: ReturnType<typeof setTimeout> | undefined;
	let calls = Promise.resolve();

	function flush() {
		timer = undefined;
		const ids = latest;
		const key = JSON.stringify(ids);
		if (key === sent) return;
		sent = key;
		// One call at a time, because the app may handle two calls in the other order.
		calls = calls.then(() => send(ids)).then(
			() => {},
			() => {
				sent = undefined;
			}
		);
	}

	return (ids: readonly string[]) => {
		latest = [...ids].sort();
		timer ??= setTimeout(flush, SETTLE);
	};
}
