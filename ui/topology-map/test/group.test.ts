import { describe, expect, it } from 'vitest';
import { collapseLeaves, groupId, MIN_GROUP_SIZE } from '../src/group.js';
import type { TopologyLink, TopologyNode } from '../src/model.js';

const device = (name: string, type = 'switch'): TopologyNode => ({
  name,
  type,
  ips: [],
  protocols: [],
});
const link = (source: string, target: string, over: Partial<TopologyLink> = {}): TopologyLink => ({
  source,
  target,
  label: `${source}-${target}`,
  ...over,
});

/** A core router over two access switches: four hosts under one, two under the other. */
function campus(): { nodes: TopologyNode[]; links: TopologyLink[] } {
  const nodes = [
    device('core', 'router'),
    device('sw-a'),
    device('sw-b'),
    device('a1', 'workstation'),
    device('a2', 'workstation'),
    device('a3', 'printer'),
    device('a4', 'workstation'),
    device('b1', 'host'),
    device('b2', 'host'),
  ];
  const links = [
    link('core', 'sw-a'),
    link('core', 'sw-b'),
    link('sw-a', 'a1'),
    link('a2', 'sw-a'),
    link('sw-a', 'a3'),
    link('sw-a', 'a4'),
    link('sw-b', 'b1'),
    link('sw-b', 'b2'),
  ];
  return { nodes, links };
}

const names = (nodes: TopologyNode[]): string[] => nodes.map((node) => node.name);
const pairs = (links: TopologyLink[]): string[][] => links.map((l) => [l.source, l.target]);

