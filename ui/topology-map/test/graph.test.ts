import { describe, expect, it } from 'vitest';
import { buildLayout } from '../src/buildLayout.js';
import { filterGraph, mergeLinks, neighbourhood, sitesOf } from '../src/graph.js';
import type { TopologyLink, TopologyNeighbor, TopologyNode } from '../src/model.js';

const device = (name: string, site?: string, type = 'switch'): TopologyNode => ({
  name,
  type,
  ips: [],
  protocols: [],
  ...(site ? { site } : {}),
});
const link = (source: string, target: string, over: Partial<TopologyLink> = {}): TopologyLink => ({
  source,
  target,
  label: '',
  ...over,
});
const neighbor = (localDevice: string, remoteDevice: string): TopologyNeighbor => ({
  protocol: 'LLDP',
  localDevice,
  remoteDevice,
});
const noFilter = { hidden: new Set<string>(), types: new Set<string>(), search: '', site: null };

describe('mergeLinks', () => {
  it('adds a discovered link only for neighbour pairs the config does not declare', () => {
    const merged = mergeLinks(
      [link('a', 'b')],
      [neighbor('b', 'a'), neighbor('a', 'c'), neighbor('c', 'a')],
    );

    expect(merged.map((l) => [l.source, l.target, l.discovered])).toEqual([
      ['a', 'b', undefined],
      ['a', 'c', true],
    ]);
    expect(merged[1]?.label).toBe('LLDP discovery');
  });
});

describe('sites', () => {
  it('lists each site once, sorted, and ignores devices without one', () => {
    expect(
      sitesOf([device('a', 'EVT'), device('b', 'COS'), device('c', 'EVT'), device('d')]),
    ).toEqual(['COS', 'EVT']);
  });
});

describe('filterGraph', () => {
  const devices = [
    device('COS-CORE-01', 'COS', 'router'),
    device('COS-ACC-01', 'COS'),
    device('EVT-ACC-01', 'EVT'),
  ];
  const links = [link('COS-CORE-01', 'COS-ACC-01'), link('COS-ACC-01', 'EVT-ACC-01')];

  it('keeps one site and drops the links that leave it', () => {
    const shown = filterGraph(devices, links, { ...noFilter, site: 'COS' });

    expect(shown.nodes.map((d) => d.name)).toEqual(['COS-CORE-01', 'COS-ACC-01']);
    expect(shown.links).toEqual([links[0]]);
  });

  it('combines site, type, search and hidden devices', () => {
    expect(
      filterGraph(devices, links, { ...noFilter, types: new Set(['router']) }).nodes,
    ).toHaveLength(1);
    expect(filterGraph(devices, links, { ...noFilter, search: ' acc-01 ' }).nodes).toHaveLength(2);
    expect(
      filterGraph(devices, links, {
        ...noFilter,
        hidden: new Set(['EVT-ACC-01']),
        search: 'acc',
      }).nodes.map((d) => d.name),
    ).toEqual(['COS-ACC-01']);
  });
});

describe('neighbourhood', () => {
  it('is the node and its direct peers on either end of a link', () => {
    const peers = neighbourhood([link('a', 'b'), link('c', 'a'), link('c', 'd')], 'a');

    expect([...peers].sort((a, b) => a.localeCompare(b))).toEqual(['a', 'b', 'c']);
  });
});

describe('buildLayout', () => {
  it('lays out, creates and places every edge of the graph it is given', () => {
    const devices = [device('a'), device('b'), device('c')];
    const links = [link('a', 'b', { sourceInterface: 'Gi0/1' }), link('b', 'c')];

    const layout = buildLayout(devices, links, 'hierarchical', new Set());

    expect(layout.nodes.map((n) => n.id).sort((a, b) => a.localeCompare(b))).toEqual([
      'a',
      'b',
      'c',
    ]);
    expect(layout.edges).toHaveLength(2);
    expect(layout.placements.size).toBe(2);
    expect(layout.links).toBe(links);
  });

  // A core over two access switches, so the core is not itself a leaf.
  const hosts = ['h1', 'h2', 'h3'];
  const campus = (): { devices: TopologyNode[]; links: TopologyLink[] } => ({
    devices: [
      device('core', undefined, 'router'),
      device('access'),
      device('access-2'),
      ...hosts.map((name) => device(name, undefined, 'host')),
    ],
    links: [
      link('core', 'access'),
      link('core', 'access-2'),
      ...hosts.map((host) => link('access', host)),
    ],
  });

  it('lays a collapsed group out as a group node a rank below its parent, with one edge', () => {
    const { devices, links } = campus();

    const layout = buildLayout(devices, links, 'hierarchical', new Set());

    const group = layout.nodes.find((node) => node.type === 'deviceGroup');
    const parent = layout.nodes.find((node) => node.id === 'access');
    expect(parent?.data.rank).toBe(1);
    expect(group?.id).toBe('group:access');
    expect(group?.data).toEqual({ rank: 2, type: 'host', parent: 'access', members: hosts });
    expect(group?.position.y).toBeGreaterThan(parent?.position.y ?? Number.POSITIVE_INFINITY);
    expect(layout.nodes.map((node) => node.id)).not.toContain('h1');
    expect(layout.edges.map((edge) => [edge.source, edge.target])).toEqual([
      ['core', 'access'],
      ['core', 'access-2'],
      ['access', 'group:access'],
    ]);
    expect(layout.links).toHaveLength(layout.edges.length);
  });

  it('collapses under the grid layout too, which assigns no rank', () => {
    const { devices, links } = campus();

    const group = buildLayout(devices, links, 'grid', new Set()).nodes.find(
      (node) => node.type === 'deviceGroup',
    );

    expect(group?.data).toEqual({ type: 'host', parent: 'access', members: hosts });
  });

  it('draws an expanded group member by member', () => {
    const { devices, links } = campus();

    const layout = buildLayout(devices, links, 'hierarchical', new Set(['group:access']));

    expect(layout.nodes.every((node) => node.type === 'device')).toBe(true);
    expect(layout.nodes).toHaveLength(devices.length);
    expect(layout.links).toBe(links);
  });
});
