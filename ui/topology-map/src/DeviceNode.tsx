import { Handle, Position } from '@xyflow/react';
import { type ButtonHTMLAttributes, memo } from 'react';
import { getTopologyDeviceIcon } from './icons.js';
import { NODE_WIDTH } from './layout.js';
import { NodeName } from './NodeName.js';
import type { DeviceNodeData } from './types.js';
import { getTopologyDeviceColor } from './vocabulary.js';

export type DeviceSymbolNodeProps = {
  data: DeviceNodeData;
  selected?: boolean;
  /**
   * The node's accessible name: everything that is not drawn on the canvas
   * (type, addresses, protocols). The words are the product's, so it builds
   * this and usually shows the same text in its own tooltip.
   */
  description: string;
  /** Whether the name fits on the canvas at its zoom (see visibleNames). */
  nameVisible?: boolean;
} & Pick<ButtonHTMLAttributes<HTMLButtonElement>, 'aria-describedby' | 'onClick'>;

/**
 * DeviceSymbolNode draws a network device as a symbol with its name beneath
 * it.
 *
 * It used to be a 280x180 card carrying the name, the type, the first IP and
 * up to three protocol chips. At any zoom that fits a real scenario the cards
 * were the diagram, and the shape of the network was the thing you could not
 * see. The symbol carries the device type, the label carries identity, and
 * everything else is on the accessible name, which a product's tooltip shows.
 *
 * `aria-describedby` and `onClick` are forwarded so a tooltip that clones its
 * child can describe and dismiss on the button itself.
 */
export const DeviceSymbolNode = memo(function DeviceSymbolNode({
  data,
  selected,
  description,
  nameVisible = true,
  'aria-describedby': describedBy,
  onClick,
}: DeviceSymbolNodeProps) {
  const deviceType = data.type ?? 'unknown';
  const Icon = getTopologyDeviceIcon(deviceType);
  const color = getTopologyDeviceColor(deviceType);

  return (
    <button
      type="button"
      data-testid="topology-device-node"
      aria-label={description}
      aria-describedby={describedBy}
      onClick={onClick}
      className="group relative flex flex-col items-center bg-transparent"
      // NODE_WIDTH is what dagre spaces on. The name hangs below the box at a
      // fixed screen size (NodeName), so every node occupies the same box
      // whatever its name.
      style={{ width: `${NODE_WIDTH}px` }}
    >
      {/* React Flow edge anchors: without them every edge silently fails to
        draw. Left is the target and right the source, so edges always route
        left to right; extra top/bottom handles made React Flow draw edges out
        of the side of the node. */}
      <Handle
        type="target"
        position={Position.Left}
        className="!w-2 !h-2 !bg-brand-accent !border-0"
      />
      <Handle
        type="source"
        position={Position.Right}
        className="!w-2 !h-2 !bg-brand-accent !border-0"
      />

      {/* The plate behind the symbol keeps a light glyph legible over a dark
        canvas and gives selection somewhere to land other than the glyph's
        own silhouette. */}
      <div
        className={`
          flex-center rounded-2xl border-2 transition-all duration-200
          group-hover:shadow-lg group-hover:shadow-scrim/30
          ${selected ? 'ring-2 ring-brand-primary ring-offset-2 ring-offset-surface-base' : ''}
        `}
        style={{
          width: '64px',
          height: '64px',
          color,
          borderColor: selected ? color : 'var(--color-border-muted)',
          backgroundColor: `color-mix(in srgb, ${color} 14%, var(--color-bg-elevated))`,
        }}
      >
        <Icon className="w-8 h-8" />
      </div>

      <NodeName name={data.label} visible={nameVisible} testId="topology-device-label" />
    </button>
  );
});