describe('collapseLeaves', () => {
  it('stands one counted node in for a parent with enough leaves', () => {
    const { nodes, links } = campus();

    const collapsed = collapseLeaves(nodes, links, new Set());

    expect(names(collapsed.nodes)).toEqual(['core', 'sw-a', 'sw-b', 'group:sw-a', 'b1', 'b2']);
    expect([...collapsed.groups.values()]).toEqual([
      { id: 'group:sw-a', parent: 'sw-a', members: ['a1', 'a2', 'a3', 'a4'], type: 'workstation' },
    ]);
    expect(collapsed.nodes[3]).toEqual({
      name: 'group:sw-a',
      type: 'workstation',
      ips: [],
      protocols: [],
    });
  });

  it('folds every member link into one link from the parent', () => {
    const { nodes, links } = campus();

    const collapsed = collapseLeaves(nodes, links, new Set());

    expect(pairs(collapsed.links)).toEqual([
      ['core', 'sw-a'],
      ['core', 'sw-b'],
      ['sw-a', 'group:sw-a'],
      ['sw-b', 'b1'],
      ['sw-b', 'b2'],
    ]);
  });

  it('leaves a parent with fewer leaves than the threshold alone', () => {
    const { nodes, links } = campus();

    const collapsed = collapseLeaves(nodes, links, new Set());

    expect(MIN_GROUP_SIZE).toBe(3);
    expect(collapsed.groups.has(groupId('sw-b'))).toBe(false);
    expect(names(collapsed.nodes)).toContain('b1');
  });

  it('derives the same ids from the same graph on every call', () => {
    const { nodes, links } = campus();

    const first = collapseLeaves(nodes, links, new Set());
    const second = collapseLeaves([...nodes].reverse(), [...links].reverse(), new Set());

    expect([...first.groups.keys()]).toEqual(['group:sw-a']);
    expect([...second.groups.keys()]).toEqual([...first.groups.keys()]);
    expect(groupId('sw-a')).toBe('group:sw-a');
  });

  it('restores an expanded group with its members and their links', () => {
    const { nodes, links } = campus();

    const collapsed = collapseLeaves(nodes, links, new Set([groupId('sw-a')]));

    expect(collapsed.groups.size).toBe(0);
    expect(collapsed.nodes).toBe(nodes);
    expect(collapsed.links).toBe(links);
  });

  it('expands one group in place and leaves the others collapsed', () => {
    const { nodes, links } = campus();
    const b3 = device('b3', 'host');
    const withB3 = [...nodes, b3];
    const b3Link = link('sw-b', 'b3');
    const linksWithB3 = [...links, b3Link];

    const collapsed = collapseLeaves(withB3, linksWithB3, new Set([groupId('sw-a')]));

    expect([...collapsed.groups.keys()]).toEqual(['group:sw-b']);
    expect(names(collapsed.nodes)).toEqual([
      'core',
      'sw-a',
      'sw-b',
      'a1',
      'a2',
      'a3',
      'a4',
      'group:sw-b',
    ]);
    for (const original of links.slice(0, 6)) {
      expect(collapsed.links).toContain(original);
    }
    expect(collapsed.links).not.toContain(b3Link);
    expect(pairs(collapsed.links)).toContainEqual(['sw-b', 'group:sw-b']);
  });

  it('keeps two leaves of different parents, and the link between them', () => {
    const { nodes, links } = campus();
    const crossLink = link('a1', 'b1');

    const collapsed = collapseLeaves(nodes, [...links, crossLink], new Set());

    expect(collapsed.groups.get('group:sw-a')?.members).toEqual(['a2', 'a3', 'a4']);
    expect(names(collapsed.nodes)).toEqual(expect.arrayContaining(['a1', 'b1']));
    expect(collapsed.links).toContain(crossLink);
  });

  it('keeps a device linked to two parents, and both its links', () => {
    const { nodes, links } = campus();
    const dualHomed = [...nodes, device('nas', 'server')];
    const withNas = [...links, link('sw-a', 'nas'), link('sw-b', 'nas')];

    const collapsed = collapseLeaves(dualHomed, withNas, new Set());

    expect(collapsed.groups.get('group:sw-a')?.members).not.toContain('nas');
    expect(pairs(collapsed.links)).toContainEqual(['sw-a', 'nas']);
    expect(pairs(collapsed.links)).toContainEqual(['sw-b', 'nas']);
  });

  it('draws a group link dashed only when every link it replaces was discovered', () => {
    const nodes = [
      device('core'),
      device('sw'),
      ...['h1', 'h2', 'h3'].map((h) => device(h, 'host')),
    ];
    const discovered = { discovered: true };
    const groupLink = (links: TopologyLink[]): TopologyLink | undefined =>
      collapseLeaves(nodes, links, new Set()).links.find((l) => l.target === 'group:sw');

    const all = [link('core', 'sw'), ...['h1', 'h2', 'h3'].map((h) => link('sw', h, discovered))];
    const mixed = [
      link('core', 'sw'),
      link('sw', 'h1', discovered),
      link('sw', 'h2'),
      link('sw', 'h3', discovered),
    ];

    expect(groupLink(all)).toEqual({
      source: 'sw',
      target: 'group:sw',
      label: '',
      discovered: true,
    });
    expect(groupLink(mixed)?.discovered).toBe(false);
  });

  it('folds parallel links to the same leaf into the one group link', () => {
    const nodes = [
      device('core'),
      device('sw'),
      ...['h1', 'h2', 'h3'].map((h) => device(h, 'host')),
    ];
    const links = [
      link('core', 'sw'),
      link('sw', 'h1'),
      link('h1', 'sw'),
      link('sw', 'h2'),
      link('sw', 'h3'),
    ];

    expect(pairs(collapseLeaves(nodes, links, new Set()).links)).toEqual([
      ['core', 'sw'],
      ['sw', 'group:sw'],
    ]);
  });

  it('collapses the leaves of a parent with no uplink too', () => {
    const nodes = [device('sw'), device('h1', 'host'), device('h2', 'host'), device('h3', 'iot')];
    const links = ['h1', 'h2', 'h3'].map((h) => link('sw', h));

    const collapsed = collapseLeaves(nodes, links, new Set());

    expect(names(collapsed.nodes)).toEqual(['sw', 'group:sw']);
    expect(collapsed.groups.get('group:sw')?.type).toBe('host');
  });

  it('names an unrecognised majority unknown and gives a tie to the first type seen', () => {
    const nodes = [
      device('sw'),
      device('x1', 'toaster'),
      device('x2', 'toaster'),
      device('x3', 'host'),
      device('core'),
      device('sw2'),
      device('p1', 'printer'),
      device('p2', 'iot'),
      device('p3', 'iot'),
      device('p4', 'printer'),
    ];
    const links = [
      link('core', 'sw'),
      link('core', 'sw2'),
      ...['x1', 'x2', 'x3'].map((x) => link('sw', x)),
      ...['p1', 'p2', 'p3', 'p4'].map((p) => link('sw2', p)),
    ];

    const { groups } = collapseLeaves(nodes, links, new Set());

    expect(groups.get('group:sw')?.type).toBe('unknown');
    expect(groups.get('group:sw2')?.type).toBe('printer');
  });

  it('never folds network gear into a group, even when it is a leaf', () => {
    const nodes = [
      device('edge', 'router'),
      device('sw'),
      device('h1', 'host'),
      device('h2', 'host'),
      device('h3', 'host'),
      device('fw', 'firewall'),
    ];
    const links = ['edge', 'h1', 'h2', 'h3', 'fw'].map((leaf) => link('sw', leaf));

    const collapsed = collapseLeaves(nodes, links, new Set());

    expect(collapsed.groups.get('group:sw')?.members).toEqual(['h1', 'h2', 'h3']);
    expect(names(collapsed.nodes)).toEqual(['edge', 'sw', 'group:sw', 'fw']);
    expect(pairs(collapsed.links)).toEqual([
      ['sw', 'edge'],
      ['sw', 'group:sw'],
      ['sw', 'fw'],
    ]);
  });

  it('returns the input untouched when nothing collapses', () => {
    const nodes = [device('a'), device('b')];
    const links = [link('a', 'b')];

    const collapsed = collapseLeaves(nodes, links, new Set());

    expect(collapsed.nodes).toBe(nodes);
    expect(collapsed.links).toBe(links);
    expect(collapsed.groups.size).toBe(0);
  });
});
