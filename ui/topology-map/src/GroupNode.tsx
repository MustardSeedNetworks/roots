import { Handle, Position } from '@xyflow/react';
import { memo } from 'react';
import { getTopologyDeviceIcon } from './icons.js';
import { NODE_WIDTH } from './layout.js';
import { NodeName } from './NodeName.js';
import type { GroupNodeData } from './types.js';
import { getTopologyDeviceColor } from './vocabulary.js';

export type GroupSymbolNodeProps = {
  data: GroupNodeData;
  selected?: boolean;
  /** The text under the symbol, e.g. "42 clients". The words are the product's. */
  label: string;
  /** The node's accessible name, which should say that activating it expands the group. */
  description: string;
  /** Whether the label fits on the canvas at its zoom (see visibleNames). */
  nameVisible?: boolean;
  /** Called when the operator activates the node. The product owns the expanded set. */
  onExpand: () => void;
};

/**
 * GroupSymbolNode draws a collapsed group: the members' dominant device
 * symbol, their count, and the product's label.
 *
 * It keeps DeviceSymbolNode's box and handles, which `placeNodes` declares
 * for every node up front and the edges anchor to.
 */
export const GroupSymbolNode = memo(function GroupSymbolNode({
  data,
  selected,
  label,
  description,
  nameVisible = true,
  onExpand,
}: GroupSymbolNodeProps) {
  const Icon = getTopologyDeviceIcon(data.type);
  const color = getTopologyDeviceColor(data.type);

  return (
    <button
      type="button"
      data-testid="topology-group-node"
      aria-label={description}
      aria-expanded={false}
      onClick={onExpand}
      className="group relative flex flex-col items-center bg-transparent"
      style={{ width: `${NODE_WIDTH}px` }}
    >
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

      {/* A dashed border is what tells a group from a single device at a
        glance; the count badge says how many it holds. */}
      <div
        className={`
          relative flex-center rounded-2xl border-2 border-dashed transition-all duration-200
          group-hover:shadow-lg group-hover:shadow-scrim/30
          ${selected ? 'ring-2 ring-brand-primary ring-offset-2 ring-offset-surface-base' : ''}
        `}
        style={{
          width: '64px',
          height: '64px',
          color,
          borderColor: color,
          backgroundColor: `color-mix(in srgb, ${color} 14%, var(--color-bg-elevated))`,
        }}
      >
        <Icon className="w-8 h-8" />
        <span
          data-testid="topology-group-count"
          className="absolute -top-2 -right-2 min-w-6 rounded-full border px-1 text-center text-xs font-semibold leading-6 text-text-primary"
          style={{
            borderColor: 'var(--color-border-muted)',
            backgroundColor: 'var(--color-bg-elevated)',
          }}
        >
          {data.members.length}
        </span>
      </div>

      <NodeName name={label} visible={nameVisible} testId="topology-group-label" />
    </button>
  );
});
