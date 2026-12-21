import { collapseLeaves } from './group.js';
import { type EdgeLabelPlacement, placeLabels } from './labelPlacement.js';
import { createEdges, type LayoutMode, layoutNodes } from './layout.js';
import type { TopologyLink, TopologyNode } from './model.js';
import type { LinkEdge, TopologyCanvasNode } from './types.js';

export interface TopologyLayout {
  nodes: TopologyCanvasNode[];
  edges: LinkEdge[];
  placements: Map<string, EdgeLabelPlacement>;
  /** The links the edges were built from, index for index: one link per
   * collapsed group in place of its members' links. */
  links: TopologyLink[];
}

/**
 * Positions, edges and label placement: everything that is expensive. It runs
 * in the layout worker, so it must stay free of React, React Flow and the DOM.
 *
 * Leaves are collapsed into group nodes first (`collapseLeaves`), except the
 * groups named in `expanded`.
 */
export function buildLayout(
  nodes: TopologyNode[],
  links: TopologyLink[],
  mode: LayoutMode,
  expanded: ReadonlySet<string>,
): TopologyLayout {
  const collapsed = collapseLeaves(nodes, links, expanded);
  const laidOut = layoutNodes(collapsed.nodes, collapsed.links, mode).map(
    (node): TopologyCanvasNode => {
      const group = collapsed.groups.get(node.id);
      if (!group) {
        return node;
      }
      return {
        id: node.id,
        type: 'deviceGroup',
        position: node.position,
        data: {
          ...(node.data.rank === undefined ? {} : { rank: node.data.rank }),
          type: group.type,
          parent: group.parent,
          members: group.members,
        },
      };
    },
  );
  const edges = createEdges(collapsed.links);
  return {
    nodes: laidOut,
    edges,
    placements: placeLabels(laidOut, edges),
    links: collapsed.links,
  };
}
