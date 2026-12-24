import type { Row as SavedRow, Tile } from '../../bindings/ai-cli-interactive/internal/session';

/** Satu baris grid, berisi satu atau dua terminal. Ukuran dalam persen. */
export interface Row extends SavedRow {
	tiles: Tile[];
}

export type Side = 'left' | 'right' | 'top' | 'bottom';

export const COLUMNS = 2;

const copy = (rows: readonly Row[]): Row[] => rows.map((r) => ({ ...r, tiles: r.tiles.map((t) => ({ ...t })) }));

/** Menjadikan jumlah ukuran 100. Ukuran 0 berarti rata-rata ukuran lainnya. */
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

/** Menyesuaikan susunan tersimpan dengan terminal yang ada. Terminal baru mengisi tempat kosong di akhir. */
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

/** Menukar tempat dua terminal tanpa mengubah ukuran tempatnya. */
export function swap(rows: readonly Row[], a: string, b: string): Row[] {
	const out = copy(rows);
	const from = find(out, a);
	const to = find(out, b);
	if (from.row < 0 || to.row < 0) return out;
	out[from.row].tiles[from.column].name = b;
	out[to.row].tiles[to.column].name = a;
	return out;
}

/** Memindahkan terminal ke sisi terminal lain. Bila barisnya sudah penuh, keduanya bertukar tempat. */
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
		// Di baris yang sama lebarnya dipertahankan; dari baris lain ruangnya dibagi rata.
		if (from.row !== to.row) tile.width = 0;
		out[to.row].tiles.splice(to.column + (side === 'right' ? 1 : 0), 0, tile);
	} else {
		return swap(rows, name, target);
	}
	return tidy(out);
}

/** Terminal sebelum (-1) atau sesudah (1) name menurut urutan baca. */
export function neighbour(rows: readonly Row[], name: string, step: -1 | 1): string | undefined {
	const names = rows.flatMap((r) => r.tiles.map((t) => t.name));
	return names[names.indexOf(name) + step];
}
