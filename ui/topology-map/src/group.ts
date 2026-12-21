/**
 * The grouped overview: each device's leaves drawn as one counted node.
 *
 * Leaf packing (#2106) fixed the shape of a pack, but not its scale: about 250
 * devices drawn one by one cannot all fit a 1022×520 canvas at a zoom where
 * their names are readable (#2476). Most of those devices are leaves, so
 * a parent's leaves stand in as one node that the product expands on demand.
 *
 * The product owns which groups are expanded and remembers it; this module
 * only applies that set to the graph.
 */

import { leavesByParent } from './layout.js';
import type { TopologyLink, TopologyNode } from './model.js';
import { type DeviceType, normalizeDeviceType } from './vocabulary.js';

/**
 * The fewest leaves that collapse into a group.
 *
 * Up to two leaves pack into a single row beneath their parent, the same row a
 * group node would take, so collapsing them would hide names to save one
 * column. Three is the first count that packs into a second row.
 */
export const MIN_GROUP_SIZE = 3;

/**
 * Network gear is never a group member. A router whose only link is to one
 * switch is a leaf to the layout, but it is the site's uplink, not a client,
 * and folding it into "42 clients" would hide it.
 */
const INFRASTRUCTURE: ReadonlySet<DeviceType> = new Set([
  'router',
  'firewall',
  'switch',
  'layer3-switch',
]);

/** One parent's collapsed leaves. */
export interface DeviceGroup {
  /** The group node's id, derived from the parent so it is stable. */
  id: string;
  parent: string;
  /** The members' names, in input order. */
  members: string[];
  /** The members' most common device type; the first one seen wins a tie. */
  type: DeviceType;
}

export interface CollapsedGraph {
  /** Ungrouped devices, plus one stand-in node per group. */
  nodes: TopologyNode[];
  /** Links between ungrouped devices, plus one link from each parent to its group. */
  links: TopologyLink[];
  /** The groups drawn collapsed, by group id. */
  groups: Map<string, DeviceGroup>;
}

/** The id of the group holding `parent`'s leaves. */
export function groupId(parent: string): string {
  return `group:${parent}`;
}

/**
 * Collapses every parent's leaves into one group node, except the groups in
 * `expanded`, whose members stay on the canvas with their links.
 *
 * A group node is an ordinary `TopologyNode` linked only to its parent, so the
 * layout packs it beneath the parent like any other leaf.
 */
export function collapseLeaves(
  nodes: TopologyNode[],
  links: TopologyLink[],
  expanded: ReadonlySet<string>,
): CollapsedGraph {
  const typeOf = new Map(nodes.map((node) => [node.name, normalizeDeviceType(node.type)]));
  const groups = new Map<string, DeviceGroup>();
  const groupOf = new Map<string, DeviceGroup>();
  for (const [parent, leaves] of leavesByParent(nodes, links)) {
    const id = groupId(parent);
    const members = leaves.filter((leaf) => !INFRASTRUCTURE.has(typeOf.get(leaf) ?? 'unknown'));
    if (members.length < MIN_GROUP_SIZE || expanded.has(id)) {
      continue;
    }
    const group = {
      id,
      parent,
      members,
      type: dominantType(members.map((member) => typeOf.get(member) ?? 'unknown')),
    };
    groups.set(id, group);
    for (const member of members) {
      groupOf.set(member, group);
    }
  }
  if (groups.size === 0) {
    return { nodes, links, groups };
  }

  // Each group takes its first member's place in the input order, which is
  // the order the layout breaks ties in.
  const collapsedNodes: TopologyNode[] = [];
  const placed = new Set<string>();
  for (const node of nodes) {
    const group = groupOf.get(node.name);
    if (!group) {
      collapsedNodes.push(node);
    } else if (!placed.has(group.id)) {
      placed.add(group.id);
      collapsedNodes.push({ name: group.id, type: group.type, ips: [], protocols: [] });
    }
  }

  // A leaf's every link runs to its parent, so a group's links fold into one.
  // It is drawn dashed only when every link it stands for was discovered.
  const collapsedLinks: TopologyLink[] = [];
  const folded = new Map<string, TopologyLink>();
  for (const link of links) {
    const group = groupOf.get(link.source) ?? groupOf.get(link.target);
    if (!group) {
      collapsedLinks.push(link);
      continue;
    }
    const existing = folded.get(group.id);
    if (existing) {
      existing.discovered = existing.discovered === true && link.discovered === true;
      continue;
    }
    const groupLink = {
      source: group.parent,
      target: group.id,
      label: '',
      discovered: link.discovered === true,
    };
    folded.set(group.id, groupLink);
    collapsedLinks.push(groupLink);
  }
  return { nodes: collapsedNodes, links: collapsedLinks, groups };
}

function dominantType(types: DeviceType[]): DeviceType {
  const counts = new Map<DeviceType, number>();
  for (const type of types) {
    counts.set(type, (counts.get(type) ?? 0) + 1);
  }
  let dominant: DeviceType = 'unknown';
  let most = 0;
  for (const [type, count] of counts) {
    if (count > most) {
      dominant = type;
      most = count;
    }
  }
  return dominant;
}
