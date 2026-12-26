import type { SavedRow, Tile } from '#lib/domain/types.ts';

/** One grid row, holding one or two terminals. Sizes are percentages. */
export interface Row extends SavedRow {
	tiles: Tile[];
}

export type Side = 'left' | 'right' | 'top' | 'bottom';

export const COLUMNS = 2;

/** The side of a tile that a point in it is for: the top or bottom quarter, or else the left or right half. */
export function sideAt(box: { left: number; top: number; width: number; height: number }, x: number, y: number): Side {
	const fromTop = (y - box.top) / box.height;
	if (fromTop < 0.25) return 'top';
	if (fromTop > 0.75) return 'bottom';
	return x < box.left + box.width / 2 ? 'left' : 'right';
}

const copy = (rows: readonly Row[]): Row[] => rows.map((r) => ({ ...r, tiles: r.tiles.map((t) => ({ ...t })) }));

/** Makes the sizes add up to 100. A size of 0 means the average of the others. */
function balance<T>(items: T[], size: (item: T) => number, set: (item: T, value: number) => void) {
	const known = items.map(size).filter((n) => n > 0);
	const average = known.length ? known.reduce((a, b) => a + b) / known.length : 1;
	const sizes = items.map((item) => (size(item) > 0 ? size(item) : average));
	const total = sizes.reduce((a, b) => a + b, 0);
	items.forEach((item, i) => set(item, (sizes[i] / total) * 100));
}

function tidy(rows: Row[]) {
	const out = rows.filter((r) => r.tiles.length);
	balance(out, (r) => r.height, (r, height) => (r.height = height));
	for (const r of out) balance(r.tiles, (t) => t.width, (t, width) => (t.width = width));
	return out;
}

function find(rows: Row[], name: string) {
	const row = rows.findIndex((r) => r.tiles.some((t) => t.name === name));
	return { row, column: row < 0 ? -1 : rows[row].tiles.findIndex((t) => t.name === name) };
}

/** Fits a saved layout to the terminals that exist. New terminals fill the free space at the end. */
export function fit(saved: readonly SavedRow[] | null | undefined, names: readonly string[]): Row[] {
	const missing = new Set(names);
	const rows: Row[] = (saved ?? []).map((r) => ({
		height: r.height,
		tiles: (r.tiles ?? []).filter((t) => missing.delete(t.name)).slice(0, COLUMNS).map((t) => ({ ...t }))
	}));
	const out = rows.filter((r) => r.tiles.length);
	const placed = new Set(out.flatMap((r) => r.tiles.map((t) => t.name)));
	for (const name of names) {
		if (placed.has(name)) continue;
		const last = out.at(-1);
		if (last && last.tiles.length < COLUMNS) last.tiles.push({ name, width: 0 });
		else out.push({ height: 0, tiles: [{ name, width: 0 }] });
	}
	return tidy(out);
}

/** Follows renamed terminals, given as old name to new name. Tiles of closed terminals make way for them. */
export function rename(rows: readonly Row[], names: ReadonlyMap<string, string>): Row[] {
	const taken = new Set(names.values());
	return rows.map((r) => ({
		...r,
		tiles: r.tiles
			.filter((t) => names.has(t.name) || !taken.has(t.name))
			.map((t) => ({ ...t, name: names.get(t.name) ?? t.name }))
	}));
}

/** The layouts that a window keeps for the projects of another computer, by folder. */
export type Kept = Readonly<Record<string, Row[]>>;

/**
 * Keeps the layout that a project is first shown with, so that the tiles of this window do not move when the other
 * computer is arranged again. Undefined if there is nothing new to keep.
 */
export function keep(kept: Kept, folder: string, shown: readonly Row[]): Kept | undefined {
	if (kept[folder] || !shown.length) return;
	return { ...kept, [folder]: copy(shown) };
}

/**
 * Takes what is kept for a project along when the other computer renames terminals or changes its folder. Undefined
 * if nothing changes.
 */
export function carry(kept: Kept, from: string, to: string, names: ReadonlyMap<string, string>): Kept | undefined {
	const rows = kept[from];
	if (!rows || (from === to && !names.size)) return;
	const { [from]: _, ...others } = kept;
	return { ...others, [to]: rename(rows, names) };
}

/** Swaps two terminals without changing the sizes of their places. */
export function swap(rows: readonly Row[], a: string, b: string): Row[] {
	const out = copy(rows);
	const from = find(out, a);
	const to = find(out, b);
	if (from.row < 0 || to.row < 0) return out;
	out[from.row].tiles[from.column].name = b;
	out[to.row].tiles[to.column].name = a;
	return out;
}

/** Moves a terminal to a side of another one. If that row is already full, the two swap places. */
export function move(rows: readonly Row[], name: string, target: string, side: Side): Row[] {
	if (name === target) return copy(rows);
	const out = copy(rows);
	const from = find(out, name);
	if (from.row < 0 || find(out, target).row < 0) return out;
	const [tile] = out[from.row].tiles.splice(from.column, 1);
	const to = find(out, target);
	if (side === 'top' || side === 'bottom') {
		out.splice(to.row + (side === 'bottom' ? 1 : 0), 0, { height: 0, tiles: [{ ...tile, width: 100 }] });
	} else if (out[to.row].tiles.length < COLUMNS) {
		// Within the same row the width is kept; coming from another row, the space is shared evenly.
		if (from.row !== to.row) tile.width = 0;
		out[to.row].tiles.splice(to.column + (side === 'right' ? 1 : 0), 0, tile);
	} else {
		return swap(rows, name, target);
	}
	return tidy(out);
}

/** The terminal before (-1) or after (1) name in reading order. */
export function neighbour(rows: readonly Row[], name: string, step: -1 | 1): string | undefined {
	const names = rows.flatMap((r) => r.tiles.map((t) => t.name));
	return names[names.indexOf(name) + step];
}
