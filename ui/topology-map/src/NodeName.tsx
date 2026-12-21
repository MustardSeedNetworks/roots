import {
  NAME_FONT_PX,
  NAME_GAP_PX,
  NAME_LINE_PX,
  NAME_MAX_WIDTH_PX,
  ZOOM_VARIABLE,
} from './names.js';

/**
 * NodeName draws a node's name under its symbol at a fixed size on screen.
 *
 * It sits outside the node's box (absolutely positioned), so React Flow
 * measures the symbol only and a name never moves a node. The scale undoes the
 * canvas zoom through a CSS variable rather than a prop, so zooming restyles
 * the names without re-rendering a node. A hidden name keeps its place in the
 * DOM, hidden from sight and from assistive technology alike: the node's
 * accessible name already carries it.
 */
export function NodeName({
  name,
  visible,
  testId,
}: {
  name: string;
  visible: boolean;
  testId: string;
}) {
  return (
    <div
      data-testid={testId}
      data-visible={visible}
      aria-hidden="true"
      className="pointer-events-none absolute left-1/2 top-full truncate whitespace-nowrap text-center font-medium text-text-primary"
      style={{
        marginTop: `calc(${NAME_GAP_PX}px / var(${ZOOM_VARIABLE}, 1))`,
        maxWidth: `${NAME_MAX_WIDTH_PX}px`,
        fontSize: `${NAME_FONT_PX}px`,
        lineHeight: `${NAME_LINE_PX}px`,
        transform: `translateX(-50%) scale(calc(1 / var(${ZOOM_VARIABLE}, 1)))`,
        transformOrigin: 'top center',
        visibility: visible ? 'visible' : 'hidden',
      }}
    >
      {name}
    </div>
  );
}
