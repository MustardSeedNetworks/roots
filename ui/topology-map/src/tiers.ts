/**
 * Tier bands for the Topology archetype.
 *
 * The archetype's shape is "tier bands (core → access), labelled links,
 * details panel". The bands are derived from the layout rather than declared:
 * the hierarchical layout ranks devices by their distance from a root in the
 * link graph, which is the same thing an operator means by core / distribution
 * / access. Nothing in the daemon reports a tier, so deriving one from the
 * ranking is the only honest source — and where the ranking says nothing, the
 * bands say nothing.
 */

import { NODE_HEIGHT } from './layout.js';
import type { TopologyCanvasNode } from './types.js';

/** One horizontal band behind a rank of devices. */
export interface Tier {
  /** Operator-facing name for the band. */
  label: 'Core' | 'Distribution' | 'Access';
  /**
   * Which distribution band this is, counting down from core, when the graph
   * has more than one of them. Undefined on Core, on Access, and on a lone
   * distribution band — a number there would imply siblings that don't exist.
   */
  depth?: number;
  /** Canvas y of the band's top edge. */
  y: number;
  /** Band height in canvas units. */
  height: number;
  /** How many devices sit in this band. */
  deviceCount: number;
}

/**
 * RANK_EPSILON is how far two devices' y positions may drift and still count
 * as one rank. Dagre centres nodes on a rank and ReactFlow positions from the
 * top-left, so siblings land a few pixels apart; the gap between real ranks is
 * ranksep (280) plus a node height, an order of magnitude larger.
 */
const RANK_EPSILON = 120;

/** Vertical padding so a band reads as a band and not as a tight box. */
const BAND_PADDING = 60;

/**
 * deriveTiers groups laid-out nodes into ranked bands, top to bottom.
 *
 * A graph whose devices all share one rank has no hierarchy to draw, and a
 * single band labelled "Core" would assert a tier the layout never derived —
 * so that case returns nothing, as does an empty graph.
 */
export function deriveTiers(nodes: TopologyCanvasNode[]): Tier[] {
  if (nodes.length === 0) {
    return [];
  }

  const ranks = groupByRank(nodes);
  if (ranks.length < 2) {
    return [];
  }

  // Core and Access are the first and last rank; everything between is a
  // distribution layer. More than one of those and the name alone stops
  // identifying a band, so they carry their position too.
  const distributionCount = Math.max(ranks.length - 2, 0);

  return ranks.map((rank, index) => ({
    label: labelFor(index, ranks.length),
    ...(distributionCount > 1 && index > 0 && index < ranks.length - 1 ? { depth: index } : {}),
    y: Math.min(...rank) - BAND_PADDING,
    height: Math.max(...rank) - Math.min(...rank) + NODE_HEIGHT + BAND_PADDING * 2,
    deviceCount: rank.length,
  }));
}

/**
 * groupByRank buckets nodes into ascending ranks.
 *
 * The layout records the rank it assigned, which is the honest source: a rank
 * too wide for a screen is wrapped onto several rows, so its members no longer
 * share a y. A device the hierarchical layout left unranked has no link and
 * sits in a block below the graph, in no tier. Bucketing by y is kept for the
 * layouts that assign no rank at all.
 */
function groupByRank(nodes: TopologyCanvasNode[]): number[][] {
  const byRank = new Map<number, number[]>();
  for (const node of nodes) {
    const { rank } = node.data;
    if (rank !== undefined) {
      byRank.set(rank, [...(byRank.get(rank) ?? []), node.position.y]);
    }
  }
  if (byRank.size === 0) {
    return groupByPosition(nodes);
  }
  return [...byRank.entries()].sort(([a], [b]) => a - b).map(([, ys]) => ys);
}

/** groupByPosition buckets node y positions into ascending ranks. */
function groupByPosition(nodes: TopologyCanvasNode[]): number[][] {
  const [firstY, ...restY] = nodes.map((n) => n.position.y).sort((a, b) => a - b);

  // No nodes means no ranks. The previous form seeded the first bucket with
  // sorted[0] unconditionally, so an empty graph produced one phantom tier
  // holding undefined — which the caller then counted as a device.
  if (firstY === undefined) {
    return [];
  }

  // The anchor is carried rather than re-read from the bucket: it is the value
  // every member of the current rank is compared against, which is a fact
  // about the rank, not about the array's first slot.
  let anchor = firstY;
  let current = [firstY];
  const ranks: number[][] = [current];

  for (const y of restY) {
    if (y - anchor <= RANK_EPSILON) {
      current.push(y);
      continue;
    }
    anchor = y;
    current = [y];
    ranks.push(current);
  }
  return ranks;
}

/** labelFor names a band by its position: first is core, last is access. */
function labelFor(index: number, total: number): Tier['label'] {
  if (index === 0) {
    return 'Core';
  }
  if (index === total - 1) {
    return 'Access';
  }
  return 'Distribution';
}

/** Breathing room between a band's edge and the nodes inside it. */
export const BAND_MARGIN = 80;

/** Where the bands start and how wide they run. */
export interface TierExtent {
  left: number;
  width: number;
}
