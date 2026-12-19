import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { contrast, linear, loadPalette, rgb, SURFACES } from '../src/test/palette.js';

const product = join(mkdtempSync(join(tmpdir(), 'palette-')), 'product.css');
writeFileSync(
  product,
  ':root {\n  --color-brand: #112233;\n}\n.dark {\n  --color-brand: #AABBCC;\n  .nested { color: red; }\n}\n',
);

describe('loadPalette', () => {
  it('reads every surface from the shared theme in both modes', () => {
    for (const mode of ['light', 'dark'] as const) {
      const tokens = loadPalette(mode, []);
      for (const surface of SURFACES) {
        expect(tokens.get(`surface-${surface}`), `${mode} ${surface}`).toMatch(/^#[0-9a-f]{6}$/);
      }
    }
    expect(loadPalette('dark', []).get('surface-base')).not.toBe(
      loadPalette('light', []).get('surface-base'),
    );
  });

  it('applies product sheets after the shared theme, :root before .dark', () => {
    expect(loadPalette('light', [product]).get('brand')).toBe('#112233');
    expect(loadPalette('dark', [product]).get('brand')).toBe('#aabbcc');
  });
});

describe('contrast', () => {
  it('measures WCAG ratios', () => {
    expect(rgb('#ff8000')).toEqual([255, 128, 0]);
    expect(linear(0)).toBe(0);
    expect(linear(255)).toBeCloseTo(1);
    expect(linear(5)).toBeCloseTo(5 / 255 / 12.92);
    expect(contrast(rgb('#000000'), rgb('#ffffff'))).toBeCloseTo(21);
    expect(contrast(rgb('#ffffff'), rgb('#000000'))).toBeCloseTo(21);
    expect(contrast(rgb('#777777'), rgb('#777777'))).toBe(1);
  });
});
