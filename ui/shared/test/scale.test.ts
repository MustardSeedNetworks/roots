/**
 * scale.css is built from `@apply`, and nothing in this repo runs Tailwind:
 * a misspelt utility or a colour no product maps would only fail inside a
 * product's build. This compiles the file the way a product does, with the
 * Tailwind version the products pin, and checks that every class emits.
 */
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { compile } from '@tailwindcss/node';
import { describe, expect, it } from 'vitest';

const THEME = join(import.meta.dirname, '..', 'theme');
const scale = readFileSync(join(THEME, 'msn-scale.css'), 'utf8');
const classes = [...scale.matchAll(/^\s*\.([\w-]+)\s*\{/gm)].map((match) => match[1] ?? '');

/** The colour names every product maps in its @theme (trellis's set is the floor). */
const PRODUCT_THEME = `@theme {
  --color-text-primary: var(--color-text-primary);
  --color-text-secondary: var(--color-text-secondary);
  --color-text-muted: var(--color-text-muted);
  --color-surface-hover: var(--color-surface-hover);
}`;

async function build(): Promise<string> {
  const compiler = await compile(
    `@import "tailwindcss";\n${PRODUCT_THEME}\n@import "${join(THEME, 'msn-shared.css')}";\n@import "${join(THEME, 'msn-scale.css')}";`,
    { base: THEME, onDependency: () => undefined },
  );
  return compiler.build(classes);
}

describe('shared type and spacing scale', () => {
  it('defines each class once', () => {
    expect(classes.length).toBeGreaterThanOrEqual(40);
    expect(new Set(classes).size).toBe(classes.length);
  });

  it('compiles every class to a rule under the products’ Tailwind', async () => {
    const css = await build();
    const missing = classes.filter((name) => !new RegExp(`\\.${name}[\\s{>:]`).test(css));
    expect(missing).toEqual([]);
  });

  it('sizes the page title from the shared scale, bold at every width', async () => {
    const css = await build();
    const rule = /\.heading-1 \{[\s\S]*?\n {2}\}/.exec(css)?.[0] ?? '';
    expect(rule).toContain('font-size: var(--text-xl)');
    expect(rule).toContain('font-size: var(--text-2xl)');
    expect(rule).toContain('font-weight: var(--font-weight-bold)');
  });
});
