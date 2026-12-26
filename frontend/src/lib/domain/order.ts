export interface Item {
	id: string;
	pinned: boolean;
}

/** Where a project goes: before another one of its group, or to the end of the group if before is empty. */
export interface Place {
	before: string;
	pinned: boolean;
}

/** Moves a project, by the same rules as the app. */
export function place<T extends Item>(list: readonly T[], id: string, to: Place): T[] {
	const item = list.find((p) => p.id === id);
	if (!item) return [...list];
	const rest = list.filter((p) => p !== item);
	let at = rest.findIndex((p) => p.id === to.before && p.pinned === to.pinned);
	if (at < 0 && to.pinned) at = rest.findIndex((p) => !p.pinned);
	if (at < 0) at = rest.length;
	return rest.toSpliced(at, 0, { ...item, pinned: to.pinned });
}

/** The place next to another project, in its group. Undefined if nothing would change. */
export function drop(list: readonly Item[], id: string, over: string, after: boolean): Place | undefined {
	const item = list.find((p) => p.id === id);
	const target = list.find((p) => p.id === over);
	if (!item || !target || item === target) return;
	const group = list.filter((p) => p.pinned === target.pinned && p !== item);
	const to = { before: group[group.indexOf(target) + (after ? 1 : 0)]?.id ?? '', pinned: target.pinned };
	if (item.pinned === to.pinned && place(list, id, to).every((p, i) => p.id === list[i].id)) return;
	return to;
}

/** The place one step up (-1) or down (1) in the same group. Undefined at the end of the group. */
export function step(list: readonly Item[], id: string, by: -1 | 1): Place | undefined {
	const item = list.find((p) => p.id === id);
	const group = list.filter((p) => p.pinned === item?.pinned);
	const other = group[group.findIndex((p) => p === item) + by];
	return item && other && drop(list, id, other.id, by > 0);
}

/** The place of a project that gets pinned (last of the pinned ones) or unpinned (first of the others). */
export function togglePin(list: readonly Item[], id: string): Place | undefined {
	const item = list.find((p) => p.id === id);
	if (!item) return;
	return item.pinned ? { before: list.find((p) => !p.pinned)?.id ?? '', pinned: false } : { before: '', pinned: true };
}

/** The row at a height, or else the nearest one, and whether the height is in its lower half. */
export function hit(rows: readonly { id: string; top: number; bottom: number }[], y: number) {
	const row = rows.find((r) => y < r.bottom) ?? rows.at(-1);
	return row && { over: row.id, after: y >= (row.top + row.bottom) / 2 };
}
