// The framework-free core: the graph model, the device-type vocabulary, the
// layout and label placement. Safe to import from a Web Worker.
export { buildLayout, type TopologyLayout } from './buildLayout.js';
export { filterGraph, mergeLinks, neighbourhood, sitesOf, type TopologyFilter } from './graph.js';
export {
  type CollapsedGraph,
  collapseLeaves,
  type DeviceGroup,
  groupId,
  MIN_GROUP_SIZE,
} from './group.js';
export {
  decorateEdges,
  type EdgeLabelPlacement,
  IN_FOCUS_CLASS,
  placeLabels,
} from './labelPlacement.js';
export {
  createEdges,
  DEFAULT_LAYOUT_MODE,
  LAYOUT_MODES,
  type LayoutMode,
  layoutNodes,
  NODE_HEIGHT,
  NODE_WIDTH,
  pairKey,
  UTILIZATION_CRITICAL_COLOR,
  UTILIZATION_HIGH_COLOR,
} from './layout.js';
export type { LayoutReply, LayoutRequest } from './layoutMessages.js';
export type { TopologyLink, TopologyNeighbor, TopologyNode } from './model.js';
export {
  NAME_FONT_PX,
  NAME_GAP_PX,
  NAME_LINE_PX,
  NAME_MAX_WIDTH_PX,
  nameWidthPx,
  nameZoom,
  SYMBOL_SIZE,
  visibleNames,
  ZOOM_VARIABLE,
} from './names.js';
export { deriveTiers, type Tier, type TierExtent } from './tiers.js';
export type {
  DeviceNode,
  DeviceNodeData,
  GroupNode,
  GroupNodeData,
  LinkEdge,
  LinkEdgeData,
  TopologyCanvasNode,
} from './types.js';
export { linkSpeedColors } from './types.js';
export {
  AUTHORED_DEVICE_TYPES,
  type AuthoredDeviceType,
  type DeviceType,
  getTopologyDeviceColor,
  normalizeDeviceType,
  topologyDeviceColors,
} from './vocabulary.js';
