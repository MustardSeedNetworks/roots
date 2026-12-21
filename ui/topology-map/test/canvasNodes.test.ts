import { describe, expect, it } from 'vitest';
import { placeNodes } from '../src/canvasNodes.js';
import { IN_FOCUS_CLASS } from '../src/labelPlacement.js';
import type { DeviceNode } from '../src/types.js';

const node = (id: string, x = 0): DeviceNode => ({
  id,
  type: 'device',
  position: { x, y: 0 },
  data: { label: id, type: 'switch' },
});
const laidOut = [node('a'), node('b', 200), node('c', 400)];
const fresh = { current: [], adjacent: null, saved: {}, sameLayout: false };

describe('placeNodes', () => {
  it('tells React Flow each node size and handles, so it need not mount them all to measure', () => {
    const [first] = placeNodes(laidOut, fresh);

    expect(first?.measured).toEqual({ width: 112, height: 72 });
    expect(first?.handles?.map((h) => h.type)).toEqual(['target', 'source']);
  });

  it('keeps a dragged position, then a saved one, over the fresh slot', () => {
    const [a] = placeNodes(laidOut, fresh);
    const dragged = { ...(a as DeviceNode), position: { x: 9, y: 9 } };

    const after = placeNodes(laidOut, {
      ...fresh,
      current: [dragged],
      saved: { b: { x: 7, y: 7 } },
    });

    expect(after.map((n) => n.position)).toEqual([
      { x: 9, y: 9 },
      { x: 7, y: 7 },
      { x: 400, y: 0 },
    ]);
  });

  it('hands back the nodes a focus change did not touch', () => {
    const before = placeNodes(laidOut, fresh);

    const after = placeNodes(laidOut, {
      ...fresh,
      current: before,
      adjacent: new Set(['a']),
      sameLayout: true,
    });

    expect(after[0]).not.toBe(before[0]);
    expect(after[0]?.className).toBe(IN_FOCUS_CLASS);
    expect(after[1]).toBe(before[1]);
    expect(after[2]).toBe(before[2]);
  });
});
