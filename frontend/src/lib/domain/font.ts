interface Area {
	width: number;
	height: number;
}

/** The font sizes that a terminal with a size from elsewhere can have, in pixels, and the step between them. */
const MIN = 5;
const MAX = 72;
const STEP = 0.5;

/** The font size that fills space, for a terminal that is as large as drawn with the font size now. */
export function fontToFit(now: number, drawn: Area, space: Area): number {
	if (!(drawn.width > 0 && drawn.height > 0 && space.width > 0 && space.height > 0)) return now;
	const scale = Math.min(space.width / drawn.width, space.height / drawn.height);
	return Math.min(MAX, Math.max(MIN, Math.floor((now * scale) / STEP) * STEP));
}

/** The next font size to try if drawn is larger than space, or undefined if it fits or cannot get smaller. */
export function smallerFont(now: number, drawn: Area, space: Area): number | undefined {
	if ((drawn.width <= space.width && drawn.height <= space.height) || now <= MIN) return;
	return Math.max(MIN, now - STEP);
}
