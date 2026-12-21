import { describe, expect, it } from 'vitest';
import { layoutNodes, NODE_WIDTH } from '../src/layout.js';
import type { TopologyLink, TopologyNode } from '../src/model.js';
import {
  NAME_MAX_WIDTH_PX,
  nameWidthPx,
  nameZoom,
  SYMBOL_SIZE,
  visibleNames,
} from '../src/names.js';
import type { DeviceNode, GroupNode, TopologyCanvasNode } from '../src/types.js';

const device = (id: string, x: number, y: number, rank?: number): DeviceNode => ({
  id,
  type: 'device',
  position: { x, y },
  data: {
    label: id,
    type: 'switch',
    ips: [],
    protocols: [],
    ...(rank === undefined ? {} : { rank }),
  },
});

const group = (id: string, x: number, y: number, rank: number): GroupNode => ({
  id,
  type: 'deviceGroup',
  position: { x, y },
  data: { rank, type: 'host', parent: id, members: ['a', 'b', 'c'] },
});

const nameOf = (node: TopologyCanvasNode) =>
  node.type === 'deviceGroup' ? '3 clients' : node.data.label;

describe('visibleNames', () => {
  it('shows every name when they are far apart', () => {
    const nodes = [
      device('core', 0, 0, 0),
      device('dist-1', 0, 400, 1),
      device('dist-2', 600, 400, 1),
    ];
    expect(visibleNames(nodes, 1, nameOf)).toEqual(new Set(['core', 'dist-1', 'dist-2']));
  });

  it('gives a contested spot to the core name, then to the group', () => {
    // Three nodes in one row, close enough at this zoom that only one name of
    // any two neighbours fits.
    const nodes = [
      device('access-sw', 120, 0, 2),
      group('clients', 240, 0, 3),
      device('core-rtr', 0, 0, 0),
    ];
    const shown = visibleNames(nodes, 0.5, nameOf);
    expect(shown.has('core-rtr')).toBe(true);
    expect(shown.has('clients')).toBe(true);
    expect(shown.has('access-sw')).toBe(false);
  });

  it('gives a contested spot to the core over a device with no rank', () => {
    // The layout leaves a device with no link unranked; even first in reading
    // order, it gives way to the core router.
    const client = device('scanner-01', 0, 0);
    const core = device('core-rtr', 120, 0, 0);
    expect(visibleNames([client, core], 0.5, nameOf)).toEqual(new Set(['core-rtr']));
  });

  // The warehouse pack: dozens of wireless clients with no link took the space
  // WAN-R1's name needed while they sat in rank 0 beside it.
  it('shows the core name at the zoom that frames a graph with an unlinked block', () => {
    const pairs = [
      ['WAN-R1', 'dist-1'],
      ['WAN-R1', 'dist-2'],
      ['dist-1', 'acc-1'],
      ['dist-1', 'acc-2'],
      ['dist-2', 'acc-3'],
      ['dist-2', 'acc-4'],
    ] as const;
    const linked = [...new Set(pairs.flat())];
    const clients = Array.from({ length: 60 }, (_, i) => `handheld-${i + 1}`);
    const nodes = layoutNodes(
      [...linked, ...clients].map((name) => ({ name }) as TopologyNode),
      pairs.map(([source, target]) => ({ source, target }) as TopologyLink),
    );
    const xs = nodes.map((node) => node.position.x);
    const ys = nodes.map((node) => node.position.y);
    const width = Math.max(...xs) + NODE_WIDTH - Math.min(...xs);
    const height = Math.max(...ys) + SYMBOL_SIZE - Math.min(...ys);
    const zoom = Math.min(982 / width, 688 / height);

    expect(visibleNames(nodes, zoom, (node) => node.id).has('WAN-R1')).toBe(true);
  });

  it('hides a name that would land on the symbol below it', () => {
    // The second node sits just under the first: the name hangs into its symbol.
    const nodes = [device('upper', 0, 0, 1), device('lower', 0, SYMBOL_SIZE + 4, 2)];
    const shown = visibleNames(nodes, 0.25, nameOf);
    expect(shown.has('upper')).toBe(false);
    expect(shown.has('lower')).toBe(true);
  });

  it('does not depend on the order nodes arrive in', () => {
    const nodes = Array.from({ length: 30 }, (_, i) =>
      device(`sw-${i}`, (i % 6) * 150, Math.floor(i / 6) * 90, i % 3),
    );
    const forward = visibleNames(nodes, 0.3, nameOf);
    expect(visibleNames([...nodes].reverse(), 0.3, nameOf)).toEqual(forward);
    expect(forward.size).toBeGreaterThan(0);
    expect(forward.size).toBeLessThan(nodes.length);
  });

  it('never shows two names that overlap, and shows more as the zoom grows', () => {
    const nodes = Array.from({ length: 60 }, (_, i) =>
      device(`access-switch-${i}`, (i % 10) * (NODE_WIDTH + 40), Math.floor(i / 10) * 110, 2),
    );
    let previous = 0;
    for (const zoom of [0.1, 0.2, 0.4, 0.8, 1.6]) {
      const shown = nodes.filter((node) => visibleNames(nodes, zoom, nameOf).has(node.id));
      const boxes = shown.map((node) => {
        const centre = (node.position.x + NODE_WIDTH / 2) * zoom;
        const half = nameWidthPx(node.data.label) / 2;
        const top = (node.position.y + SYMBOL_SIZE) * zoom;
        return { x0: centre - half, x1: centre + half, y0: top, y1: top + 14 };
      });
      for (const [i, a] of boxes.entries()) {
        for (const b of boxes.slice(i + 1)) {
          expect(a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1).toBe(false);
        }
      }
      expect(shown.length).toBeGreaterThanOrEqual(previous);
      previous = shown.length;
    }
    expect(previous).toBe(nodes.length);
  });

  it('claims no space for a node with no text', () => {
    const nodes = [device('a', 0, 0, 1), device('b', 40, 0, 1)];
    expect(visibleNames(nodes, 1, (node) => (node.id === 'a' ? '' : node.id))).toEqual(
      new Set(['b']),
    );
  });
});

describe('nameWidthPx', () => {
  it('caps a long name at the widest a name is drawn', () => {
    expect(nameWidthPx('x'.repeat(200))).toBe(NAME_MAX_WIDTH_PX);
    expect(nameWidthPx('sw1')).toBeLessThan(NAME_MAX_WIDTH_PX);
  });
});

describe('nameZoom', () => {
  it('rounds down to a step and is stable on a step', () => {
    for (const zoom of [0.1, 0.17, 0.33, 1, 1.9]) {
      const step = nameZoom(zoom);
      expect(step).toBeLessThanOrEqual(zoom);
      expect(step).toBeGreaterThan(zoom / 2 ** (1 / 8) - 1e-9);
      expect(nameZoom(step)).toBeCloseTo(step, 12);
    }
  });
});
