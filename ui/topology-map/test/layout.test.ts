/**
 * Tests for topology layout, link parsing and edge styling.
 *
 * These assert produced values — positions, colours, widths, marker sets —
 * rather than counts. The heatmap defects in the sibling product were all
 * cases where the count was right and every value was wrong.
 */

import { describe, expect, it } from 'vitest';
import {
  createEdges,
  getEdgeColor,
  getLinkSpeed,
  getLinkType,
  getVlan,
  layoutNodes,
  NODE_HEIGHT,
  NODE_WIDTH,
  UTILIZATION_CRITICAL_COLOR,
  UTILIZATION_HIGH_COLOR,
} from '../src/layout.js';
import type { TopologyLink, TopologyNode } from '../src/model.js';
import { deriveTiers } from '../src/tiers.js';
import { required } from './required.js';

const device = (name: string): TopologyNode => ({ name }) as TopologyNode;

/** Unwraps the single edge createEdges() produced, so assertions stay direct. */
function onlyEdge(links: TopologyLink[]) {
  const [edge] = createEdges(links);
  if (!edge?.data || !edge.style) throw new Error('createEdges produced no edge');
  return { ...edge, data: edge.data, style: edge.style };
}

const link = (over: Partial<TopologyLink> = {}): TopologyLink =>
  ({ source: 'a', target: 'b', ...over }) as TopologyLink;

describe('getLinkSpeed', () => {
  it('returns nothing for an absent or unparseable label', () => {
    expect(getLinkSpeed()).toBeUndefined();
    expect(getLinkSpeed('')).toBeUndefined();
    expect(getLinkSpeed('uplink')).toBeUndefined();
  });

  it('defaults a bare number to megabits', () => {
    expect(getLinkSpeed('100')).toBe('100');
  });

  it('scales G and T suffixes', () => {
    expect(getLinkSpeed('1G')).toBe('1000');
    expect(getLinkSpeed('10G')).toBe('10000');
    expect(getLinkSpeed('1T')).toBe('1000000');
  });

  it('accepts a lowercase suffix', () => {
    expect(getLinkSpeed('1g')).toBe('1000');
  });

  it('reads the first number out of a longer label', () => {
    expect(getLinkSpeed('trunk 10G uplink')).toBe('10000');
  });

  it('prefers the speed token over a VLAN id earlier in the label', () => {
    // A label that names the VLAN first used to yield the VLAN as the speed,
    // because the match was unanchored: 'vlan 10 1G' parsed as 10 Mbps. Only
    // reachable on API responses that omit the typed speed field.
    expect(getLinkSpeed('vlan 10 1G')).toBe('1000');
    expect(getLinkSpeed('vlan 200 10G uplink')).toBe('10000');
  });

  it('skips a VLAN id when no number in the label carries a unit', () => {
    expect(getLinkSpeed('vlan 10 100')).toBe('100');
  });
});

describe('getLinkType', () => {
  it('returns nothing without a label', () => {
    expect(getLinkType()).toBeUndefined();
    expect(getLinkType('')).toBeUndefined();
  });

  it('detects trunk and lag case-insensitively', () => {
    expect(getLinkType('Trunk')).toBe('trunk');
    expect(getLinkType('LAG 1')).toBe('lag');
    expect(getLinkType('Po1')).toBe('lag');
  });

  it('returns nothing for a plain access link', () => {
    expect(getLinkType('access')).toBeUndefined();
  });

  it('prefers trunk when a label mentions both', () => {
    expect(getLinkType('trunk po1')).toBe('trunk');
  });
});

describe('getVlan', () => {
  it('returns nothing when there is no vlan in the label', () => {
    expect(getVlan()).toBeUndefined();
    expect(getVlan('trunk')).toBeUndefined();
  });

  it('parses vlan with and without a space, any case', () => {
    expect(getVlan('vlan10')).toBe(10);
    expect(getVlan('VLAN 20')).toBe(20);
    expect(getVlan('trunk vlan 300 uplink')).toBe(300);
  });
});

