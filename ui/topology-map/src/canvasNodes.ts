import { type NodeHandle, Position } from '@xyflow/react';
import { IN_FOCUS_CLASS } from './labelPlacement.js';
import { NODE_HEIGHT, NODE_WIDTH } from './layout.js';
import type { TopologyCanvasNode } from './types.js';

// React Flow mounts every node it has not measured, whatever the culling says,
// and holds fitView until they are all measured. A DeviceNode's box is fixed
// (NODE_WIDTH x NODE_HEIGHT, two 8 px handles centred on its left and right
// edges), so saying so up front lets the first paint of a 543-device pack
// mount only the nodes in view. Mounting a node measures it for real.
const NODE_SIZE = { width: NODE_WIDTH, height: NODE_HEIGHT };
const HANDLE_SIZE = 8;
const handle = (type: 'source' | 'target', position: Position, x: number): NodeHandle => ({
  type,
  position,
  x,
  y: (NODE_HEIGHT - HANDLE_SIZE) / 2,
  width: HANDLE_SIZE,
  height: HANDLE_SIZE,
});
const NODE_HANDLES: NodeHandle[] = [
  handle('target', Position.Left, -HANDLE_SIZE / 2),
  handle('source', Position.Right, NODE_WIDTH - HANDLE_SIZE / 2),
];

interface Placement {
  /** The nodes on the canvas now, as React Flow last reported them. */
  current: TopologyCanvasNode[];
  /** The focused node's neighbourhood; null when nothing is focused. */
  adjacent: ReadonlySet<string> | null;
  /** Positions the operator dragged to, saved across reloads. */
  saved: Record<string, { x: number; y: number }>;
  /** True when `laidOut` is the layout `current` was built from. */
  sameLayout: boolean;
}

/**
 * The canvas nodes for a layout. Position, selection and measured size carry
 * over from the node already on the canvas: keyboard moves act on the
 * selection, and React Flow hides a node with no size, blanking the canvas and
 * dropping focus. Over the same layout, a node whose focus did not change is
 * handed back as the same object, so a focus click re-renders the
 * neighbourhood rather than the pack.
 */
export function placeNodes(
  laidOut: TopologyCanvasNode[],
  { current, adjacent, saved, sameLayout }: Placement,
): TopologyCanvasNode[] {
  const currentByName = new Map(current.map((node) => [node.id, node]));
  return laidOut.map((node) => {
    const existing = currentByName.get(node.id);
    const className = adjacent?.has(node.id) ? IN_FOCUS_CLASS : undefined;
    if (sameLayout && existing && existing.className === className) {
      return existing;
    }
    return {
      ...node,
      position: existing?.position ?? saved[node.id] ?? node.position,
      selected: existing?.selected,
      measured: existing?.measured ?? NODE_SIZE,
      handles: NODE_HANDLES,
      className,
      // DeviceNode's button is the named tab stop. The wrapper leaves the tab
      // order but stays focusable, so its select-and-move key handler still
      // hears keys bubbling up from the button.
      domAttributes: { tabIndex: -1 },
    };
  });
}
