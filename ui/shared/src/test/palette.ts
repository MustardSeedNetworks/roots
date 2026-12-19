/**
 * Reads the theme's colour tokens the way the cascade applies them, and
 * measures WCAG contrast between them, for a product's theme tests.
 */
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

/** The surface ladder every product's text must read on. */
export const SURFACES = ['base', 'raised', 'hover', 'sunken', 'deep'] as const;

export type Mode = 'light' | 'dark';
export type Rgb = [number, number, number];

/**
 * The shared theme, two levels up from this module in the source tree and in
 * the package. Built from a path, not `new URL(..., import.meta.url)`, which
 * Vite rewrites into a served asset URL under a browser-like environment.
 */
const SHARED_THEME = resolve(dirname(fileURLToPath(import.meta.url)), '../../theme/msn-shared.css');

function blocks(css: string, selector: string): string[] {
  const out: string[] = [];
  const re = new RegExp(`(^|\\n)${selector.replace('.', '\\.')}\\s*\\{`, 'g');
  for (const m of css.matchAll(re)) {
    let depth = 1;
    let i = m.index + m[0].length;
    const start = i;
    while (depth > 0 && i < css.length) {
      if (css[i] === '{') depth++;
      if (css[i] === '}') depth--;
      i++;
    }
    out.push(css.slice(start, i - 1));
  }
  return out;
}

/**
 * The `--color-*` hex tokens in force for `mode`: the shared theme, then each
 * product stylesheet in order, every `:root` first and then every `.dark`.
 */
export function loadPalette(mode: Mode, productCssPaths: readonly string[]): Map<string, string> {
  const css = [SHARED_THEME, ...productCssPaths].map((file) => readFileSync(file, 'utf8'));
  const selectors = mode === 'light' ? [':root'] : [':root', '.dark'];
  const tokens = new Map<string, string>();
  for (const body of selectors.flatMap((selector) =>
    css.flatMap((file) => blocks(file, selector)),
  )) {
    for (const [, name = '', hex = ''] of body.matchAll(
      /--color-([\w-]+):\s*(#[0-9a-f]{6})\s*;/gi,
    )) {
      tokens.set(name, hex.toLowerCase());
    }
  }
  return tokens;
}

export function rgb(hex: string): Rgb {
  return [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16)) as Rgb;
}

/** One sRGB channel (0-255) to linear light. */
export function linear(channel: number): number {
  const s = channel / 255;
  return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
}

function luminance([r, g, b]: Rgb): number {
  return 0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b);
}

/** WCAG 2 contrast ratio, 1 to 21. */
export function contrast(a: Rgb, b: Rgb): number {
  const la = luminance(a);
  const lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}