describe('getEdgeColor', () => {
  it('uses the trunk colour for both trunk and lag', () => {
    expect(getEdgeColor({ linkType: 'trunk' })).toBe(getEdgeColor({ linkType: 'lag' }));
  });

  it('falls back to the muted border for an unknown speed', () => {
    expect(getEdgeColor({ speed: '999999' })).toBe('var(--color-border-muted)');
  });

  it('falls back when there is no speed at all', () => {
    expect(getEdgeColor({})).toBe('var(--color-border-muted)');
  });
});

describe('layoutNodes', () => {
  it('returns nothing for no devices', () => {
    expect(layoutNodes([], [])).toEqual([]);
  });

  it('falls back to the grid when there are no links', () => {
    const nodes = layoutNodes([device('a'), device('b')], []);

    expect(nodes.map((n) => n.id)).toEqual(['a', 'b']);
    // Two devices give a 2-wide grid, so both sit on the same row.
    expect(nodes[0]?.position.y).toBe(nodes[1]?.position.y);
    expect(nodes[1]?.position.x).toBeGreaterThan(nodes[0]?.position.x ?? 0);
  });

  it('wraps the grid at ceil(sqrt(n)) columns', () => {
    const nodes = layoutNodes([device('a'), device('b'), device('c'), device('d')], []);

    // 4 devices -> 2 columns, so the third device starts a new row.
    expect(nodes[2]?.position.y).toBeGreaterThan(nodes[0]?.position.y ?? 0);
    expect(nodes[2]?.position.x).toBe(nodes[0]?.position.x);
  });

  it('uses the grid when explicitly asked, even with links present', () => {
    const links = [link()];
    const grid = layoutNodes([device('a'), device('b')], links, 'grid');
    const noLinks = layoutNodes([device('a'), device('b')], []);

    expect(grid.map((n) => n.position)).toEqual(noLinks.map((n) => n.position));
  });

  it('places linked devices hierarchically rather than on a grid row', () => {
    const nodes = layoutNodes([device('a'), device('b')], [link()], 'hierarchical');

    expect(nodes).toHaveLength(2);
    // A directed a->b link ranks b below a.
    const a = nodes.find((n) => n.id === 'a');
    const b = nodes.find((n) => n.id === 'b');
    expect(b?.position.y).toBeGreaterThan(a?.position.y ?? 0);
  });
});

describe('layoutNodes with devices that have no link', () => {
  // core links two switches; sw-1 carries three leaves packed beneath it, so
  // the lowest thing in the graph is a leaf block, not a ranked row.
  const linked = ['core', 'sw-1', 'sw-2', 'ap-1', 'ap-2', 'ap-3'].map((name) => device(name));
  const links = [
    link({ source: 'core', target: 'sw-1' }),
    link({ source: 'core', target: 'sw-2' }),
    link({ source: 'sw-1', target: 'ap-1' }),
    link({ source: 'sw-1', target: 'ap-2' }),
    link({ source: 'sw-1', target: 'ap-3' }),
    // A link to a device that is not in the set does not link client-1.
    link({ source: 'client-1', target: 'gone' }),
  ];
  const clients = Array.from({ length: 12 }, (_, i) => device(`client-${i + 1}`));
  const nodes = layoutNodes([...linked, ...clients], links, 'hierarchical');
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const isClient = (id: string): boolean => id.startsWith('client-');
  const graph = nodes.filter((n) => !isClient(n.id));
  const block = nodes.filter((n) => isClient(n.id));

  it('lays them out below the whole graph, leaf blocks included', () => {
    const lowest = Math.max(...graph.map((n) => n.position.y + NODE_HEIGHT));
    for (const client of block) {
      expect(client.position.y).toBeGreaterThan(lowest);
    }
  });

  it('keeps the core at the top', () => {
    const core = required(byId.get('core'), 'core');
    expect(core.data.rank).toBe(0);
    expect(Math.min(...nodes.map((n) => n.position.y))).toBe(core.position.y);
  });

  it('gives them no rank, so they sit in no tier', () => {
    expect(block.map((n) => n.data.rank)).toEqual(block.map(() => undefined));
    expect(graph.every((n) => typeof n.data.rank === 'number')).toBe(true);
  });

  it('packs the block without overlap, centred under the graph', () => {
    const boxes = block.map((n) => n.position);
    for (const [i, a] of boxes.entries()) {
      for (const b of boxes.slice(i + 1)) {
        const apart = Math.abs(a.x - b.x) >= NODE_WIDTH || Math.abs(a.y - b.y) >= NODE_HEIGHT;
        expect(apart).toBe(true);
      }
    }
    const centre = (list: typeof nodes): number => {
      const xs = list.map((n) => n.position.x);
      return (Math.min(...xs) + Math.max(...xs) + NODE_WIDTH) / 2;
    };
    expect(centre(block)).toBeCloseTo(centre(graph), 0);
  });

  // Capped at a small graph's width, sixty clients became a tower two columns
  // wide; the block is square when that is wider than the graph.
  it('lays a large block out square rather than as a tower', () => {
    const many = Array.from({ length: 60 }, (_, i) => device(`client-${i + 1}`));
    const laid = layoutNodes([device('a'), device('b'), ...many], [link()], 'hierarchical');
    const clientRows = new Set(laid.filter((n) => isClient(n.id)).map((n) => n.position.y));
    const clientColumns = new Set(laid.filter((n) => isClient(n.id)).map((n) => n.position.x));
    expect(clientColumns.size).toBe(8);
    expect(clientRows.size).toBe(8);
  });

  it('leaves the tier bands as they are without the block', () => {
    const bands = deriveTiers(nodes);
    const without = deriveTiers(layoutNodes(linked, links, 'hierarchical'));
    expect(bands).toEqual(without);
    expect(bands.map((band) => band.label)).toEqual(['Core', 'Distribution', 'Access']);
  });

  it('does not move the linked devices', () => {
    const alone = layoutNodes(linked, links, 'hierarchical');
    expect(alone.map((n) => [n.id, n.position, n.data.rank])).toEqual(
      graph.map((n) => [n.id, n.position, n.data.rank]),
    );
  });
});

