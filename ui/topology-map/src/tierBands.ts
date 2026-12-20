import { useMemo } from 'react';
import { type LayoutMode, NODE_WIDTH } from './layout.js';
import { BAND_MARGIN, deriveTiers, type Tier, type TierExtent } from './tiers.js';
import type { TopologyCanvasNode } from './types.js';

/**
 * useTierBands derives the bands and their horizontal extent from the nodes
 * currently on canvas.
 *
 * Bands are only honest under the hierarchical layout. Grid positions devices
 * by index, so its rows are pagination, not a core→access hierarchy; labelling
 * them would assert a structure the layout never derived.
 */
export function useTierBands(
  nodes: TopologyCanvasNode[],
  layoutMode: LayoutMode,
): { tiers: Tier[]; extent: TierExtent } {
  const tiers = useMemo(
    () => (layoutMode === 'hierarchical' ? deriveTiers(nodes) : []),
    [nodes, layoutMode],
  );

  const extent = useMemo(() => {
    if (nodes.length === 0) {
      return { left: 0, width: 0 };
    }
    const xs = nodes.map((n) => n.position.x);
    const left = Math.min(...xs) - BAND_MARGIN;
    return { left, width: Math.max(...xs) + NODE_WIDTH + BAND_MARGIN - left };
  }, [nodes]);

  return { tiers, extent };
}
