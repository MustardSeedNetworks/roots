/**
 * Which device and group names the canvas shows at a zoom.
 *
 * A name scales with the canvas, so a pack framed at zoom 0.2 drew its names
 * at 2 px: there, but unreadable. Names are now drawn at a fixed size on
 * screen (NAME_FONT_PX) and the canvas shows only those that fit: a name is
 * shown when its box clears every name already shown and every symbol, and
 * hidden otherwise. Core names and group names go first, so the shape of the
 * network is labelled on open and a device's own name appears as the operator
 * zooms in to it.
 *
 * The node's accessible name and tooltip still carry every name, shown or not.
 */

import { NODE_WIDTH } from './layout.js';
import type { TopologyLink } from './model.js';
import type { TopologyCanvasNode } from './types.js';

/**
 * The CSS variable a product sets on the canvas to its current zoom. Names
 * divide by it to stay one size on screen.
 */
export const ZOOM_VARIABLE = '--topology-zoom';

/** Screen size of a name, whatever the zoom. */
export const NAME_FONT_PX = 11;
/** Screen height of a name's one line. */
export const NAME_LINE_PX = 14;
/** Screen gap between a symbol's bottom edge and its name. */
export const NAME_GAP_PX = 2;
/** Widest a name is drawn on screen; a longer one ends in an ellipsis. */
export const NAME_MAX_WIDTH_PX = 160;
/** Side of the symbol plate in canvas units; it scales with the canvas. */
export const SYMBOL_SIZE = 64;

/**
 * Average advance of one character, as a fraction of the font size. Inter and
 * the system fallbacks set device names (capitals, digits, hyphens) at about
 * 0.6 em; erring wide hides a name that might have fit, never overlaps two.
 */
const CHAR_EM = 0.62;
/** Clear space kept around a name, in screen pixels. */
const NAME_MARGIN_PX = 2;

interface Box {
  x0: number;
  y0: number;
  x1: number;
  y1: number;
}

/** Screen width a name is drawn at. */
export function nameWidthPx(name: string): number {
  return Math.min(name.length * NAME_FONT_PX * CHAR_EM, NAME_MAX_WIDTH_PX);
}

function symbolBox(node: TopologyCanvasNode, zoom: number): Box {
  const x0 = (node.position.x + (NODE_WIDTH - SYMBOL_SIZE) / 2) * zoom;
  const y0 = node.position.y * zoom;
  return { x0, y0, x1: x0 + SYMBOL_SIZE * zoom, y1: y0 + SYMBOL_SIZE * zoom };
}

function nameBox(node: TopologyCanvasNode, zoom: number, name: string): Box {
  const centre = (node.position.x + NODE_WIDTH / 2) * zoom;
  const half = nameWidthPx(name) / 2 + NAME_MARGIN_PX;
  const top = (node.position.y + SYMBOL_SIZE) * zoom + NAME_GAP_PX;
  return { x0: centre - half, y0: top, x1: centre + half, y1: top + NAME_LINE_PX + NAME_MARGIN_PX };
}

function overlaps(a: Box, b: Box): boolean {
  return a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1;
}

/**
 * Buckets boxes by screen cell, so each check looks at its neighbours rather
 * than at every box on the canvas.
 */
class BoxIndex {
  private readonly cells = new Map<string, Box[]>();
  private readonly cell = NAME_MAX_WIDTH_PX;

  private keys(box: Box): string[] {
    const keys: string[] = [];
    for (let x = Math.floor(box.x0 / this.cell); x <= Math.floor(box.x1 / this.cell); x++) {
      for (let y = Math.floor(box.y0 / this.cell); y <= Math.floor(box.y1 / this.cell); y++) {
        keys.push(`${x},${y}`);
      }
    }
    return keys;
  }

  add(box: Box): void {
    for (const key of this.keys(box)) {
      const bucket = this.cells.get(key);
      if (bucket) {
        bucket.push(box);
      } else {
        this.cells.set(key, [box]);
      }
    }
  }

  hits(box: Box): boolean {
    return this.keys(box).some((key) => this.cells.get(key)?.some((other) => overlaps(box, other)));
  }
}

/**
 * The order names claim space in: core devices, then groups, then every other
 * device from the top rank down, then devices with no link at all. Position
 * breaks ties, so the result never depends on the order the nodes came in.
 *
 * The core is rank 0 of the linked graph. A device with no link (a wireless
 * client, a scanner) also lands in rank 0, often dozens of them, and ranking
 * those as core let them take the space a core router's name needed.
 */
function priority(node: TopologyCanvasNode, linked: ReadonlySet<string>): number {
  if (!linked.has(node.id)) {
    return Number.POSITIVE_INFINITY;
  }
  if (node.data.rank === 0) {
    return 0;
  }
  return node.type === 'deviceGroup' ? 1 : 2 + (node.data.rank ?? Number.MAX_SAFE_INTEGER);
}

/**
 * visibleNames returns the ids of the nodes whose names fit at this zoom.
 *
 * `links` are the layout's links (`TopologyLayout.links`), which tell the core
 * from devices with no link. `nameOf` is the text the canvas draws for a node:
 * the device's name, or the product's group label. A node with no text claims
 * no space.
 */
export function visibleNames(
  nodes: readonly TopologyCanvasNode[],
  links: readonly Pick<TopologyLink, 'source' | 'target'>[],
  zoom: number,
  nameOf: (node: TopologyCanvasNode) => string,
): Set<string> {
  const linked = new Set(links.flatMap((link) => [link.source, link.target]));
  const symbols = new BoxIndex();
  for (const node of nodes) {
    symbols.add(symbolBox(node, zoom));
  }
  const ordered = [...nodes].sort(
    (a, b) =>
      priority(a, linked) - priority(b, linked) ||
      a.position.y - b.position.y ||
      a.position.x - b.position.x,
  );
  const names = new BoxIndex();
  const visible = new Set<string>();
  for (const node of ordered) {
    const name = nameOf(node);
    if (!name) {
      continue;
    }
    const box = nameBox(node, zoom, name);
    if (!symbols.hits(box) && !names.hits(box)) {
      names.add(box);
      visible.add(node.id);
    }
  }
  return visible;
}

/** Zoom steps per doubling that the visible set is recomputed at. */
const STEPS_PER_DOUBLING = 8;

/**
 * nameZoom rounds a zoom down to the step visibleNames is computed at.
 *
 * Panning changes nothing and a small zoom changes little, so the canvas
 * recomputes only when the zoom crosses a step. Rounding down is what keeps
 * the result safe between steps: at any zoom above the step, symbols and name
 * positions are further apart on screen while the names stay the same size,
 * so nothing shown at the step can overlap.
 */
export function nameZoom(zoom: number): number {
  return 2 ** (Math.floor(Math.log2(zoom) * STEPS_PER_DOUBLING) / STEPS_PER_DOUBLING);
}