describe('createEdges', () => {
  it('prefers the daemon-supplied fields over label parsing', () => {
    const edge = onlyEdge([
      link({ label: 'vlan 10 1G access', speed: '40000', linkType: 'trunk', vlans: [99] }),
    ]);

    expect(edge.data.speed).toBe('40000');
    expect(edge.data.linkType).toBe('trunk');
    expect(edge.data.vlan).toBe(99);
  });

  it('falls back to parsing the label when the structured fields are absent', () => {
    const edge = onlyEdge([link({ label: 'trunk 1G' })]);

    expect(edge.data.speed).toBe('1000');
    expect(edge.data.linkType).toBe('trunk');
  });

  it('falls back to the label when vlans is present but empty', () => {
    const edge = onlyEdge([link({ label: 'vlan 7', vlans: [] })]);

    expect(edge.data.vlan).toBe(7);
  });

  it('gives trunk and lag links arrows at both ends and animates them', () => {
    const trunk = onlyEdge([link({ linkType: 'trunk' })]);
    const access = onlyEdge([link({ linkType: undefined, label: 'access' })]);

    expect(trunk.animated).toBe(true);
    expect(trunk.markerStart).toBeDefined();
    expect(trunk.style.strokeWidth).toBe(3);

    expect(access.animated).toBe(false);
    expect(access.markerStart).toBeUndefined();
    expect(access.style.strokeWidth).toBe(2);
  });

  it('builds a unique id per link, including parallel links', () => {
    const edges = createEdges([link(), link()]);

    expect(edges[0]?.id).toBe('e-a-b-0');
    expect(edges[1]?.id).toBe('e-a-b-1');
  });

  it('carries the per-side interface and vlan hydration through to the edge data', () => {
    const edge = onlyEdge([
      link({
        sourceInterface: 'Gi0/1',
        targetInterface: 'Gi0/2',
        vlans: [10, 20],
        discovered: true,
        utilizationPercent: 30,
      }),
    ]);

    expect(edge.data.sourceInterface).toBe('Gi0/1');
    expect(edge.data.targetInterface).toBe('Gi0/2');
    expect(edge.data.vlans).toEqual([10, 20]);
    expect(edge.data.discovered).toBe(true);
  });
});

