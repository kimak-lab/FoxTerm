import { PointerActivationConstraints, PointerSensor } from '@dnd-kit/dom';

/** Distance in pixels before a press counts as a drag, so that a plain click stays a click. */
const DRAG_START = 5;

/**
 * Drags with the pointer only, except for the presses that ignored says. The sensor for the keyboard is left out,
 * because what can be dragged has keys of its own.
 */
export const pointerSensors = (ignored: (e: PointerEvent) => boolean) => [
	PointerSensor.configure({
		activationConstraints: [new PointerActivationConstraints.Distance({ value: DRAG_START })],
		preventActivation: ignored
	})
];

/** What the events of a drag tell: what is dragged, and where the pointer is. */
export interface DragOperation {
	source: { id: string | number } | null;
	position: { current: { x: number; y: number } };
}

type At = DragOperation['position']['current'];

const at = ({ source }: DragOperation, current: At): DragOperation => ({ source, position: { current } });

/** Where a drag moved to. While the library tells about a move, its own position is still the one before it. */
export const movedTo = ({ operation, to }: { operation: DragOperation; to?: At }): DragOperation => (to ? at(operation, to) : operation);

/**
 * What a drag ended with. The library passes on where the pointer is once a frame, so its position can be an older
 * one than where the user let go.
 */
export const droppedAt = ({ operation, nativeEvent: e }: { operation: DragOperation; nativeEvent?: Event }): DragOperation =>
	e instanceof PointerEvent ? at(operation, { x: e.clientX, y: e.clientY }) : operation;