describe('utilisation styling', () => {
  /** Reads the rendered stroke/width for a given utilisation. */
  function styleFor(utilizationPercent: number | undefined) {
    const edge = onlyEdge([link({ label: 'access', utilizationPercent })]);
    return { stroke: edge.style.stroke, width: edge.style.strokeWidth };
  }

  it('leaves an unknown or idle link at the base width and colour', () => {
    expect(styleFor(undefined).width).toBe(2);
    expect(styleFor(0).width).toBe(2);
    expect(styleFor(undefined).stroke).toBe('var(--color-border-muted)');
  });

  it('keeps the base width below 25 percent', () => {
    expect(styleFor(24).width).toBe(2);
  });

  it('thickens to 3 px from 25 percent without recolouring', () => {
    expect(styleFor(25).width).toBe(3);
    expect(styleFor(59).width).toBe(3);
    expect(styleFor(59).stroke).toBe('var(--color-border-muted)');
  });

  it('turns amber at 60 percent', () => {
    expect(styleFor(60).stroke).toBe(UTILIZATION_HIGH_COLOR);
    expect(styleFor(60).width).toBe(4);
    expect(styleFor(84).stroke).toBe(UTILIZATION_HIGH_COLOR);
  });

  it('turns red at 85 percent', () => {
    expect(styleFor(85).stroke).toBe(UTILIZATION_CRITICAL_COLOR);
    expect(styleFor(85).width).toBe(5);
    expect(styleFor(100).stroke).toBe(UTILIZATION_CRITICAL_COLOR);
  });

  it('never narrows a trunk below its 3 px base', () => {
    // A lightly loaded trunk must not render thinner than an idle one.
    const edge = onlyEdge([link({ linkType: 'trunk', utilizationPercent: 10 })]);
    expect(edge.style.strokeWidth).toBe(3);
  });
});

describe('createEdges — interface label crowding', () => {
  // Every edge used to place its interface labels at a fixed fraction of its
  // own length, so the edges touching one device put their labels at the same
  // radius around it and overlapped. Measured on a graph with three switches
  // fanning out to eleven devices: 8 overlapping label pairs before, 0 after.
  const links: TopologyLink[] = [
    { source: 'core-sw-01', target: 'dist-sw-01', label: 'a' },
    { source: 'dist-sw-01', target: 'ap-01', label: 'b' },
    { source: 'dist-sw-01', target: 'ap-02', label: 'c' },
    { source: 'dist-sw-01', target: 'ap-03', label: 'd' },
  ];

  it('gives the edges leaving one device a distinct row each', () => {
    const edges = createEdges(links);
    const rows = edges.slice(1).map((edge) => edge.data?.sourceSiblingIndex);

    expect(rows).toEqual([1, 2, 3]);
    expect(new Set(rows).size).toBe(rows.length);
  });

  // The label of an edge arriving at a device sits in the same place as the
  // label of an edge leaving it, so the two ends share one sequence. Counting
  // them separately put an arriving label on top of a departing one.
  it('counts arriving and departing edges against the same device', () => {
    const edges = createEdges(links);

    expect(edges[0]?.data?.targetSiblingIndex).toBe(0);
    expect(edges[1]?.data?.sourceSiblingIndex).toBe(1);
  });

  it('starts a fresh sequence at each device', () => {
    const edges = createEdges(links);

    expect(edges[1]?.data?.targetSiblingIndex).toBe(0);
    expect(edges[2]?.data?.targetSiblingIndex).toBe(0);
  });
});

describe('layoutNodes — packing leaves under their device', () => {
  const star = (leaves: number): { devices: TopologyNode[]; links: TopologyLink[] } => ({
    devices: [
      { name: 'sw-01', type: 'switch', ips: [], protocols: [] },
      ...Array.from({ length: leaves }, (_, i) => ({
        name: `ap-${i}`,
        type: 'access-point',
        ips: [],
        protocols: [],
      })),
    ],
    links: Array.from({ length: leaves }, (_, i) => ({
      source: 'sw-01',
      target: `ap-${i}`,
      label: 'Gi1/0/1',
    })),
  });

  // Sixteen access points ranked side by side are sixteen node-widths of
  // canvas; the hospital pack put 56 of them on one rank and came out eight
  // times wider than it was tall (#2106).
  it('keeps a device and its leaves in a block rather than a row', () => {
    const { devices, links } = star(16);
    const nodes = layoutNodes(devices, links, 'hierarchical');
    const xs = nodes.map((node) => node.position.x);
    const spread = Math.max(...xs) - Math.min(...xs);

    expect(spread).toBeLessThan(16 * 112);
  });

  it('puts the leaves below the device they hang off', () => {
    const { devices, links } = star(4);
    const nodes = layoutNodes(devices, links, 'hierarchical');
    const parent = nodes.find((node) => node.id === 'sw-01');
    expect(parent).toBeDefined();

    for (const leaf of nodes.filter((node) => node.id !== 'sw-01')) {
      expect(leaf.position.y).toBeGreaterThan(parent?.position.y ?? 0);
    }
  });

  // A device with no links has no parent to sit under, and one of a linked
  // pair is not a leaf of the other — packing either would be arbitrary.
  it('leaves an unlinked device to the ranking', () => {
    const nodes = layoutNodes(
      [
        { name: 'sw-01', type: 'switch', ips: [], protocols: [] },
        { name: 'orphan', type: 'server', ips: [], protocols: [] },
        { name: 'ap-0', type: 'access-point', ips: [], protocols: [] },
      ],
      [{ source: 'sw-01', target: 'ap-0', label: 'Gi1/0/1' }],
      'hierarchical',
    );

    expect(nodes).toHaveLength(3);
    expect(nodes.every((node) => Number.isFinite(node.position.x))).toBe(true);
  });

  it('does not pack either half of a linked pair', () => {
    const nodes = layoutNodes(
      [
        { name: 'a', type: 'switch', ips: [], protocols: [] },
        { name: 'b', type: 'switch', ips: [], protocols: [] },
      ],
      [{ source: 'a', target: 'b', label: 'Gi1/0/1' }],
      'hierarchical',
    );
    const [first, second] = nodes;

    expect(first?.position.y).not.toBe(second?.position.y);
  });
});

describe('layoutNodes — a chain of switches', () => {
  // An industrial ring: eight switches daisy-chained in a loop, joined to the
  // rest of the network at ring-01 and ring-05 only, each carrying three
  // endpoints. Dagre ranks every hop one level deeper, so the two halves of
  // the ring hung down as columns, and the manufacturing pack came out nine
  // times taller than it was wide (#2106).
  const ring = Array.from({ length: 8 }, (_, i) => `ring-0${i + 1}`);
  const devices: TopologyNode[] = [
    { name: 'core', type: 'layer3-switch', ips: [], protocols: [] },
    { name: 'dist-a', type: 'switch', ips: [], protocols: [] },
    { name: 'dist-b', type: 'switch', ips: [], protocols: [] },
    ...ring.flatMap((name) => [
      { name, type: 'switch', ips: [], protocols: [] },
      ...[0, 1, 2].map((i) => ({ name: `${name}-plc-${i}`, type: 'iot', ips: [], protocols: [] })),
    ]),
  ];
  const links: TopologyLink[] = [
    { source: 'core', target: 'dist-a', label: '' },
    { source: 'core', target: 'dist-b', label: '' },
    { source: 'dist-a', target: 'ring-01', label: '' },
    { source: 'dist-b', target: 'ring-05', label: '' },
    ...ring.map((name, i) => ({
      source: name,
      target: ring[(i + 1) % ring.length] ?? '',
      label: '',
    })),
    ...ring.flatMap((name) =>
      [0, 1, 2].map((i) => ({ source: name, target: `${name}-plc-${i}`, label: '' })),
    ),
  ];
  const nodes = layoutNodes(devices, links, 'hierarchical');
  const rankOf = (name: string) => nodes.find((node) => node.id === name)?.data.rank;

  it('lays each pass-through run of the ring out on one rank', () => {
    for (const run of [
      ['ring-02', 'ring-03', 'ring-04'],
      ['ring-06', 'ring-07', 'ring-08'],
    ]) {
      expect(run.map(rankOf)).toEqual(run.map(() => rankOf(run[0] ?? '')));
    }
  });

  it('keeps a run in chain order, so each hop is between neighbours', () => {
    const at = (name: string) => nodes.find((node) => node.id === name)?.position;
    const xs = ['ring-02', 'ring-03', 'ring-04'].map((name) => at(name)?.x ?? Number.NaN);
    const ascending = xs.every((x, i) => i === 0 || x > (xs[i - 1] ?? Number.NaN));
    const descending = xs.every((x, i) => i === 0 || x < (xs[i - 1] ?? Number.NaN));

    expect(ascending || descending).toBe(true);
  });
});
